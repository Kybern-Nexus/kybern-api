package workforceaccess

import (
	"context"
	"errors"
	"fmt"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
)

var (
	ErrUnavailable        = errors.New("workforce access orchestration is unavailable")
	ErrForbidden          = errors.New("workforce access administration is not permitted")
	ErrConflict           = errors.New("workforce access conflicts with current state")
	ErrInactiveMember     = errors.New("workforce member is not active")
	ErrInvalidInvitation  = errors.New("workforce invitation is invalid")
	ErrConvergencePending = errors.New("workforce access convergence is pending")
)

type IdentityInvitations interface {
	Issue(context.Context, identity.IssueInvitationInput) (identity.CreatedInvitation, error)
	Accept(context.Context, identity.AcceptInvitationInput) (identity.User, error)
	Revoke(context.Context, identity.RevokeInvitationInput) error
}

type IdentityApplicationAccess interface {
	Grant(context.Context, identity.GrantStaffApplicationAccessInput) (identity.StaffApplicationAccessResult, error)
	Revoke(context.Context, identity.RevokeStaffApplicationAccessInput) (identity.StaffApplicationAccessResult, error)
	RevokeAll(context.Context, identity.RevokeAllStaffApplicationAccessInput) ([]identity.StaffApplicationAccessGrant, error)
}

type IdentityPermissionEvaluator interface {
	HasPermission(context.Context, identity.UserID, string) (bool, error)
}

type WorkforceLifecycle interface {
	Onboard(context.Context, workforce.OnboardMemberInput) (workforce.MemberMutationResult, error)
	CurrentMemberByUser(context.Context, workforce.UserID) (workforce.Member, error)
	Member(context.Context, workforce.MemberID) (workforce.Member, error)
	Activate(context.Context, workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error)
	Suspend(context.Context, workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error)
	Offboard(context.Context, workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error)
}

type InviteStaffInput struct {
	ActorID      identity.UserID
	Email        string
	Relationship workforce.RelationshipKind
}

type StaffInvitation struct {
	Identity identity.CreatedInvitation
	Member   workforce.Member
}

type AcceptStaffInvitationInput struct {
	Token    string
	Password []byte
}

type AcceptedStaffInvitation struct {
	User     identity.User
	Member   workforce.Member
	Replayed bool
}

type GrantApplicationAccessInput struct {
	ActorID       identity.UserID
	MemberID      workforce.MemberID
	RoleKey       string
	PermissionKey string
}

type RevokeApplicationAccessInput struct {
	ActorID         identity.UserID
	GrantID         identity.StaffApplicationAccessGrantID
	ExpectedVersion int64
}

type ChangeMemberAuthorityInput struct {
	ActorID         identity.UserID
	MemberID        workforce.MemberID
	ExpectedVersion int64
}

type MemberAuthorityChange struct {
	Transition    workforce.MemberTransitionResult
	RevokedGrants []identity.StaffApplicationAccessGrant
}

type Service struct {
	invitations IdentityInvitations
	access      IdentityApplicationAccess
	permissions IdentityPermissionEvaluator
	workforce   WorkforceLifecycle
}

func NewService(
	invitations IdentityInvitations,
	access IdentityApplicationAccess,
	permissions IdentityPermissionEvaluator,
	lifecycle WorkforceLifecycle,
) (*Service, error) {
	if invitations == nil || access == nil || permissions == nil || lifecycle == nil {
		return nil, ErrUnavailable
	}
	return &Service{
		invitations: invitations, access: access,
		permissions: permissions, workforce: lifecycle,
	}, nil
}

func NewPostgreSQLService(db identity.SessionDatabase) (*Service, error) {
	if db == nil {
		return nil, ErrUnavailable
	}
	invitations, err := identity.NewPostgreSQLInvitationService(db, identity.DefaultInvitationConfig())
	if err != nil {
		return nil, ErrUnavailable
	}
	access, err := identity.NewPostgreSQLStaffApplicationAccessService(db)
	if err != nil {
		return nil, ErrUnavailable
	}
	permissions, err := identity.NewPostgreSQLAuthorizationService(db)
	if err != nil {
		return nil, ErrUnavailable
	}
	lifecycle, err := workforce.NewPostgreSQLService(db)
	if err != nil {
		return nil, ErrUnavailable
	}
	return NewService(invitations, access, permissions, lifecycle)
}

