package workforce

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

type IDGenerator interface{ NewID() string }
type Clock interface{ Now() time.Time }

type OnboardMemberInput struct {
	ActorID      UserID
	UserID       UserID
	Relationship RelationshipKind
}

type ChangeMemberStatusInput struct {
	ActorID         UserID
	MemberID        MemberID
	ExpectedVersion int64
}

type AssignArmInput struct {
	ActorID         UserID
	MemberID        MemberID
	Arm             BusinessArm
	StartsAt        time.Time
	ScheduledEndsAt *time.Time
}

type EndArmInput struct {
	ActorID         UserID
	MembershipID    ArmMembershipID
	ExpectedVersion int64
}

// Service implements Workforce lifecycle policy without depending on Identity
// storage or authorization adapters. WFM-005 composes this boundary with staff
// invitations and explicit application-access administration.
type Service struct {
	store Store
	ids   IDGenerator
	clock Clock
}

func NewService(store Store, ids IDGenerator, clock Clock) (*Service, error) {
	if store == nil || ids == nil || clock == nil {
		return nil, ErrUnavailable
	}
	return &Service{store: store, ids: ids, clock: clock}, nil
}

func NewPostgreSQLService(db Database) (*Service, error) {
	if db == nil {
		return nil, ErrUnavailable
	}
	return NewService(NewPostgreSQLStore(db), randomIDGenerator{}, utcClock{})
}

func (service *Service) Onboard(ctx context.Context, input OnboardMemberInput) (MemberMutationResult, error) {
	if service == nil {
		return MemberMutationResult{}, ErrUnavailable
	}
	if err := validateUUID("user_id", string(input.UserID)); err != nil {
		return MemberMutationResult{}, err
	}
	if err := validateUUID("actor_id", string(input.ActorID)); err != nil {
		return MemberMutationResult{}, err
	}
	if !input.Relationship.Valid() {
		return MemberMutationResult{}, invalidField("relationship", "is unsupported")
	}
	now, err := service.now()
	if err != nil {
		return MemberMutationResult{}, err
	}
	id := MemberID(service.ids.NewID())
	if err := validateUUID("member_id", string(id)); err != nil {
		return MemberMutationResult{}, fmt.Errorf("%w: generate member identifier", ErrUnavailable)
	}
	member, err := NewMember(id, input.UserID, input.Relationship, now)
	if err != nil {
		return MemberMutationResult{}, err
	}
	result, err := service.store.CreateMember(ctx, member, input.ActorID)
	if err != nil {
		return MemberMutationResult{}, service.failure("onboard member", err)
	}
	return result, nil
}

func (service *Service) Member(ctx context.Context, id MemberID) (Member, error) {
	if service == nil {
		return Member{}, ErrUnavailable
	}
	if err := validateUUID("member_id", string(id)); err != nil {
		return Member{}, err
	}
	value, err := service.store.Member(ctx, id)
	if err != nil {
		return Member{}, service.failure("load member", err)
	}
	return value, nil
}

func (service *Service) CurrentMemberByUser(ctx context.Context, userID UserID) (Member, error) {
	if service == nil {
		return Member{}, ErrUnavailable
	}
	if err := validateUUID("user_id", string(userID)); err != nil {
		return Member{}, err
	}
	value, err := service.store.CurrentMemberByUser(ctx, userID)
	if err != nil {
		return Member{}, service.failure("load current member", err)
	}
	return value, nil
}

func (service *Service) ListMembers(ctx context.Context, filters MemberFilters) (MemberPage, error) {
	if service == nil {
		return MemberPage{}, ErrUnavailable
	}
	if filters.Status != nil && !filters.Status.Valid() {
		return MemberPage{}, invalidField("status", "is unsupported")
	}
	if filters.Relationship != nil && !filters.Relationship.Valid() {
		return MemberPage{}, invalidField("relationship", "is unsupported")
	}
	if filters.Limit < 1 || filters.Limit > 100 {
		return MemberPage{}, invalidField("limit", "must be between 1 and 100")
	}
	if filters.Offset < 0 {
		return MemberPage{}, invalidField("offset", "must not be negative")
	}
	page, err := service.store.ListMembers(ctx, filters)
	if err != nil {
		return MemberPage{}, service.failure("list members", err)
	}
	return page, nil
}

func (service *Service) Activate(ctx context.Context, input ChangeMemberStatusInput) (MemberTransitionResult, error) {
	return service.transition(ctx, input, MemberStatusActive)
}

func (service *Service) Suspend(ctx context.Context, input ChangeMemberStatusInput) (MemberTransitionResult, error) {
	return service.transition(ctx, input, MemberStatusSuspended)
}

func (service *Service) Reactivate(ctx context.Context, input ChangeMemberStatusInput) (MemberTransitionResult, error) {
	return service.transition(ctx, input, MemberStatusActive)
}

func (service *Service) Offboard(ctx context.Context, input ChangeMemberStatusInput) (MemberTransitionResult, error) {
	return service.transition(ctx, input, MemberStatusEnded)
}

