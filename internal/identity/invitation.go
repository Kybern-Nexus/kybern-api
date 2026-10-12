package identity

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	PrivilegedRoleAdministrator   = "platform.admin"
	PrivilegedRoleInstructor      = "academy.instructor"
	PrivilegedRoleWorkforceMember = "workforce.member"

	PermissionInviteAdministrator   = "identity.admin.invite"
	PermissionInviteInstructor      = "academy.instructor.invite"
	PermissionInviteWorkforceMember = "workforce.member.invite"

	maximumInvitationTTL = 7 * 24 * time.Hour
)

var (
	ErrInvitationUnavailable = errors.New("identity invitation service is unavailable")
	ErrInvitationForbidden   = errors.New("identity invitation is not permitted")
	ErrInvitationConflict    = errors.New("identity invitation conflicts with existing state")
	ErrInvalidInvitation     = errors.New("identity invitation is invalid or expired")
)

type InvitationTarget string

const (
	InvitationTargetAdministrator   InvitationTarget = "administrator"
	InvitationTargetInstructor      InvitationTarget = "instructor"
	InvitationTargetWorkforceMember InvitationTarget = "workforce_member"
)

func (target InvitationTarget) roleAndPermission() (string, string, error) {
	switch target {
	case InvitationTargetAdministrator:
		return PrivilegedRoleAdministrator, PermissionInviteAdministrator, nil
	case InvitationTargetInstructor:
		return PrivilegedRoleInstructor, PermissionInviteInstructor, nil
	case InvitationTargetWorkforceMember:
		return PrivilegedRoleWorkforceMember, PermissionInviteWorkforceMember, nil
	default:
		return "", "", invalidField("invitation_target", "is unsupported")
	}
}

func invitationPermissionForRole(roleKey string) (string, error) {
	switch roleKey {
	case PrivilegedRoleAdministrator:
		return PermissionInviteAdministrator, nil
	case PrivilegedRoleInstructor:
		return PermissionInviteInstructor, nil
	case PrivilegedRoleWorkforceMember:
		return PermissionInviteWorkforceMember, nil
	default:
		return "", invalidField("invitation_role", "is not invitable")
	}
}

type InvitationConfig struct {
	TTL                             time.Duration
	MaxConcurrentPasswordOperations int
}

func DefaultInvitationConfig() InvitationConfig {
	return InvitationConfig{
		TTL:                             48 * time.Hour,
		MaxConcurrentPasswordOperations: 4,
	}
}

func (config InvitationConfig) Validate() error {
	switch {
	case config.TTL <= 0:
		return invalidField("invitation_ttl", "must be greater than zero")
	case config.TTL > maximumInvitationTTL:
		return invalidField("invitation_ttl", "exceeds the seven-day maximum")
	case config.MaxConcurrentPasswordOperations < 1:
		return invalidField(
			"max_concurrent_password_operations",
			"must be greater than zero",
		)
	case config.MaxConcurrentPasswordOperations > maximumConcurrentPasswordVerifications:
		return invalidField(
			"max_concurrent_password_operations",
			"exceeds the process-safety maximum",
		)
	default:
		return nil
	}
}

type InvitationAuthorizer interface {
	HasPermission(
		ctx context.Context,
		userID UserID,
		permissionKey string,
	) (bool, error)
}

type InvitationTokenGenerator interface {
	Generate() (OneTimeSecretToken, error)
}

type PendingInvitation struct {
	ExistingCredential *Credential
	Secret             OneTimeSecret
	Role               Role
	InvitedBy          UserID
}

type CreatedInvitation struct {
	User       User
	Role       Role
	Invitation Invitation
	Secret     OneTimeSecret
	Token      OneTimeSecretToken
}

type InvitationStore interface {
	FindInvitableRole(ctx context.Context, key string) (Role, error)
	CreateInvitation(
		ctx context.Context,
		user User,
		secret OneTimeSecret,
		invitation Invitation,
	) (CreatedInvitation, error)
	FindPendingInvitation(
		ctx context.Context,
		digest SecretDigest,
		at time.Time,
	) (PendingInvitation, error)
	AcceptInvitation(
		ctx context.Context,
		pending PendingInvitation,
		credential Credential,
		assignment RoleAssignment,
		acceptedAt time.Time,
	) (User, error)
	FindInvitationRole(
		ctx context.Context,
		invitationID OneTimeSecretID,
	) (Role, error)
	RevokeInvitation(
		ctx context.Context,
		invitationID OneTimeSecretID,
		revokedBy UserID,
		revokedAt time.Time,
		reason string,
	) (OneTimeSecret, error)
}

