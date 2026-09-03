package workforceaccess

import (
	"context"
	"errors"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
)

const (
	testActorID  identity.UserID                        = "b1000000-0000-4000-8000-000000000001"
	testUserID   identity.UserID                        = "b1000000-0000-4000-8000-000000000002"
	testMemberID workforce.MemberID                     = "b1000000-0000-4000-8000-000000000003"
	testGrantID  identity.StaffApplicationAccessGrantID = "b1000000-0000-4000-8000-000000000004"
)

func TestInviteStaffRequiresActiveWorkforceAdministrator(t *testing.T) {
	invitations := &identityInvitationsStub{}
	lifecycle := completeWorkforceLifecycleStub()
	lifecycle.current = func(context.Context, workforce.UserID) (workforce.Member, error) {
		return memberForAccess(testMemberID, workforce.UserID(testActorID), workforce.MemberStatusSuspended, 3), nil
	}
	service := newServiceForTest(t, invitations, &identityAccessStub{}, &permissionStub{}, lifecycle)

	_, err := service.InviteStaff(context.Background(), InviteStaffInput{
		ActorID: testActorID, Email: "engineer@example.com",
		Relationship: workforce.RelationshipEmployee,
	})
	if !errors.Is(err, ErrForbidden) || invitations.issueCalls != 0 {
		t.Fatalf("inactive administrator InviteStaff() error/calls = %v/%d", err, invitations.issueCalls)
	}
}

func TestInviteStaffCompensatesIdentityWhenWorkforceOnboardingFails(t *testing.T) {
	invitations := &identityInvitationsStub{created: identity.CreatedInvitation{
		User:   identity.User{ID: testUserID},
		Secret: identity.OneTimeSecret{ID: "b1000000-0000-4000-8000-000000000005"},
	}}
	lifecycle := completeWorkforceLifecycleStub()
	lifecycle.onboard = func(context.Context, workforce.OnboardMemberInput) (workforce.MemberMutationResult, error) {
		return workforce.MemberMutationResult{}, workforce.ErrConflict
	}
	service := newServiceForTest(t, invitations, &identityAccessStub{}, &permissionStub{}, lifecycle)

	_, err := service.InviteStaff(context.Background(), InviteStaffInput{
		ActorID: testActorID, Email: "engineer@example.com",
		Relationship: workforce.RelationshipContractor,
	})
	if !errors.Is(err, ErrConflict) || invitations.revokeCalls != 1 ||
		invitations.revoked.InvitationID != invitations.created.Secret.ID ||
		invitations.revoked.RevokedBy != testActorID {
		t.Fatalf("compensated InviteStaff() error/invitations = %v/%+v", err, invitations)
	}
}

func TestGrantApplicationAccessCompensatesAConcurrentWorkforceChange(t *testing.T) {
	access := &identityAccessStub{grantResult: identity.StaffApplicationAccessResult{
		Grant: identity.StaffApplicationAccessGrant{ID: testGrantID, Version: 1},
	}}
	lifecycle := completeWorkforceLifecycleStub()
	memberCalls := 0
	lifecycle.member = func(context.Context, workforce.MemberID) (workforce.Member, error) {
		memberCalls++
		if memberCalls == 1 {
			return memberForAccess(testMemberID, workforce.UserID(testUserID), workforce.MemberStatusActive, 2), nil
		}
		return memberForAccess(testMemberID, workforce.UserID(testUserID), workforce.MemberStatusSuspended, 3), nil
	}
	service := newServiceForTest(t, &identityInvitationsStub{}, access, &permissionStub{allowed: true}, lifecycle)

	_, err := service.GrantApplicationAccess(context.Background(), GrantApplicationAccessInput{
		ActorID: testActorID, MemberID: testMemberID,
		RoleKey: "ops.console.operator", PermissionKey: "ops.console.access",
	})
	if !errors.Is(err, ErrInactiveMember) || access.revokeCalls != 1 ||
		access.revoked.GrantID != testGrantID || access.revoked.ExpectedVersion != 1 {
		t.Fatalf("racing GrantApplicationAccess() error/access = %v/%+v", err, access)
	}
}

