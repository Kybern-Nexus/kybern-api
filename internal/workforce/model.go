package workforce

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const maxPermissionKeyLength = 128

var (
	ErrInvalidModel      = errors.New("invalid Workforce model")
	ErrInvalidTransition = errors.New("invalid Workforce lifecycle transition")
)

type MemberID string
type UserID string
type ArmMembershipID string

type RelationshipKind string

const (
	RelationshipEmployee   RelationshipKind = "employee"
	RelationshipContractor RelationshipKind = "contractor"
)

func (kind RelationshipKind) Valid() bool {
	return kind == RelationshipEmployee || kind == RelationshipContractor
}

type MemberStatus string

const (
	MemberStatusPending   MemberStatus = "pending"
	MemberStatusActive    MemberStatus = "active"
	MemberStatusSuspended MemberStatus = "suspended"
	MemberStatusEnded     MemberStatus = "ended"
)

func (status MemberStatus) Valid() bool {
	switch status {
	case MemberStatusPending, MemberStatusActive,
		MemberStatusSuspended, MemberStatusEnded:
		return true
	default:
		return false
	}
}

func (status MemberStatus) CanTransitionTo(next MemberStatus) bool {
	switch status {
	case MemberStatusPending:
		return next == MemberStatusActive || next == MemberStatusEnded
	case MemberStatusActive:
		return next == MemberStatusSuspended || next == MemberStatusEnded
	case MemberStatusSuspended:
		return next == MemberStatusActive || next == MemberStatusEnded
	default:
		return false
	}
}