func (service *Service) InviteStaff(ctx context.Context, input InviteStaffInput) (StaffInvitation, error) {
	if service == nil {
		return StaffInvitation{}, ErrUnavailable
	}
	if err := service.requireActiveActor(ctx, input.ActorID); err != nil {
		return StaffInvitation{}, err
	}
	created, err := service.invitations.Issue(ctx, identity.IssueInvitationInput{
		InvitedBy: input.ActorID, Email: input.Email,
		Target: identity.InvitationTargetWorkforceMember,
	})
	if err != nil {
		return StaffInvitation{}, service.mapIdentityError(err)
	}
	member, err := service.workforce.Onboard(ctx, workforce.OnboardMemberInput{
		UserID: workforce.UserID(created.User.ID), Relationship: input.Relationship,
	})
	if err != nil {
		compensationErr := service.invitations.Revoke(ctx, identity.RevokeInvitationInput{
			RevokedBy: input.ActorID, InvitationID: created.Secret.ID,
			Reason: "workforce_onboarding_failed",
		})
		if compensationErr != nil {
			return StaffInvitation{}, ErrConvergencePending
		}
		return StaffInvitation{}, service.mapWorkforceError(err)
	}
	return StaffInvitation{Identity: created, Member: member.Member}, nil
}

func (service *Service) AcceptStaffInvitation(
	ctx context.Context,
	input AcceptStaffInvitationInput,
) (AcceptedStaffInvitation, error) {
	if service == nil {
		return AcceptedStaffInvitation{}, ErrUnavailable
	}
	user, err := service.invitations.Accept(ctx, identity.AcceptInvitationInput{
		Token: input.Token, Password: input.Password,
		Target: identity.InvitationTargetWorkforceMember,
	})
	if err != nil {
		return AcceptedStaffInvitation{}, service.mapIdentityError(err)
	}
	member, err := service.workforce.CurrentMemberByUser(ctx, workforce.UserID(user.ID))
	if err != nil {
		return AcceptedStaffInvitation{}, service.mapWorkforceError(err)
	}
	switch member.Status {
	case workforce.MemberStatusPending:
		activated, activateErr := service.workforce.Activate(ctx, workforce.ChangeMemberStatusInput{
			MemberID: member.ID, ExpectedVersion: member.Version,
		})
		if activateErr != nil {
			return AcceptedStaffInvitation{}, service.mapWorkforceError(activateErr)
		}
		return AcceptedStaffInvitation{User: user, Member: activated.Member, Replayed: activated.Replayed}, nil
	case workforce.MemberStatusActive:
		return AcceptedStaffInvitation{User: user, Member: member, Replayed: true}, nil
	default:
		return AcceptedStaffInvitation{}, ErrConflict
	}
}

func (service *Service) GrantApplicationAccess(
	ctx context.Context,
	input GrantApplicationAccessInput,
) (identity.StaffApplicationAccessResult, error) {
	if service == nil {
		return identity.StaffApplicationAccessResult{}, ErrUnavailable
	}
	if err := service.requireActiveActor(ctx, input.ActorID); err != nil {
		return identity.StaffApplicationAccessResult{}, err
	}
	member, err := service.workforce.Member(ctx, input.MemberID)
	if err != nil {
		return identity.StaffApplicationAccessResult{}, service.mapWorkforceError(err)
	}
	if !member.EligibleForStaffAccess() {
		return identity.StaffApplicationAccessResult{}, ErrInactiveMember
	}
	result, err := service.access.Grant(ctx, identity.GrantStaffApplicationAccessInput{
		ActorID: input.ActorID, UserID: identity.UserID(member.UserID),
		RoleKey: input.RoleKey, PermissionKey: input.PermissionKey,
	})
	if err != nil {
		return identity.StaffApplicationAccessResult{}, service.mapIdentityError(err)
	}
	current, currentErr := service.workforce.Member(ctx, member.ID)
	if currentErr == nil && current.Status == workforce.MemberStatusActive && current.Version == member.Version {
		return result, nil
	}
	_, revokeErr := service.access.Revoke(ctx, identity.RevokeStaffApplicationAccessInput{
		ActorID: input.ActorID, GrantID: result.Grant.ID,
		ExpectedVersion: result.Grant.Version,
	})
	if revokeErr != nil {
		return identity.StaffApplicationAccessResult{}, ErrConvergencePending
	}
	return identity.StaffApplicationAccessResult{}, ErrInactiveMember
}