// StaffInvitationStore adds retry-safe behavior only for the non-privileged
// Workforce invitation target. Existing administrator and instructor
// invitations share identities but reject duplicate outstanding role invites.
type StaffInvitationStore interface {
	CreateOrReplaceStaffInvitation(
		ctx context.Context,
		user User,
		secret OneTimeSecret,
		invitation Invitation,
	) (CreatedInvitation, error)
	FindAcceptedStaffInvitation(
		ctx context.Context,
		digest SecretDigest,
	) (User, error)
}

type IssueInvitationInput struct {
	InvitedBy UserID
	Email     string
	Target    InvitationTarget
}

type AcceptInvitationInput struct {
	CurrentPassword []byte
	Token           string
	Password        []byte
	// Target optionally constrains which invitation class may be consumed.
	// Public generic acceptance leaves it empty; Workforce orchestration sets
	// InvitationTargetWorkforceMember to prevent cross-flow token confusion.
	Target InvitationTarget
	// ExcludedTarget prevents a generic transport from consuming invitations
	// owned by a more specific cross-module workflow.
	ExcludedTarget InvitationTarget
}

type RevokeInvitationInput struct {
	RevokedBy    UserID
	InvitationID OneTimeSecretID
	Reason       string
}

type InvitationService struct {
	store          InvitationStore
	authorizer     InvitationAuthorizer
	passwords      PasswordEngine
	passwordPolicy PasswordPolicy
	ids            IdentityIDGenerator
	tokens         InvitationTokenGenerator
	clock          AuthenticationClock
	config         InvitationConfig
	passwordSlots  chan struct{}
}

func NewInvitationService(
	store InvitationStore,
	authorizer InvitationAuthorizer,
	passwords PasswordEngine,
	ids IdentityIDGenerator,
	tokens InvitationTokenGenerator,
	clock AuthenticationClock,
	config InvitationConfig,
) (*InvitationService, error) {
	if store == nil || authorizer == nil || passwords == nil || ids == nil ||
		tokens == nil || clock == nil {
		return nil, ErrInvitationUnavailable
	}
	if err := config.Validate(); err != nil {
		return nil, err
	}
	return &InvitationService{
		store:          store,
		authorizer:     authorizer,
		passwords:      passwords,
		passwordPolicy: NewPasswordPolicy(),
		ids:            ids,
		tokens:         tokens,
		clock:          clock,
		config:         config,
		passwordSlots:  make(chan struct{}, config.MaxConcurrentPasswordOperations),
	}, nil
}

func NewPostgreSQLInvitationService(
	db SessionDatabase,
	config InvitationConfig,
	stores ...InvitationStore,
) (*InvitationService, error) {
	if db == nil {
		return nil, ErrInvitationUnavailable
	}
	authorizer, err := NewPostgreSQLAuthorizationService(db)
	if err != nil {
		return nil, err
	}
	var store InvitationStore = NewPostgreSQLInvitationStore(db)
	if len(stores) > 0 {
		store = stores[0]
	}
	return NewInvitationService(
		store,
		authorizer,
		NewPasswordHasher(),
		randomIdentityIDGenerator{},
		NewOneTimeSecretGenerator(),
		utcAuthenticationClock{},
		config,
	)
}