type Member struct {
	ID              MemberID
	UserID          UserID
	Relationship    RelationshipKind
	Status          MemberStatus
	StatusChangedAt time.Time
	ActivatedAt     *time.Time
	SuspendedAt     *time.Time
	EndedAt         *time.Time
	Version         int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func NewMember(
	id MemberID,
	userID UserID,
	relationship RelationshipKind,
	createdAt time.Time,
) (Member, error) {
	member := Member{
		ID:              id,
		UserID:          userID,
		Relationship:    relationship,
		Status:          MemberStatusPending,
		StatusChangedAt: createdAt,
		Version:         1,
		CreatedAt:       createdAt,
		UpdatedAt:       createdAt,
	}
	if err := member.Validate(); err != nil {
		return Member{}, err
	}
	return member, nil
}

func (member Member) Validate() error {
	if err := validateUUID("member_id", string(member.ID)); err != nil {
		return err
	}
	if err := validateUUID("user_id", string(member.UserID)); err != nil {
		return err
	}
	if !member.Relationship.Valid() {
		return invalidField("relationship", "is unsupported")
	}
	if !member.Status.Valid() {
		return invalidField("status", "is unsupported")
	}
	if member.Version < 1 {
		return invalidField("version", "must be greater than zero")
	}
	if err := validateTimeline(member.CreatedAt, member.UpdatedAt); err != nil {
		return err
	}
	if err := validateWithinTimeline(
		"status_changed_at",
		member.StatusChangedAt,
		member.CreatedAt,
		member.UpdatedAt,
	); err != nil {
		return err
	}
	for _, timestamp := range []struct {
		name  string
		value *time.Time
	}{
		{name: "activated_at", value: member.ActivatedAt},
		{name: "suspended_at", value: member.SuspendedAt},
		{name: "ended_at", value: member.EndedAt},
	} {
		if timestamp.value == nil {
			continue
		}
		if err := validateWithinTimeline(
			timestamp.name,
			*timestamp.value,
			member.CreatedAt,
			member.UpdatedAt,
		); err != nil {
			return err
		}
	}
	if member.SuspendedAt != nil && member.ActivatedAt == nil {
		return invalidField("suspended_at", "requires activation")
	}
	if member.ActivatedAt != nil && member.SuspendedAt != nil &&
		member.SuspendedAt.Before(*member.ActivatedAt) {
		return invalidField("suspended_at", "must not precede activation")
	}
	if member.EndedAt != nil {
		latest := member.CreatedAt
		if member.ActivatedAt != nil && member.ActivatedAt.After(latest) {
			latest = *member.ActivatedAt
		}
		if member.SuspendedAt != nil && member.SuspendedAt.After(latest) {
			latest = *member.SuspendedAt
		}
		if member.EndedAt.Before(latest) {
			return invalidField("ended_at", "must not precede lifecycle history")
		}
	}

	switch member.Status {
	case MemberStatusPending:
		if member.ActivatedAt != nil || member.SuspendedAt != nil || member.EndedAt != nil {
			return invalidField("status", "pending member has lifecycle timestamps")
		}
		if !member.StatusChangedAt.Equal(member.CreatedAt) {
			return invalidField("status_changed_at", "must equal created_at while pending")
		}
	case MemberStatusActive:
		if member.ActivatedAt == nil {
			return invalidField("activated_at", "is required for active member")
		}
		if member.SuspendedAt != nil || member.EndedAt != nil {
			return invalidField("status", "active member has inactive lifecycle timestamps")
		}
	case MemberStatusSuspended:
		if member.ActivatedAt == nil || member.SuspendedAt == nil {
			return invalidField("status", "suspended member requires activation and suspension")
		}
		if member.EndedAt != nil {
			return invalidField("ended_at", "must be empty before the relationship ends")
		}
		if !member.StatusChangedAt.Equal(*member.SuspendedAt) {
			return invalidField("status_changed_at", "must equal suspended_at")
		}
	case MemberStatusEnded:
		if member.EndedAt == nil {
			return invalidField("ended_at", "is required for ended member")
		}
		if !member.StatusChangedAt.Equal(*member.EndedAt) {
			return invalidField("status_changed_at", "must equal ended_at")
		}
	}
	return nil
}

func (member Member) Transition(next MemberStatus, at time.Time) (Member, error) {
	if err := member.Validate(); err != nil {
		return Member{}, err
	}
	if !member.Status.CanTransitionTo(next) {
		return Member{}, fmt.Errorf("%w: %s to %s", ErrInvalidTransition, member.Status, next)
	}
	if at.IsZero() || at.Before(member.UpdatedAt) {
		return Member{}, invalidField("transition_at", "must not precede the current version")
	}

	member.Status = next
	member.StatusChangedAt = at
	member.UpdatedAt = at
	member.Version++

	switch next {
	case MemberStatusActive:
		if member.ActivatedAt == nil {
			member.ActivatedAt = timePointer(at)
		}
		member.SuspendedAt = nil
	case MemberStatusSuspended:
		member.SuspendedAt = timePointer(at)
	case MemberStatusEnded:
		member.EndedAt = timePointer(at)
	}
	if err := member.Validate(); err != nil {
		return Member{}, err
	}
	return member, nil
}

func (member Member) EligibleForStaffAccess() bool {
	return member.Status == MemberStatusActive
}

type BusinessArm string

const (
	BusinessArmAcademy     BusinessArm = "academy"
	BusinessArmConsulting  BusinessArm = "consulting"
	BusinessArmContracting BusinessArm = "contracting"
	BusinessArmStaffing    BusinessArm = "staffing"
)

func (arm BusinessArm) Valid() bool {
	switch arm {
	case BusinessArmAcademy, BusinessArmConsulting,
		BusinessArmContracting, BusinessArmStaffing:
		return true
	default:
		return false
	}
}

type ArmMembershipStatus string

const (
	ArmMembershipStatusActive ArmMembershipStatus = "active"
	ArmMembershipStatusEnded  ArmMembershipStatus = "ended"
)

func (status ArmMembershipStatus) Valid() bool {
	return status == ArmMembershipStatusActive || status == ArmMembershipStatusEnded
}

type ArmMembership struct {
	ID              ArmMembershipID
	MemberID        MemberID
	Arm             BusinessArm
	Status          ArmMembershipStatus
	StartsAt        time.Time
	ScheduledEndsAt *time.Time
	EndedAt         *time.Time
	Version         int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func NewArmMembership(
	id ArmMembershipID,
	memberID MemberID,
	arm BusinessArm,
	startsAt time.Time,
	scheduledEndsAt *time.Time,
	createdAt time.Time,
) (ArmMembership, error) {
	membership := ArmMembership{
		ID:              id,
		MemberID:        memberID,
		Arm:             arm,
		Status:          ArmMembershipStatusActive,
		StartsAt:        startsAt,
		ScheduledEndsAt: cloneTime(scheduledEndsAt),
		Version:         1,
		CreatedAt:       createdAt,
		UpdatedAt:       createdAt,
	}
	if err := membership.Validate(); err != nil {
		return ArmMembership{}, err
	}
	return membership, nil
}

func (membership ArmMembership) Validate() error {
	if err := validateUUID("arm_membership_id", string(membership.ID)); err != nil {
		return err
	}
	if err := validateUUID("member_id", string(membership.MemberID)); err != nil {
		return err
	}
	if !membership.Arm.Valid() {
		return invalidField("arm", "is unsupported")
	}
	if !membership.Status.Valid() {
		return invalidField("status", "is unsupported")
	}
	if membership.Version < 1 {
		return invalidField("version", "must be greater than zero")
	}
	if err := validateTimeline(membership.CreatedAt, membership.UpdatedAt); err != nil {
		return err
	}
	if membership.StartsAt.IsZero() {
		return invalidField("starts_at", "is required")
	}
	if membership.ScheduledEndsAt != nil &&
		!membership.ScheduledEndsAt.After(membership.StartsAt) {
		return invalidField("scheduled_ends_at", "must be after starts_at")
	}
	if membership.EndedAt != nil {
		if err := validateWithinTimeline(
			"ended_at",
			*membership.EndedAt,
			membership.CreatedAt,
			membership.UpdatedAt,
		); err != nil {
			return err
		}
	}
	if membership.Status == ArmMembershipStatusActive && membership.EndedAt != nil {
		return invalidField("ended_at", "must be empty for active membership")
	}
	if membership.Status == ArmMembershipStatusEnded && membership.EndedAt == nil {
		return invalidField("ended_at", "is required for ended membership")
	}
	return nil
}

func (membership ArmMembership) EffectiveAt(at time.Time) bool {
	if at.IsZero() || at.Before(membership.StartsAt) {
		return false
	}
	if membership.ScheduledEndsAt != nil && !at.Before(*membership.ScheduledEndsAt) {
		return false
	}
	if membership.EndedAt != nil && !at.Before(*membership.EndedAt) {
		return false
	}
	return true
}

func (membership ArmMembership) End(at time.Time) (ArmMembership, error) {
	if err := membership.Validate(); err != nil {
		return ArmMembership{}, err
	}
	if membership.Status != ArmMembershipStatusActive {
		return ArmMembership{}, fmt.Errorf("%w: arm membership is already ended", ErrInvalidTransition)
	}
	if at.IsZero() || at.Before(membership.UpdatedAt) {
		return ArmMembership{}, invalidField("ended_at", "must not precede the current version")
	}
	membership.Status = ArmMembershipStatusEnded
	membership.EndedAt = timePointer(at)
	membership.UpdatedAt = at
	membership.Version++
	if err := membership.Validate(); err != nil {
		return ArmMembership{}, err
	}
	return membership, nil
}

// ApplicationAccessRequirement is a product-entry policy, not a persisted
// Workforce grant. Identity owns the named permission and its assignments.
type ApplicationAccessRequirement struct {
	PermissionKey string
}

func NewApplicationAccessRequirement(permissionKey string) (ApplicationAccessRequirement, error) {
	requirement := ApplicationAccessRequirement{PermissionKey: permissionKey}
	if err := requirement.Validate(); err != nil {
		return ApplicationAccessRequirement{}, err
	}
	return requirement, nil
}

func (requirement ApplicationAccessRequirement) Validate() error {
	return validatePermissionKey(requirement.PermissionKey)
}

func (requirement ApplicationAccessRequirement) Allows(
	member Member,
	identityPermissionGranted bool,
) bool {
	return requirement.Validate() == nil &&
		member.Validate() == nil &&
		member.EligibleForStaffAccess() &&
		identityPermissionGranted
}

type validationError struct {
	field  string
	reason string
}

func (err validationError) Error() string {
	return fmt.Sprintf("%s: %s %s", ErrInvalidModel, err.field, err.reason)
}

func (validationError) Unwrap() error {
	return ErrInvalidModel
}

func invalidField(field string, reason string) error {
	return validationError{field: field, reason: reason}
}

func validateUUID(field string, value string) error {
	parsed, err := uuid.Parse(value)
	if err != nil || parsed.String() != value {
		return invalidField(field, "must be a canonical lowercase UUID")
	}
	return nil
}

func validateTimeline(createdAt time.Time, updatedAt time.Time) error {
	if createdAt.IsZero() {
		return invalidField("created_at", "is required")
	}
	if updatedAt.IsZero() {
		return invalidField("updated_at", "is required")
	}
	if updatedAt.Before(createdAt) {
		return invalidField("updated_at", "must not precede created_at")
	}
	return nil
}

func validateWithinTimeline(field string, value, createdAt, updatedAt time.Time) error {
	if value.IsZero() {
		return invalidField(field, "is required")
	}
	if value.Before(createdAt) || value.After(updatedAt) {
		return invalidField(field, "must be within the model timeline")
	}
	return nil
}

func validatePermissionKey(value string) error {
	if value == "" {
		return invalidField("permission_key", "is required")
	}
	if len(value) > maxPermissionKeyLength {
		return invalidField("permission_key", "is too long")
	}
	if value != strings.ToLower(value) {
		return invalidField("permission_key", "must be lowercase")
	}
	if value[0] < 'a' || value[0] > 'z' || !strings.Contains(value, ".") {
		return invalidField("permission_key", "must be namespaced and begin with a letter")
	}
	previousSeparator := false
	for _, character := range value {
		separator := character == '.' || character == '_' || character == '-'
		if separator {
			if previousSeparator {
				return invalidField("permission_key", "contains adjacent separators")
			}
			previousSeparator = true
			continue
		}
		if character < 'a' || character > 'z' {
			if character < '0' || character > '9' {
				return invalidField("permission_key", "contains an unsupported character")
			}
		}
		previousSeparator = false
	}
	if previousSeparator {
		return invalidField("permission_key", "must not end with a separator")
	}
	return nil
}

func timePointer(value time.Time) *time.Time {
	return &value
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	return timePointer(*value)
}
