package identity

import (
	"context"
	"errors"
	"testing"
	"time"
)

const (
	invitationTestUserID       = "71111111-1111-4111-8111-111111111111"
	invitationTestSecretID     = "72222222-2222-4222-8222-222222222222"
	invitationTestCredentialID = "73333333-3333-4333-8333-333333333333"
	invitationTestAssignmentID = "74444444-4444-4444-8444-444444444444"
)

func TestInvitationIssueUsesTargetPermissionAndStoresOnlyDigest(t *testing.T) {
	now := testTime()
	role := testRole(now)
	role.Key = PrivilegedRoleInstructor
	store := &invitationStoreStub{role: role}
	authorizer := &invitationAuthorizerStub{allowed: true}
	token := invitationTestToken()
	service := newInvitationServiceForTest(
		t,
		store,
		authorizer,
		&passwordEngineStub{},
		&sequenceIDGenerator{ids: []string{invitationTestUserID, invitationTestSecretID}},
		&invitationTokenGeneratorStub{token: token},
		&fixedAuthenticationClock{now: now},
	)
	created, err := service.Issue(context.Background(), IssueInvitationInput{
		InvitedBy: testUserID,
		Email:     " Instructor@Example.com ",
		Target:    InvitationTargetInstructor,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	if authorizer.permission != PermissionInviteInstructor ||
		authorizer.userID != testUserID || store.roleKey != PrivilegedRoleInstructor {
		t.Errorf("authorization/role inputs = %+v / %q", authorizer, store.roleKey)
	}
	if created.User.Status != UserStatusPending ||
		created.User.NormalizedEmail != "instructor@example.com" ||
		created.Token.Encoded() != token.Encoded() {
		t.Errorf("created invitation = %+v", created)
	}
	if store.secret.Digest.empty() || store.secret.Purpose != OneTimeSecretPurposeInvitation ||
		store.secret.ExpiresAt != now.Add(48*time.Hour) {
		t.Errorf("stored secret = %+v", store.secret)
	}
	if store.invitation.RoleID != role.ID || store.invitation.InvitedBy != testUserID {
		t.Errorf("stored invitation binding = %+v", store.invitation)
	}
}

func TestInvitationIssueRejectsUnauthorizedAndDuplicateAccounts(t *testing.T) {
	now := testTime()
	store := &invitationStoreStub{role: testRole(now)}
	authorizer := &invitationAuthorizerStub{}
	service := newInvitationServiceForTest(
		t, store, authorizer, &passwordEngineStub{},
		&sequenceIDGenerator{ids: []string{invitationTestUserID, invitationTestSecretID}},
		&invitationTokenGeneratorStub{token: invitationTestToken()},
		&fixedAuthenticationClock{now: now},
	)
	_, err := service.Issue(context.Background(), IssueInvitationInput{
		InvitedBy: testUserID, Email: "admin@example.com",
		Target: InvitationTargetAdministrator,
	})
	if !errors.Is(err, ErrInvitationForbidden) || store.createCalls != 0 {
		t.Errorf("unauthorized Issue() error/calls = %v/%d", err, store.createCalls)
	}

	authorizer.allowed = true
	store.createErr = ErrEmailAlreadyExists
	_, err = service.Issue(context.Background(), IssueInvitationInput{
		InvitedBy: testUserID, Email: "admin@example.com",
		Target: InvitationTargetAdministrator,
	})
	if !errors.Is(err, ErrInvitationConflict) {
		t.Errorf("duplicate Issue() error = %v", err)
	}
}

func TestStaffInvitationUsesRetrySafeStoreAndNamespacedPermission(t *testing.T) {
	now := testTime()
	role := testRole(now)
	role.Key = PrivilegedRoleWorkforceMember
	base := &invitationStoreStub{role: role}
	store := &staffInvitationStoreStub{invitationStoreStub: base}
	authorizer := &invitationAuthorizerStub{allowed: true}
	service := newInvitationServiceForTest(
		t, store, authorizer, &passwordEngineStub{},
		&sequenceIDGenerator{ids: []string{invitationTestUserID, invitationTestSecretID}},
		&invitationTokenGeneratorStub{token: invitationTestToken()},
		&fixedAuthenticationClock{now: now},
	)
	created, err := service.Issue(context.Background(), IssueInvitationInput{
		InvitedBy: testUserID, Email: "engineer@example.com",
		Target: InvitationTargetWorkforceMember,
	})
	if err != nil {
		t.Fatalf("Issue() staff error = %v", err)
	}
	if authorizer.permission != PermissionInviteWorkforceMember ||
		base.roleKey != PrivilegedRoleWorkforceMember || store.staffCreateCalls != 1 ||
		base.createCalls != 0 || created.Role.Key != PrivilegedRoleWorkforceMember {
		t.Fatalf("staff issue routing = permission %q role %q calls %d/%d result %+v",
			authorizer.permission, base.roleKey, store.staffCreateCalls, base.createCalls, created)
	}
}

func TestInvitationAcceptCreatesForcedChangeCredentialAndRole(t *testing.T) {
	now := testTime().Add(time.Hour)
	token := invitationTestToken()
	digest, err := token.Digest()
	if err != nil {
		t.Fatalf("Digest() error = %v", err)
	}
	role := testRole(now.Add(-time.Hour))
	role.Key = PrivilegedRoleAdministrator
	secret := OneTimeSecret{
		ID: invitationTestSecretID, UserID: invitationTestUserID,
		Purpose: OneTimeSecretPurposeInvitation, Digest: digest,
		Status: OneTimeSecretStatusActive, ExpiresAt: now.Add(time.Hour),
		CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour),
	}
	activeUser, err := NewUser(invitationTestUserID, "admin@example.com", now.Add(-time.Hour))
	if err != nil {
		t.Fatalf("NewUser() error = %v", err)
	}
	activeUser.Status = UserStatusActive
	activeUser.StatusChangedAt = now
	activeUser.EmailVerifiedAt = &now
	activeUser.UpdatedAt = now
	store := &invitationStoreStub{
		role: role,
		pending: PendingInvitation{
			Secret: secret, Role: role, InvitedBy: testUserID,
		},
		acceptedUser: activeUser,
	}
	passwords := &passwordEngineStub{}
	service := newInvitationServiceForTest(
		t, store, &invitationAuthorizerStub{allowed: true}, passwords,
		&sequenceIDGenerator{ids: []string{
			invitationTestCredentialID, invitationTestAssignmentID,
		}},
		&invitationTokenGeneratorStub{token: token},
		&fixedAuthenticationClock{now: now},
	)
	accepted, err := service.Accept(context.Background(), AcceptInvitationInput{
		Token: token.Encoded(), Password: []byte("violet-harbor-planet-92"),
	})
	if err != nil {
		t.Fatalf("Accept() error = %v", err)
	}
	if accepted.ID != invitationTestUserID || store.credential.UserID != accepted.ID ||
		!store.credential.MustChangeAtNextLogin ||
		store.credential.PasswordAlgorithm != PasswordAlgorithmArgon2id {
		t.Errorf("accepted credential/user = %+v / %+v", store.credential, accepted)
	}
	if store.assignment.RoleID != role.ID || store.assignment.GrantedBy == nil ||
		*store.assignment.GrantedBy != testUserID {
		t.Errorf("accepted assignment = %+v", store.assignment)
	}
	if passwords.hashCalls != 1 {
		t.Errorf("Hash() calls = %d, want 1", passwords.hashCalls)
	}
}

func TestInvitationAcceptUsesGenericTokenRejection(t *testing.T) {
	service := newInvitationServiceForTest(
		t,
		&invitationStoreStub{findErr: ErrOneTimeSecretNotUsable},
		&invitationAuthorizerStub{allowed: true},
		&passwordEngineStub{},
		&sequenceIDGenerator{},
		&invitationTokenGeneratorStub{token: invitationTestToken()},
		&fixedAuthenticationClock{now: testTime()},
	)
	for _, token := range []string{"malformed", invitationTestToken().Encoded()} {
		_, err := service.Accept(context.Background(), AcceptInvitationInput{
			Token: token, Password: []byte("violet-harbor-planet-92"),
		})
		if !errors.Is(err, ErrInvalidInvitation) {
			t.Errorf("Accept(%q) error = %v", token, err)
		}
	}
}

func TestStaffInvitationAcceptanceConstrainsTargetAndReplaysConsumedToken(t *testing.T) {
	now := testTime().Add(time.Hour)
	token := invitationTestToken()
	digest, err := token.Digest()
	if err != nil {
		t.Fatal(err)
	}
	active, err := NewUser(invitationTestUserID, "engineer@example.com", now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	active.Status = UserStatusActive
	active.StatusChangedAt = now
	active.UpdatedAt = now
	store := &staffInvitationStoreStub{
		invitationStoreStub: &invitationStoreStub{findErr: ErrOneTimeSecretNotUsable},
		acceptedStaff:       active,
	}
	service := newInvitationServiceForTest(
		t, store, &invitationAuthorizerStub{allowed: true}, &passwordEngineStub{},
		&sequenceIDGenerator{}, &invitationTokenGeneratorStub{token: token},
		&fixedAuthenticationClock{now: now},
	)
	replayed, err := service.Accept(context.Background(), AcceptInvitationInput{
		Token: token.Encoded(), Password: []byte("violet-harbor-planet-92"),
		Target: InvitationTargetWorkforceMember,
	})
	if err != nil || replayed.ID != active.ID || store.acceptedDigest != digest {
		t.Fatalf("consumed staff replay/error/digest = %+v/%v/%v", replayed, err, store.acceptedDigest)
	}

	role := testRole(now.Add(-time.Hour))
	role.Key = PrivilegedRoleInstructor
	store.findErr = nil
	store.pending = PendingInvitation{Role: role}
	_, err = service.Accept(context.Background(), AcceptInvitationInput{
		Token: token.Encoded(), Password: []byte("violet-harbor-planet-92"),
		Target: InvitationTargetWorkforceMember,
	})
	if !errors.Is(err, ErrInvalidInvitation) {
		t.Fatalf("cross-flow invitation error = %v", err)
	}

	role.Key = PrivilegedRoleWorkforceMember
	store.pending = PendingInvitation{Role: role}
	_, err = service.Accept(context.Background(), AcceptInvitationInput{
		Token: token.Encoded(), Password: []byte("violet-harbor-planet-92"),
		ExcludedTarget: InvitationTargetWorkforceMember,
	})
	if !errors.Is(err, ErrInvalidInvitation) {
		t.Fatalf("excluded Workforce invitation error = %v", err)
	}
}

func TestInvitationRevocationRequiresTargetPermission(t *testing.T) {
	now := testTime()
	role := testRole(now)
	role.Key = PrivilegedRoleAdministrator
	store := &invitationStoreStub{role: role}
	authorizer := &invitationAuthorizerStub{allowed: true}
	service := newInvitationServiceForTest(
		t, store, authorizer, &passwordEngineStub{},
		&sequenceIDGenerator{},
		&invitationTokenGeneratorStub{token: invitationTestToken()},
		&fixedAuthenticationClock{now: now},
	)
	err := service.Revoke(context.Background(), RevokeInvitationInput{
		RevokedBy: testUserID, InvitationID: invitationTestSecretID,
		Reason: "invitation_cancelled",
	})
	if err != nil {
		t.Fatalf("Revoke() error = %v", err)
	}
	if authorizer.permission != PermissionInviteAdministrator ||
		store.revokedID != invitationTestSecretID {
		t.Errorf("revoke permission/ID = %q/%q", authorizer.permission, store.revokedID)
	}

	authorizer.allowed = false
	store.revokedID = ""
	err = service.Revoke(context.Background(), RevokeInvitationInput{
		RevokedBy: testUserID, InvitationID: invitationTestSecretID,
		Reason: "invitation_cancelled",
	})
	if !errors.Is(err, ErrInvitationForbidden) || store.revokedID != "" {
		t.Errorf("unauthorized Revoke() error/ID = %v/%q", err, store.revokedID)
	}
}

func newInvitationServiceForTest(
	t *testing.T,
	store InvitationStore,
	authorizer InvitationAuthorizer,
	passwords PasswordEngine,
	ids IdentityIDGenerator,
	tokens InvitationTokenGenerator,
	clock AuthenticationClock,
) *InvitationService {
	t.Helper()
	service, err := NewInvitationService(
		store, authorizer, passwords, ids, tokens, clock, DefaultInvitationConfig(),
	)
	if err != nil {
		t.Fatalf("NewInvitationService() error = %v", err)
	}
	return service
}

func invitationTestToken() OneTimeSecretToken {
	var value [oneTimeSecretTokenSize]byte
	for index := range value {
		value[index] = byte(index + 1)
	}
	return OneTimeSecretToken{value: value}
}

type invitationAuthorizerStub struct {
	allowed    bool
	err        error
	userID     UserID
	permission string
}

func (authorizer *invitationAuthorizerStub) HasPermission(
	_ context.Context,
	userID UserID,
	permission string,
) (bool, error) {
	authorizer.userID = userID
	authorizer.permission = permission
	return authorizer.allowed, authorizer.err
}

type invitationTokenGeneratorStub struct {
	token OneTimeSecretToken
	err   error
}

func (generator *invitationTokenGeneratorStub) Generate() (OneTimeSecretToken, error) {
	return generator.token, generator.err
}

type invitationStoreStub struct {
	role         Role
	roleKey      string
	findRoleErr  error
	secret       OneTimeSecret
	invitation   Invitation
	createdUser  User
	createErr    error
	createCalls  int
	pending      PendingInvitation
	findErr      error
	credential   Credential
	assignment   RoleAssignment
	acceptedUser User
	acceptErr    error
	revokeErr    error
	revokedID    OneTimeSecretID
}

type staffInvitationStoreStub struct {
	*invitationStoreStub
	staffCreateCalls int
	acceptedStaff    User
	acceptedStaffErr error
	acceptedDigest   SecretDigest
}

func (store *staffInvitationStoreStub) CreateOrReplaceStaffInvitation(
	_ context.Context,
	user User,
	secret OneTimeSecret,
	invitation Invitation,
) (CreatedInvitation, error) {
	store.staffCreateCalls++
	store.createdUser = user
	store.secret = secret
	store.invitation = invitation
	if store.createErr != nil {
		return CreatedInvitation{}, store.createErr
	}
	return CreatedInvitation{
		User: user, Role: store.role, Secret: secret, Invitation: invitation,
	}, nil
}

func (store *staffInvitationStoreStub) FindAcceptedStaffInvitation(
	_ context.Context,
	digest SecretDigest,
) (User, error) {
	store.acceptedDigest = digest
	return store.acceptedStaff, store.acceptedStaffErr
}

func (store *invitationStoreStub) FindInvitableRole(
	_ context.Context,
	key string,
) (Role, error) {
	store.roleKey = key
	return store.role, store.findRoleErr
}

func (store *invitationStoreStub) CreateInvitation(
	_ context.Context,
	user User,
	secret OneTimeSecret,
	invitation Invitation,
) (CreatedInvitation, error) {
	store.createCalls++
	store.createdUser = user
	store.secret = secret
	store.invitation = invitation
	if store.createErr != nil {
		return CreatedInvitation{}, store.createErr
	}
	return CreatedInvitation{
		User: user, Role: store.role, Secret: secret, Invitation: invitation,
	}, nil
}

func (store *invitationStoreStub) FindPendingInvitation(
	context.Context,
	SecretDigest,
	time.Time,
) (PendingInvitation, error) {
	return store.pending, store.findErr
}

func (store *invitationStoreStub) AcceptInvitation(
	_ context.Context,
	pending PendingInvitation,
	credential Credential,
	assignment RoleAssignment,
	_ time.Time,
) (User, error) {
	store.pending = pending
	store.credential = credential
	store.assignment = assignment
	return store.acceptedUser, store.acceptErr
}

func (store *invitationStoreStub) FindInvitationRole(
	context.Context,
	OneTimeSecretID,
) (Role, error) {
	return store.role, store.findRoleErr
}

func (store *invitationStoreStub) RevokeInvitation(
	_ context.Context,
	id OneTimeSecretID,
	_ UserID,
	_ time.Time,
	_ string,
) (OneTimeSecret, error) {
	store.revokedID = id
	return OneTimeSecret{}, store.revokeErr
}