func TestSuspensionDeniesImmediatelyAndReportsRevocationConvergence(t *testing.T) {
	access := &identityAccessStub{revokeAllErr: identity.ErrStaffAccessUnavailable}
	lifecycle := completeWorkforceLifecycleStub()
	suspended := memberForAccess(testMemberID, workforce.UserID(testUserID), workforce.MemberStatusSuspended, 3)
	lifecycle.suspend = func(context.Context, workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error) {
		return workforce.MemberTransitionResult{Member: suspended, StaffAccessRevocationDue: true}, nil
	}
	service := newServiceForTest(t, &identityInvitationsStub{}, access, &permissionStub{allowed: true}, lifecycle)

	result, err := service.SuspendMember(context.Background(), ChangeMemberAuthorityInput{
		ActorID: testActorID, MemberID: testMemberID, ExpectedVersion: 2,
	})
	if !errors.Is(err, ErrConvergencePending) || result.Transition.Member.Status != workforce.MemberStatusSuspended {
		t.Fatalf("SuspendMember() result/error = %+v/%v", result, err)
	}

	lifecycle.current = func(_ context.Context, userID workforce.UserID) (workforce.Member, error) {
		if userID == workforce.UserID(testActorID) {
			return memberForAccess("b1000000-0000-4000-8000-000000000006", userID, workforce.MemberStatusActive, 2), nil
		}
		return suspended, nil
	}
	allowed, allowErr := service.AllowsApplicationAccess(context.Background(), testUserID, "ops.console.access")
	if allowErr != nil || allowed {
		t.Fatalf("access during convergence = %t/%v", allowed, allowErr)
	}
}