func (service *InvitationService) Issue(
	ctx context.Context,
	input IssueInvitationInput,
) (CreatedInvitation, error) {
	if err := service.available(); err != nil {
		return CreatedInvitation{}, err
	}
	if err := validateUserID(input.InvitedBy); err != nil {
		return CreatedInvitation{}, err
	}
	roleKey, permissionKey, err := input.Target.roleAndPermission()
	if err != nil {
		return CreatedInvitation{}, err
	}
	allowed, err := service.authorizer.HasPermission(
		ctx, input.InvitedBy, permissionKey,
	)
	if err != nil {
		return CreatedInvitation{}, fmt.Errorf(
			"%w: authorize invitation: %w",
			ErrInvitationUnavailable,
			err,
		)
	}
	if !allowed {
		return CreatedInvitation{}, ErrInvitationForbidden
	}
	role, err := service.store.FindInvitableRole(ctx, roleKey)
	if err != nil {
		return CreatedInvitation{}, fmt.Errorf(
			"%w: find invitation role: %w",
			ErrInvitationUnavailable,
			err,
		)
	}
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return CreatedInvitation{}, ErrInvitationUnavailable
	}
	userID, err := service.newID("invited user")
	if err != nil {
		return CreatedInvitation{}, err
	}
	secretID, err := service.newID("invitation secret")
	if err != nil {
		return CreatedInvitation{}, err
	}
	user, err := NewUser(UserID(userID), input.Email, now)
	if err != nil {
		return CreatedInvitation{}, err
	}
	token, err := service.tokens.Generate()
	if err != nil {
		return CreatedInvitation{}, fmt.Errorf(
			"%w: generate invitation secret: %w",
			ErrInvitationUnavailable,
			err,
		)
	}
	digest, err := token.Digest()
	if err != nil {
		return CreatedInvitation{}, err
	}
	secret := OneTimeSecret{
		ID: OneTimeSecretID(secretID), UserID: user.ID,
		Purpose: OneTimeSecretPurposeInvitation, Digest: digest,
		Status:    OneTimeSecretStatusActive,
		ExpiresAt: now.Add(service.config.TTL), CreatedAt: now, UpdatedAt: now,
	}
	invitation := Invitation{
		OneTimeSecretID: secret.ID, RoleID: role.ID,
		InvitedBy: input.InvitedBy, CreatedAt: now,
	}
	if err := secret.Validate(); err != nil {
		return CreatedInvitation{}, err
	}
	if err := invitation.Validate(); err != nil {
		return CreatedInvitation{}, err
	}
	var created CreatedInvitation
	if input.Target == InvitationTargetWorkforceMember {
		staffStore, ok := service.store.(StaffInvitationStore)
		if !ok {
			return CreatedInvitation{}, ErrInvitationUnavailable
		}
		created, err = staffStore.CreateOrReplaceStaffInvitation(ctx, user, secret, invitation)
	} else {
		created, err = service.store.CreateInvitation(ctx, user, secret, invitation)
	}
	if err != nil {
		if errors.Is(err, ErrInvitationConflict) || errors.Is(err, ErrEmailAlreadyExists) ||
			errors.Is(err, ErrOneTimeSecretAlreadyExists) ||
			errors.Is(err, ErrOneTimeSecretDigestAlreadyExists) {
			return CreatedInvitation{}, ErrInvitationConflict
		}
		return CreatedInvitation{}, fmt.Errorf(
			"%w: persist invitation: %w",
			ErrInvitationUnavailable,
			err,
		)
	}
	created.Token = token
	return created, nil
}

func (service *InvitationService) Accept(
	ctx context.Context,
	input AcceptInvitationInput,
) (User, error) {
	if err := service.available(); err != nil {
		return User{}, err
	}
	token, err := NewOneTimeSecretToken(input.Token)
	if err != nil {
		return User{}, ErrInvalidInvitation
	}
	digest, err := token.Digest()
	if err != nil {
		return User{}, ErrInvalidInvitation
	}
	now := service.clock.Now().UTC()
	expectedRole, excludedRole := "", ""
	if input.Target != "" && input.ExcludedTarget != "" {
		return User{}, ErrInvalidInvitation
	}
	if input.Target != "" {
		expectedRole, _, err = input.Target.roleAndPermission()
		if err != nil {
			return User{}, ErrInvalidInvitation
		}
	}
	if input.ExcludedTarget != "" {
		excludedRole, _, err = input.ExcludedTarget.roleAndPermission()
		if err != nil {
			return User{}, ErrInvalidInvitation
		}
	}
	pending, err := service.store.FindPendingInvitation(ctx, digest, now)
	if err != nil {
		if errors.Is(err, ErrOneTimeSecretNotFound) ||
			errors.Is(err, ErrOneTimeSecretNotUsable) ||
			errors.Is(err, ErrUserNotFound) {
			if excludedRole != PrivilegedRoleWorkforceMember &&
				(expectedRole == "" || expectedRole == PrivilegedRoleWorkforceMember) {
				staffStore, ok := service.store.(StaffInvitationStore)
				if !ok {
					return User{}, ErrInvalidInvitation
				}
				accepted, acceptedErr := staffStore.FindAcceptedStaffInvitation(ctx, digest)
				if acceptedErr == nil {
					return accepted, nil
				}
				if !errors.Is(acceptedErr, ErrOneTimeSecretNotUsable) &&
					!errors.Is(acceptedErr, ErrUserNotFound) {
					return User{}, fmt.Errorf(
						"%w: resolve accepted staff invitation: %w",
						ErrInvitationUnavailable,
						acceptedErr,
					)
				}
			}
			return User{}, ErrInvalidInvitation
		}
		return User{}, fmt.Errorf(
			"%w: find invitation: %w",
			ErrInvitationUnavailable,
			err,
		)
	}
	if expectedRole != "" && pending.Role.Key != expectedRole {
		return User{}, ErrInvalidInvitation
	}
	if excludedRole != "" && pending.Role.Key == excludedRole {
		return User{}, ErrInvalidInvitation
	}
	var credential Credential
	if pending.ExistingCredential != nil {
		if len(input.Password) != 0 || len(input.CurrentPassword) == 0 || len(input.CurrentPassword) > 4096 || pending.ExistingCredential.MustChangeAtNextLogin {
			return User{}, ErrInvalidInvitation
		}
		if err := service.acquirePasswordSlot(ctx); err != nil {
			return User{}, err
		}
		verification, verifyErr := service.passwords.Verify(input.CurrentPassword, pending.ExistingCredential.PasswordAlgorithm, pending.ExistingCredential.PasswordHash)
		service.releasePasswordSlot()
		if verifyErr != nil {
			return User{}, fmt.Errorf("%w: verify invitation account: %w", ErrInvitationUnavailable, verifyErr)
		}
		if !verification.Verified {
			return User{}, ErrInvalidInvitation
		}
		credential = *pending.ExistingCredential
	} else {
		if len(input.CurrentPassword) != 0 {
			return User{}, ErrInvalidInvitation
		}
		if err := service.passwordPolicy.Validate(input.Password); err != nil {
			return User{}, err
		}
		if err := service.acquirePasswordSlot(ctx); err != nil {
			return User{}, err
		}
		hash, hashErr := service.passwords.Hash(input.Password)
		service.releasePasswordSlot()
		if hashErr != nil {
			return User{}, fmt.Errorf("%w: hash invitation password: %w", ErrInvitationUnavailable, hashErr)
		}
		credentialID, idErr := service.newID("invited credential")
		if idErr != nil {
			return User{}, idErr
		}
		credential, err = NewPasswordCredential(NewPasswordCredentialParams{
			ID: CredentialID(credentialID), UserID: pending.Secret.UserID,
			Algorithm: PasswordAlgorithmArgon2id, EncodedHash: hash.Encoded(),
			MustChangeAtNextLogin: true, CreatedAt: now,
		})
		if err != nil {
			return User{}, err
		}
	}
	assignmentID, err := service.newID("invited role assignment")
	if err != nil {
		return User{}, err
	}
	assignment := RoleAssignment{
		ID: RoleAssignmentID(assignmentID), UserID: pending.Secret.UserID,
		RoleID: pending.Role.ID, GrantedBy: &pending.InvitedBy, GrantedAt: now,
	}
	user, err := service.store.AcceptInvitation(
		ctx, pending, credential, assignment, now,
	)
	if err != nil {
		if errors.Is(err, ErrOneTimeSecretNotUsable) ||
			errors.Is(err, ErrConcurrentRepositoryUpdate) {
			return User{}, ErrInvalidInvitation
		}
		return User{}, fmt.Errorf(
			"%w: accept invitation: %w",
			ErrInvitationUnavailable,
			err,
		)
	}
	return user, nil
}