func (service *Service) RevokeApplicationAccess(
	ctx context.Context,
	input RevokeApplicationAccessInput,
) (identity.StaffApplicationAccessResult, error) {
	if service == nil {
		return identity.StaffApplicationAccessResult{}, ErrUnavailable
	}
	if err := service.requireActiveActor(ctx, input.ActorID); err != nil {
		return identity.StaffApplicationAccessResult{}, err
	}
	result, err := service.access.Revoke(ctx, identity.RevokeStaffApplicationAccessInput{
		ActorID: input.ActorID, GrantID: input.GrantID,
		ExpectedVersion: input.ExpectedVersion,
	})
	if err != nil {
		return identity.StaffApplicationAccessResult{}, service.mapIdentityError(err)
	}
	return result, nil
}

func (service *Service) SuspendMember(
	ctx context.Context,
	input ChangeMemberAuthorityInput,
) (MemberAuthorityChange, error) {
	return service.changeMemberAuthority(ctx, input, false)
}

func (service *Service) OffboardMember(
	ctx context.Context,
	input ChangeMemberAuthorityInput,
) (MemberAuthorityChange, error) {
	return service.changeMemberAuthority(ctx, input, true)
}

func (service *Service) AllowsApplicationAccess(
	ctx context.Context,
	userID identity.UserID,
	permissionKey string,
) (bool, error) {
	if service == nil {
		return false, ErrUnavailable
	}
	member, err := service.workforce.CurrentMemberByUser(ctx, workforce.UserID(userID))
	if errors.Is(err, workforce.ErrMemberNotFound) || (err == nil && !member.EligibleForStaffAccess()) {
		return false, nil
	}
	if err != nil {
		return false, service.mapWorkforceError(err)
	}
	allowed, err := service.permissions.HasPermission(ctx, userID, permissionKey)
	if err != nil {
		return false, service.mapIdentityError(err)
	}
	return allowed, nil
}

func (service *Service) changeMemberAuthority(
	ctx context.Context,
	input ChangeMemberAuthorityInput,
	offboard bool,
) (MemberAuthorityChange, error) {
	if service == nil {
		return MemberAuthorityChange{}, ErrUnavailable
	}
	if err := service.requireActiveActor(ctx, input.ActorID); err != nil {
		return MemberAuthorityChange{}, err
	}
	change := workforce.ChangeMemberStatusInput{
		MemberID: input.MemberID, ExpectedVersion: input.ExpectedVersion,
	}
	var transition workforce.MemberTransitionResult
	var err error
	if offboard {
		transition, err = service.workforce.Offboard(ctx, change)
	} else {
		transition, err = service.workforce.Suspend(ctx, change)
	}
	if err != nil {
		return MemberAuthorityChange{}, service.mapWorkforceError(err)
	}
	result := MemberAuthorityChange{Transition: transition}
	revoked, err := service.access.RevokeAll(ctx, identity.RevokeAllStaffApplicationAccessInput{
		ActorID: input.ActorID, UserID: identity.UserID(transition.Member.UserID),
	})
	if err != nil {
		return result, fmt.Errorf("%w: staff-only grants were not fully revoked", ErrConvergencePending)
	}
	result.RevokedGrants = revoked
	return result, nil
}

func (service *Service) requireActiveActor(ctx context.Context, actor identity.UserID) error {
	member, err := service.workforce.CurrentMemberByUser(ctx, workforce.UserID(actor))
	if errors.Is(err, workforce.ErrMemberNotFound) || (err == nil && !member.EligibleForStaffAccess()) {
		return ErrForbidden
	}
	if err != nil {
		return service.mapWorkforceError(err)
	}
	return nil
}

func (service *Service) mapIdentityError(err error) error {
	switch {
	case errors.Is(err, identity.ErrInvitationForbidden), errors.Is(err, identity.ErrStaffAccessForbidden):
		return ErrForbidden
	case errors.Is(err, identity.ErrInvalidInvitation):
		return ErrInvalidInvitation
	case errors.Is(err, identity.ErrInvitationConflict), errors.Is(err, identity.ErrStaffAccessConflict),
		errors.Is(err, identity.ErrStaffAccessConcurrent), errors.Is(err, identity.ErrStaffAccessRoleMismatch),
		errors.Is(err, identity.ErrStaffAccessSubjectInactive):
		return ErrConflict
	case errors.Is(err, identity.ErrInvalidModel):
		return err
	default:
		return ErrUnavailable
	}
}

func (service *Service) mapWorkforceError(err error) error {
	switch {
	case errors.Is(err, workforce.ErrConflict), errors.Is(err, workforce.ErrConcurrentUpdate),
		errors.Is(err, workforce.ErrInvalidTransition):
		return ErrConflict
	case errors.Is(err, workforce.ErrInvalidModel):
		return err
	case errors.Is(err, workforce.ErrMemberNotFound):
		return ErrConflict
	default:
		return ErrUnavailable
	}
}