func newServiceForTest(
	t *testing.T,
	invitations IdentityInvitations,
	access IdentityApplicationAccess,
	permissions IdentityPermissionEvaluator,
	lifecycle WorkforceLifecycle,
) *Service {
	t.Helper()
	service, err := NewService(invitations, access, permissions, lifecycle)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func memberForAccess(id workforce.MemberID, userID workforce.UserID, status workforce.MemberStatus, version int64) workforce.Member {
	return workforce.Member{
		ID: id, UserID: userID, Relationship: workforce.RelationshipEmployee,
		Status: status, Version: version,
	}
}

type identityInvitationsStub struct {
	created     identity.CreatedInvitation
	issueErr    error
	issueCalls  int
	revoked     identity.RevokeInvitationInput
	revokeErr   error
	revokeCalls int
	accepted    identity.User
	acceptErr   error
}

func (stub *identityInvitationsStub) Issue(_ context.Context, _ identity.IssueInvitationInput) (identity.CreatedInvitation, error) {
	stub.issueCalls++
	return stub.created, stub.issueErr
}

func (stub *identityInvitationsStub) Accept(_ context.Context, _ identity.AcceptInvitationInput) (identity.User, error) {
	return stub.accepted, stub.acceptErr
}

func (stub *identityInvitationsStub) Revoke(_ context.Context, input identity.RevokeInvitationInput) error {
	stub.revokeCalls++
	stub.revoked = input
	return stub.revokeErr
}

type identityAccessStub struct {
	grantResult  identity.StaffApplicationAccessResult
	grantErr     error
	revoked      identity.RevokeStaffApplicationAccessInput
	revokeResult identity.StaffApplicationAccessResult
	revokeErr    error
	revokeCalls  int
	revokeAll    []identity.StaffApplicationAccessGrant
	revokeAllErr error
}

func (stub *identityAccessStub) Grant(context.Context, identity.GrantStaffApplicationAccessInput) (identity.StaffApplicationAccessResult, error) {
	return stub.grantResult, stub.grantErr
}

func (stub *identityAccessStub) Revoke(_ context.Context, input identity.RevokeStaffApplicationAccessInput) (identity.StaffApplicationAccessResult, error) {
	stub.revokeCalls++
	stub.revoked = input
	return stub.revokeResult, stub.revokeErr
}

func (stub *identityAccessStub) RevokeAll(context.Context, identity.RevokeAllStaffApplicationAccessInput) ([]identity.StaffApplicationAccessGrant, error) {
	return stub.revokeAll, stub.revokeAllErr
}

func (stub *identityAccessStub) List(context.Context, identity.ListStaffApplicationAccessInput) (identity.StaffApplicationAccessPage, error) {
	return identity.StaffApplicationAccessPage{}, nil
}

type permissionStub struct {
	allowed bool
	err     error
}

func (stub *permissionStub) HasPermission(context.Context, identity.UserID, string) (bool, error) {
	return stub.allowed, stub.err
}

type workforceLifecycleStub struct {
	onboard  func(context.Context, workforce.OnboardMemberInput) (workforce.MemberMutationResult, error)
	current  func(context.Context, workforce.UserID) (workforce.Member, error)
	member   func(context.Context, workforce.MemberID) (workforce.Member, error)
	list     func(context.Context, workforce.MemberFilters) (workforce.MemberPage, error)
	listArms func(context.Context, workforce.MemberID) ([]workforce.ArmMembership, error)
	assign   func(context.Context, workforce.AssignArmInput) (workforce.ArmMembershipMutationResult, error)
	endArm   func(context.Context, workforce.EndArmInput) (workforce.ArmMembershipMutationResult, error)
	activate func(context.Context, workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error)
	reactive func(context.Context, workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error)
	suspend  func(context.Context, workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error)
	offboard func(context.Context, workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error)
}

func completeWorkforceLifecycleStub() *workforceLifecycleStub {
	activeActor := memberForAccess(
		"b1000000-0000-4000-8000-000000000006",
		workforce.UserID(testActorID), workforce.MemberStatusActive, 2,
	)
	return &workforceLifecycleStub{
		onboard: func(_ context.Context, input workforce.OnboardMemberInput) (workforce.MemberMutationResult, error) {
			return workforce.MemberMutationResult{Member: memberForAccess(testMemberID, input.UserID, workforce.MemberStatusPending, 1)}, nil
		},
		current: func(context.Context, workforce.UserID) (workforce.Member, error) { return activeActor, nil },
		member: func(context.Context, workforce.MemberID) (workforce.Member, error) {
			return memberForAccess(testMemberID, workforce.UserID(testUserID), workforce.MemberStatusActive, 2), nil
		},
		list: func(context.Context, workforce.MemberFilters) (workforce.MemberPage, error) {
			return workforce.MemberPage{}, nil
		},
		listArms: func(context.Context, workforce.MemberID) ([]workforce.ArmMembership, error) {
			return []workforce.ArmMembership{}, nil
		},
		assign: func(context.Context, workforce.AssignArmInput) (workforce.ArmMembershipMutationResult, error) {
			return workforce.ArmMembershipMutationResult{}, nil
		},
		endArm: func(context.Context, workforce.EndArmInput) (workforce.ArmMembershipMutationResult, error) {
			return workforce.ArmMembershipMutationResult{}, nil
		},
		activate: func(context.Context, workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error) {
			return workforce.MemberTransitionResult{}, nil
		},
		reactive: func(context.Context, workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error) {
			return workforce.MemberTransitionResult{}, nil
		},
		suspend: func(context.Context, workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error) {
			return workforce.MemberTransitionResult{}, nil
		},
		offboard: func(context.Context, workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error) {
			return workforce.MemberTransitionResult{}, nil
		},
	}
}

func (stub *workforceLifecycleStub) Onboard(ctx context.Context, input workforce.OnboardMemberInput) (workforce.MemberMutationResult, error) {
	return stub.onboard(ctx, input)
}

func (stub *workforceLifecycleStub) CurrentMemberByUser(ctx context.Context, id workforce.UserID) (workforce.Member, error) {
	return stub.current(ctx, id)
}

func (stub *workforceLifecycleStub) Member(ctx context.Context, id workforce.MemberID) (workforce.Member, error) {
	return stub.member(ctx, id)
}

func (stub *workforceLifecycleStub) ListMembers(ctx context.Context, filters workforce.MemberFilters) (workforce.MemberPage, error) {
	return stub.list(ctx, filters)
}

func (stub *workforceLifecycleStub) ListArmMemberships(ctx context.Context, id workforce.MemberID) ([]workforce.ArmMembership, error) {
	return stub.listArms(ctx, id)
}

func (stub *workforceLifecycleStub) AssignArm(ctx context.Context, input workforce.AssignArmInput) (workforce.ArmMembershipMutationResult, error) {
	return stub.assign(ctx, input)
}

func (stub *workforceLifecycleStub) EndArm(ctx context.Context, input workforce.EndArmInput) (workforce.ArmMembershipMutationResult, error) {
	return stub.endArm(ctx, input)
}

func (stub *workforceLifecycleStub) Activate(ctx context.Context, input workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error) {
	return stub.activate(ctx, input)
}

func (stub *workforceLifecycleStub) Reactivate(ctx context.Context, input workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error) {
	return stub.reactive(ctx, input)
}

func (stub *workforceLifecycleStub) Suspend(ctx context.Context, input workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error) {
	return stub.suspend(ctx, input)
}

func (stub *workforceLifecycleStub) Offboard(ctx context.Context, input workforce.ChangeMemberStatusInput) (workforce.MemberTransitionResult, error) {
	return stub.offboard(ctx, input)
}