func (service *InvitationService) Revoke(
	ctx context.Context,
	input RevokeInvitationInput,
) error {
	if err := service.available(); err != nil {
		return err
	}
	if err := validateUserID(input.RevokedBy); err != nil {
		return err
	}
	if err := validateOneTimeSecretID(input.InvitationID); err != nil {
		return err
	}
	if err := validateReason("revocation_reason", input.Reason); err != nil {
		return err
	}
	role, err := service.store.FindInvitationRole(ctx, input.InvitationID)
	if err != nil {
		return fmt.Errorf("%w: find invitation role: %w", ErrInvitationUnavailable, err)
	}
	permission, err := invitationPermissionForRole(role.Key)
	if err != nil {
		return err
	}
	allowed, err := service.authorizer.HasPermission(
		ctx, input.RevokedBy, permission,
	)
	if err != nil {
		return fmt.Errorf("%w: authorize invitation revocation: %w", ErrInvitationUnavailable, err)
	}
	if !allowed {
		return ErrInvitationForbidden
	}
	_, err = service.store.RevokeInvitation(
		ctx, input.InvitationID, input.RevokedBy,
		service.clock.Now().UTC(), input.Reason,
	)
	if errors.Is(err, ErrOneTimeSecretNotUsable) {
		return ErrInvalidInvitation
	}
	if err != nil {
		return fmt.Errorf("%w: revoke invitation: %w", ErrInvitationUnavailable, err)
	}
	return nil
}

func (service *InvitationService) available() error {
	if service == nil || service.store == nil || service.authorizer == nil ||
		service.passwords == nil || service.ids == nil || service.tokens == nil ||
		service.clock == nil || service.passwordSlots == nil {
		return ErrInvitationUnavailable
	}
	return nil
}

func (service *InvitationService) newID(label string) (string, error) {
	id, err := service.ids.NewID()
	if err != nil {
		return "", fmt.Errorf(
			"%w: generate %s ID: %w",
			ErrInvitationUnavailable,
			label,
			err,
		)
	}
	if !isCanonicalUUID(id) {
		return "", fmt.Errorf(
			"%w: generate %s ID: non-canonical UUID",
			ErrInvitationUnavailable,
			label,
		)
	}
	return id, nil
}

func (service *InvitationService) acquirePasswordSlot(ctx context.Context) error {
	select {
	case service.passwordSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", ErrAuthenticationBusy, ctx.Err())
	}
}

func (service *InvitationService) releasePasswordSlot() {
	<-service.passwordSlots
}
