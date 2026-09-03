package identity

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const PermissionManageStaffApplicationAccess = "workforce.application_access.manage"

var (
	ErrStaffAccessUnavailable     = errors.New("identity staff application access is unavailable")
	ErrStaffAccessForbidden       = errors.New("identity staff application access is not permitted")
	ErrStaffAccessSubjectInactive = errors.New("identity staff application access subject is not active")
	ErrStaffAccessRoleMismatch    = errors.New("identity role does not provide the requested application permission")
	ErrStaffAccessConflict        = errors.New("identity staff application access conflicts with existing state")
	ErrStaffAccessGrantNotFound   = errors.New("identity staff application access grant not found")
	ErrStaffAccessConcurrent      = errors.New("identity staff application access changed concurrently")
)

type StaffApplicationAccessGrantID string

type StaffApplicationAccessStatus string

const (
	StaffApplicationAccessActive  StaffApplicationAccessStatus = "active"
	StaffApplicationAccessRevoked StaffApplicationAccessStatus = "revoked"
)

type StaffApplicationAccessGrant struct {
	ID               StaffApplicationAccessGrantID
	UserID           UserID
	RoleID           RoleID
	PermissionID     PermissionID
	RoleAssignmentID RoleAssignmentID
	Status           StaffApplicationAccessStatus
	GrantedBy        UserID
	RevokedBy        *UserID
	GrantedAt        time.Time
	RevokedAt        *time.Time
	Version          int64
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func (grant StaffApplicationAccessGrant) Validate() error {
	if !isCanonicalUUID(string(grant.ID)) {
		return invalidField("staff_application_access_grant_id", "must be a canonical UUID")
	}
	for _, validation := range []error{
		validateUserID(grant.UserID), validateRoleID(grant.RoleID),
		validatePermissionID(grant.PermissionID), validateRoleAssignmentID(grant.RoleAssignmentID),
		validateUserID(grant.GrantedBy), validateTimeline(grant.CreatedAt, grant.UpdatedAt),
	} {
		if validation != nil {
			return validation
		}
	}
	if grant.Version < 1 {
		return invalidField("version", "must be greater than zero")
	}
	if grant.GrantedAt.Before(grant.CreatedAt) || grant.GrantedAt.After(grant.UpdatedAt) {
		return invalidField("granted_at", "must be within the model timeline")
	}
	switch grant.Status {
	case StaffApplicationAccessActive:
		if grant.RevokedBy != nil || grant.RevokedAt != nil {
			return invalidField("staff_application_access_status", "active grant has revocation state")
		}
	case StaffApplicationAccessRevoked:
		if grant.RevokedBy == nil || grant.RevokedAt == nil {
			return invalidField("staff_application_access_status", "revoked grant requires revocation state")
		}
		if err := validateUserID(*grant.RevokedBy); err != nil {
			return err
		}
		if grant.RevokedAt.Before(grant.GrantedAt) || grant.RevokedAt.After(grant.UpdatedAt) {
			return invalidField("revoked_at", "must be within the model timeline")
		}
	default:
		return invalidField("staff_application_access_status", "is unsupported")
	}
	return nil
}

type StaffApplicationAccessResult struct {
	Grant    StaffApplicationAccessGrant
	Replayed bool
}

type StaffApplicationAccessView struct {
	Grant         StaffApplicationAccessGrant
	RoleKey       string
	PermissionKey string
}

type StaffApplicationAccessPage struct {
	Items  []StaffApplicationAccessView
	Total  int
	Limit  int
	Offset int
}

type StaffApplicationAccessStore interface {
	GrantStaffApplicationAccess(
		context.Context,
		StaffApplicationAccessGrant,
		RoleAssignment,
		string,
		string,
	) (StaffApplicationAccessResult, error)
	RevokeStaffApplicationAccess(
		context.Context,
		StaffApplicationAccessGrantID,
		int64,
		UserID,
		time.Time,
	) (StaffApplicationAccessResult, error)
	RevokeAllStaffApplicationAccess(
		context.Context,
		UserID,
		UserID,
		time.Time,
	) ([]StaffApplicationAccessGrant, error)
	ListStaffApplicationAccess(
		context.Context,
		UserID,
		*StaffApplicationAccessStatus,
		int,
		int,
	) (StaffApplicationAccessPage, error)
}

type GrantStaffApplicationAccessInput struct {
	ActorID       UserID
	UserID        UserID
	RoleKey       string
	PermissionKey string
}

type RevokeStaffApplicationAccessInput struct {
	ActorID         UserID
	GrantID         StaffApplicationAccessGrantID
	ExpectedVersion int64
}

type RevokeAllStaffApplicationAccessInput struct {
	ActorID UserID
	UserID  UserID
}

type ListStaffApplicationAccessInput struct {
	ActorID UserID
	UserID  UserID
	Status  *StaffApplicationAccessStatus
	Limit   int
	Offset  int
}

type StaffApplicationAccessService struct {
	store      StaffApplicationAccessStore
	authorizer InvitationAuthorizer
	ids        IdentityIDGenerator
	clock      AuthenticationClock
}

func NewStaffApplicationAccessService(
	store StaffApplicationAccessStore,
	authorizer InvitationAuthorizer,
	ids IdentityIDGenerator,
	clock AuthenticationClock,
) (*StaffApplicationAccessService, error) {
	if store == nil || authorizer == nil || ids == nil || clock == nil {
		return nil, ErrStaffAccessUnavailable
	}
	return &StaffApplicationAccessService{store: store, authorizer: authorizer, ids: ids, clock: clock}, nil
}

func NewPostgreSQLStaffApplicationAccessService(db SessionDatabase) (*StaffApplicationAccessService, error) {
	if db == nil {
		return nil, ErrStaffAccessUnavailable
	}
	authorizer, err := NewPostgreSQLAuthorizationService(db)
	if err != nil {
		return nil, err
	}
	return NewStaffApplicationAccessService(
		NewPostgreSQLStaffApplicationAccessStore(db), authorizer,
		randomIdentityIDGenerator{}, utcAuthenticationClock{},
	)
}

func (service *StaffApplicationAccessService) Grant(
	ctx context.Context,
	input GrantStaffApplicationAccessInput,
) (StaffApplicationAccessResult, error) {
	if err := service.validateActor(ctx, input.ActorID); err != nil {
		return StaffApplicationAccessResult{}, err
	}
	if err := validateUserID(input.UserID); err != nil {
		return StaffApplicationAccessResult{}, err
	}
	if err := validateKey("role_key", input.RoleKey); err != nil {
		return StaffApplicationAccessResult{}, err
	}
	if err := validateKey("permission_key", input.PermissionKey); err != nil {
		return StaffApplicationAccessResult{}, err
	}
	grantID, err := service.newID("staff application access grant")
	if err != nil {
		return StaffApplicationAccessResult{}, err
	}
	assignmentID, err := service.newID("staff application role assignment")
	if err != nil {
		return StaffApplicationAccessResult{}, err
	}
	now, err := service.now()
	if err != nil {
		return StaffApplicationAccessResult{}, err
	}
	grant := StaffApplicationAccessGrant{
		ID: StaffApplicationAccessGrantID(grantID), UserID: input.UserID,
		Status: StaffApplicationAccessActive, GrantedBy: input.ActorID,
		GrantedAt: now, Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	assignment := RoleAssignment{
		ID: RoleAssignmentID(assignmentID), UserID: input.UserID,
		GrantedBy: &input.ActorID, GrantedAt: now,
	}
	result, err := service.store.GrantStaffApplicationAccess(
		ctx, grant, assignment, input.RoleKey, input.PermissionKey,
	)
	if err != nil {
		return StaffApplicationAccessResult{}, service.failure("grant staff application access", err)
	}
	return result, nil
}

func (service *StaffApplicationAccessService) Revoke(
	ctx context.Context,
	input RevokeStaffApplicationAccessInput,
) (StaffApplicationAccessResult, error) {
	if err := service.validateActor(ctx, input.ActorID); err != nil {
		return StaffApplicationAccessResult{}, err
	}
	if !isCanonicalUUID(string(input.GrantID)) {
		return StaffApplicationAccessResult{}, invalidField("staff_application_access_grant_id", "must be a canonical UUID")
	}
	if input.ExpectedVersion < 1 {
		return StaffApplicationAccessResult{}, invalidField("expected_version", "must be greater than zero")
	}
	now, err := service.now()
	if err != nil {
		return StaffApplicationAccessResult{}, err
	}
	result, err := service.store.RevokeStaffApplicationAccess(
		ctx, input.GrantID, input.ExpectedVersion, input.ActorID, now,
	)
	if err != nil {
		return StaffApplicationAccessResult{}, service.failure("revoke staff application access", err)
	}
	return result, nil
}

func (service *StaffApplicationAccessService) RevokeAll(
	ctx context.Context,
	input RevokeAllStaffApplicationAccessInput,
) ([]StaffApplicationAccessGrant, error) {
	if err := service.validateActor(ctx, input.ActorID); err != nil {
		return nil, err
	}
	if err := validateUserID(input.UserID); err != nil {
		return nil, err
	}
	now, err := service.now()
	if err != nil {
		return nil, err
	}
	grants, err := service.store.RevokeAllStaffApplicationAccess(ctx, input.UserID, input.ActorID, now)
	if err != nil {
		return nil, service.failure("revoke all staff application access", err)
	}
	return grants, nil
}

func (service *StaffApplicationAccessService) List(
	ctx context.Context,
	input ListStaffApplicationAccessInput,
) (StaffApplicationAccessPage, error) {
	if err := service.validateActor(ctx, input.ActorID); err != nil {
		return StaffApplicationAccessPage{}, err
	}
	if err := validateUserID(input.UserID); err != nil {
		return StaffApplicationAccessPage{}, err
	}
	if input.Status != nil && *input.Status != StaffApplicationAccessActive &&
		*input.Status != StaffApplicationAccessRevoked {
		return StaffApplicationAccessPage{}, invalidField("status", "is unsupported")
	}
	if input.Limit < 1 || input.Limit > 100 {
		return StaffApplicationAccessPage{}, invalidField("limit", "must be between 1 and 100")
	}
	if input.Offset < 0 {
		return StaffApplicationAccessPage{}, invalidField("offset", "must not be negative")
	}
	page, err := service.store.ListStaffApplicationAccess(
		ctx, input.UserID, input.Status, input.Limit, input.Offset,
	)
	if err != nil {
		return StaffApplicationAccessPage{}, service.failure("list staff application access", err)
	}
	return page, nil
}

func (service *StaffApplicationAccessService) validateActor(ctx context.Context, actor UserID) error {
	if service == nil || service.store == nil || service.authorizer == nil || service.ids == nil || service.clock == nil {
		return ErrStaffAccessUnavailable
	}
	if err := validateUserID(actor); err != nil {
		return err
	}
	allowed, err := service.authorizer.HasPermission(ctx, actor, PermissionManageStaffApplicationAccess)
	if err != nil {
		return fmt.Errorf("%w: authorize staff application access", ErrStaffAccessUnavailable)
	}
	if !allowed {
		return ErrStaffAccessForbidden
	}
	return nil
}

func (service *StaffApplicationAccessService) newID(label string) (string, error) {
	id, err := service.ids.NewID()
	if err != nil || !isCanonicalUUID(id) {
		return "", fmt.Errorf("%w: generate %s identifier", ErrStaffAccessUnavailable, label)
	}
	return id, nil
}

func (service *StaffApplicationAccessService) now() (time.Time, error) {
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return time.Time{}, ErrStaffAccessUnavailable
	}
	return now, nil
}

func (service *StaffApplicationAccessService) failure(operation string, err error) error {
	for _, known := range []error{
		ErrStaffAccessForbidden, ErrStaffAccessSubjectInactive, ErrStaffAccessRoleMismatch,
		ErrStaffAccessConflict, ErrStaffAccessGrantNotFound, ErrStaffAccessConcurrent,
		ErrInvalidModel,
	} {
		if errors.Is(err, known) {
			return err
		}
	}
	return fmt.Errorf("%w: %s", ErrStaffAccessUnavailable, operation)
}