func (service *Service) AssignArm(ctx context.Context, input AssignArmInput) (ArmMembershipMutationResult, error) {
	if service == nil {
		return ArmMembershipMutationResult{}, ErrUnavailable
	}
	if err := validateUUID("member_id", string(input.MemberID)); err != nil {
		return ArmMembershipMutationResult{}, err
	}
	if err := validateUUID("actor_id", string(input.ActorID)); err != nil {
		return ArmMembershipMutationResult{}, err
	}
	if !input.Arm.Valid() {
		return ArmMembershipMutationResult{}, invalidField("arm", "is unsupported")
	}
	now, err := service.now()
	if err != nil {
		return ArmMembershipMutationResult{}, err
	}
	id := ArmMembershipID(service.ids.NewID())
	if err := validateUUID("arm_membership_id", string(id)); err != nil {
		return ArmMembershipMutationResult{}, fmt.Errorf("%w: generate arm membership identifier", ErrUnavailable)
	}
	membership, err := NewArmMembership(
		id, input.MemberID, input.Arm,
		input.StartsAt, input.ScheduledEndsAt, now,
	)
	if err != nil {
		return ArmMembershipMutationResult{}, err
	}
	result, err := service.store.CreateArmMembership(ctx, membership, input.ActorID)
	if err != nil {
		return ArmMembershipMutationResult{}, service.failure("assign arm membership", err)
	}
	return result, nil
}

func (service *Service) ArmMembership(ctx context.Context, id ArmMembershipID) (ArmMembership, error) {
	if service == nil {
		return ArmMembership{}, ErrUnavailable
	}
	if err := validateUUID("arm_membership_id", string(id)); err != nil {
		return ArmMembership{}, err
	}
	value, err := service.store.ArmMembership(ctx, id)
	if err != nil {
		return ArmMembership{}, service.failure("load arm membership", err)
	}
	return value, nil
}

func (service *Service) ListArmMemberships(ctx context.Context, memberID MemberID) ([]ArmMembership, error) {
	if service == nil {
		return nil, ErrUnavailable
	}
	if err := validateUUID("member_id", string(memberID)); err != nil {
		return nil, err
	}
	values, err := service.store.ListArmMemberships(ctx, memberID)
	if err != nil {
		return nil, service.failure("list arm memberships", err)
	}
	return values, nil
}

func (service *Service) EndArm(ctx context.Context, input EndArmInput) (ArmMembershipMutationResult, error) {
	if service == nil {
		return ArmMembershipMutationResult{}, ErrUnavailable
	}
	if err := validateUUID("arm_membership_id", string(input.MembershipID)); err != nil {
		return ArmMembershipMutationResult{}, err
	}
	if err := validateUUID("actor_id", string(input.ActorID)); err != nil {
		return ArmMembershipMutationResult{}, err
	}
	if input.ExpectedVersion < 1 {
		return ArmMembershipMutationResult{}, invalidField("expected_version", "must be greater than zero")
	}
	now, err := service.now()
	if err != nil {
		return ArmMembershipMutationResult{}, err
	}
	result, err := service.store.EndArmMembership(ctx, input.MembershipID, input.ExpectedVersion, now, input.ActorID)
	if err != nil {
		return ArmMembershipMutationResult{}, service.failure("end arm membership", err)
	}
	return result, nil
}

func (service *Service) transition(
	ctx context.Context,
	input ChangeMemberStatusInput,
	next MemberStatus,
) (MemberTransitionResult, error) {
	if service == nil {
		return MemberTransitionResult{}, ErrUnavailable
	}
	if err := validateUUID("member_id", string(input.MemberID)); err != nil {
		return MemberTransitionResult{}, err
	}
	if err := validateUUID("actor_id", string(input.ActorID)); err != nil {
		return MemberTransitionResult{}, err
	}
	if input.ExpectedVersion < 1 {
		return MemberTransitionResult{}, invalidField("expected_version", "must be greater than zero")
	}
	now, err := service.now()
	if err != nil {
		return MemberTransitionResult{}, err
	}
	result, err := service.store.TransitionMember(ctx, input.MemberID, input.ExpectedVersion, next, now, input.ActorID)
	if err != nil {
		return MemberTransitionResult{}, service.failure("change member lifecycle", err)
	}
	return result, nil
}

func (service *Service) now() (time.Time, error) {
	value := service.clock.Now().UTC()
	if value.IsZero() {
		return time.Time{}, ErrUnavailable
	}
	return value, nil
}

func (service *Service) failure(operation string, err error) error {
	for _, known := range []error{
		ErrMemberNotFound, ErrArmMembershipNotFound, ErrConflict,
		ErrConcurrentUpdate, ErrInvalidModel, ErrInvalidTransition,
	} {
		if errors.Is(err, known) {
			return err
		}
	}
	return fmt.Errorf("%w: %s", ErrUnavailable, operation)
}

type randomIDGenerator struct{}

func (randomIDGenerator) NewID() string { return uuid.NewString() }

type utcClock struct{}

func (utcClock) Now() time.Time { return time.Now().UTC() }
