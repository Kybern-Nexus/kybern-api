package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	identityE2EOrigin     = "http://localhost:3000"
	identityE2ECookieName = "kybern_identity_e2e_session"

	identityE2EOwnerID        identity.UserID       = "f1111111-1111-4111-8111-111111111111"
	identityE2EStudentID      identity.UserID       = "f2111111-1111-4211-8211-111111111111"
	identityE2ERecoveryID     identity.UserID       = "f3111111-1111-4311-8311-111111111111"
	identityE2EOwnerCredID    identity.CredentialID = "f1211111-1111-4121-8121-111111111111"
	identityE2EStudentCredID  identity.CredentialID = "f2211111-1111-4221-8221-111111111111"
	identityE2ERecoveryCredID identity.CredentialID = "f3211111-1111-4321-8321-111111111111"

	identityE2EOwnerRoleID      identity.RoleID = "f4111111-1111-4411-8411-111111111111"
	identityE2EAdminRoleID      identity.RoleID = "36000000-0000-4000-8000-000000000006"
	identityE2EInstructorRoleID identity.RoleID = "37000000-0000-4000-8000-000000000007"
	identityE2EStudentRoleID    identity.RoleID = "00000000-0000-4000-8000-000000000011"

	identityE2EInviteAdminPermissionID      identity.PermissionID     = "3b600000-0000-4000-8000-00000000000b"
	identityE2EInviteInstructorPermissionID identity.PermissionID     = "3b700000-0000-4000-8000-00000000000b"
	identityE2EOwnerAssignmentID            identity.RoleAssignmentID = "f6111111-1111-4611-8611-111111111111"
	identityE2EStudentAssignmentID          identity.RoleAssignmentID = "f6121111-1111-4612-8612-111111111111"

	identityE2EOwnerEmail            = "owner-e2e@example.com"
	identityE2EStudentEmail          = "student-e2e@example.com"
	identityE2ERecoveryEmail         = "recovery-e2e@example.com"
	identityE2EOwnerPassword         = "owner-copper-harbor-91"
	identityE2EStudentPassword       = "student-orchid-summit-57"
	identityE2ERecoveryPassword      = "recovery-cedar-compass-73"
	identityE2ERecoveryNewPassword   = "recovery-silver-meadow-84"
	identityE2EInstructorPassword    = "instructor-temporary-river-26"
	identityE2EInstructorNewPassword = "instructor-permanent-forest-68"
)

type identityE2EDelivery struct {
	mu            sync.Mutex
	invitations   map[string]identity.CreatedInvitation
	passwordReset map[string]identity.PasswordResetDelivery
	verification  map[string]identity.EmailVerificationDelivery
}

func newIdentityE2EDelivery() *identityE2EDelivery {
	return &identityE2EDelivery{
		invitations:   make(map[string]identity.CreatedInvitation),
		passwordReset: make(map[string]identity.PasswordResetDelivery),
		verification:  make(map[string]identity.EmailVerificationDelivery),
	}
}

func (*identityE2EDelivery) Ready(context.Context) error { return nil }

func (delivery *identityE2EDelivery) DeliverInvitation(
	_ context.Context,
	created identity.CreatedInvitation,
) error {
	delivery.mu.Lock()
	defer delivery.mu.Unlock()
	delivery.invitations[created.User.NormalizedEmail] = created
	return nil
}

func (delivery *identityE2EDelivery) DeliverPasswordReset(
	_ context.Context,
	created identity.PasswordResetDelivery,
) error {
	delivery.mu.Lock()
	defer delivery.mu.Unlock()
	delivery.passwordReset[strings.ToLower(created.Email)] = created
	return nil
}

func (delivery *identityE2EDelivery) DeliverEmailVerification(
	_ context.Context,
	created identity.EmailVerificationDelivery,
) error {
	delivery.mu.Lock()
	defer delivery.mu.Unlock()
	delivery.verification[strings.ToLower(created.Email)] = created
	return nil
}

func (delivery *identityE2EDelivery) DeliverApplicantAccess(
	_ context.Context,
	created identity.ApplicantAccessDelivery,
) error {
	delivery.mu.Lock()
	defer delivery.mu.Unlock()
	delivery.verification[strings.ToLower(created.Email)] = identity.EmailVerificationDelivery{
		UserID: created.UserID, Email: created.Email, ExpiresAt: created.ExpiresAt,
		Token: created.Token,
	}
	return nil
}

func (delivery *identityE2EDelivery) invitation(
	email string,
) (identity.CreatedInvitation, bool) {
	delivery.mu.Lock()
	defer delivery.mu.Unlock()
	created, ok := delivery.invitations[strings.ToLower(email)]
	return created, ok
}

func (delivery *identityE2EDelivery) passwordResetFor(
	email string,
) (identity.PasswordResetDelivery, bool) {
	delivery.mu.Lock()
	defer delivery.mu.Unlock()
	created, ok := delivery.passwordReset[strings.ToLower(email)]
	return created, ok
}

func (delivery *identityE2EDelivery) verificationFor(
	email string,
) (identity.EmailVerificationDelivery, bool) {
	delivery.mu.Lock()
	defer delivery.mu.Unlock()
	created, ok := delivery.verification[strings.ToLower(email)]
	return created, ok
}

type identityE2EHarness struct {
	ctx       context.Context
	pool      *database.Pool
	server    *httptest.Server
	delivery  *identityE2EDelivery
	logs      *bytes.Buffer
	sensitive []string
}

func newIdentityE2EHarness(t *testing.T) *identityE2EHarness {
	return newIdentityE2EHarnessWithDelivery(t, nil)
}

func newIdentityE2EHarnessWithDelivery(t *testing.T, supplied IdentityDelivery) *identityE2EHarness {
	t.Helper()
	testDatabase := integration.NewPostgreSQL(
		t,
		integration.WithMigrations(migrations.Files),
	)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	t.Cleanup(cancel)
	pool := testDatabase.OpenPool(t)

	authenticationConfig := identity.DefaultAuthenticationConfig()
	authenticationConfig.MinimumActivityUpdateInterval = 0
	authentication, err := identity.NewPostgreSQLAuthenticationService(
		pool,
		authenticationConfig,
	)
	if err != nil {
		t.Fatalf("construct authentication service: %v", err)
	}
	invitations, err := identity.NewPostgreSQLInvitationService(
		pool,
		identity.DefaultInvitationConfig(),
	)
	if err != nil {
		t.Fatalf("construct invitation service: %v", err)
	}
	recovery, err := identity.NewPostgreSQLRecoveryService(
		pool,
		identity.DefaultRecoveryConfig(),
	)
	if err != nil {
		t.Fatalf("construct recovery service: %v", err)
	}
	policy, err := NewBrowserPolicy(BrowserPolicyConfig{
		Environment: "test", SessionCookie: identityE2ECookieName,
		SameSite: "Lax", TrustedOrigins: []string{identityE2EOrigin},
	})
	if err != nil {
		t.Fatalf("construct browser policy: %v", err)
	}
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	sessions, err := NewSessionMiddleware(
		logger,
		policy,
		gatewayauth.NewIdentitySessionVerifier(authentication),
	)
	if err != nil {
		t.Fatalf("construct session middleware: %v", err)
	}
	delivery := newIdentityE2EDelivery()
	if supplied == nil {
		supplied = delivery
	}
	api, err := NewIdentityAPI(
		logger,
		policy,
		sessions,
		authentication,
		invitations,
		recovery,
		supplied,
		nil,
	)
	if err != nil {
		t.Fatalf("construct Identity API: %v", err)
	}
	gateway := NewServer(
		0,
		logger,
		WithBrowserPolicy(policy),
		WithIdentityAPI(api),
		WithDependencies(DependencyCheck{
			Name: "postgresql", Required: true, Checker: pool,
		}),
	)
	testServer := httptest.NewServer(gateway.httpServer.Handler)
	t.Cleanup(testServer.Close)

	harness := &identityE2EHarness{
		ctx: ctx, pool: pool, server: testServer, delivery: delivery, logs: logs,
	}
	harness.seedIdentityCatalogueAndSubjects(t)
	return harness
}

func (harness *identityE2EHarness) seedIdentityCatalogueAndSubjects(t *testing.T) {
	t.Helper()
	now := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Microsecond)
	authorization := identity.NewAuthorizationRepository(harness.pool)
	roles := []identity.Role{
		{ID: identityE2EOwnerRoleID, Key: "platform.owner", Name: "Platform owner", Description: "Owns privileged Identity administration.", System: true, CreatedAt: now, UpdatedAt: now},
		{ID: identityE2EAdminRoleID, Key: identity.PrivilegedRoleAdministrator, Name: "Platform administrator", Description: "Administers the Kybern platform.", System: true, CreatedAt: now, UpdatedAt: now},
		{ID: identityE2EInstructorRoleID, Key: identity.PrivilegedRoleInstructor, Name: "Academy instructor", Description: "Delivers Academy learning.", System: true, CreatedAt: now, UpdatedAt: now},
	}
	for _, role := range roles {
		if _, err := authorization.CreateRole(harness.ctx, role); err != nil && !errors.Is(err, identity.ErrRoleKeyAlreadyExists) && !errors.Is(err, identity.ErrRoleAlreadyExists) {
			t.Fatalf("create role %q: %v", role.Key, err)
		}
	}
	permissions := []identity.Permission{
		{ID: identityE2EInviteAdminPermissionID, Key: identity.PermissionInviteAdministrator, Name: "Invite administrators", Description: "Invites platform administrators.", CreatedAt: now, UpdatedAt: now},
		{ID: identityE2EInviteInstructorPermissionID, Key: identity.PermissionInviteInstructor, Name: "Invite instructors", Description: "Invites Academy instructors.", CreatedAt: now, UpdatedAt: now},
	}
	for _, permission := range permissions {
		if _, err := authorization.CreatePermission(harness.ctx, permission); err != nil && !errors.Is(err, identity.ErrPermissionKeyAlreadyExists) && !errors.Is(err, identity.ErrPermissionAlreadyExists) {
			t.Fatalf("create permission %q: %v", permission.Key, err)
		}
		if _, err := authorization.GrantPermission(harness.ctx, identity.RolePermission{
			RoleID: identityE2EOwnerRoleID, PermissionID: permission.ID, GrantedAt: now,
		}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
			t.Fatalf("grant owner permission %q: %v", permission.Key, err)
		}
	}

	harness.createActiveUser(
		t, identityE2EOwnerID, identityE2EOwnerCredID,
		identityE2EOwnerEmail, identityE2EOwnerPassword, true, now,
	)
	harness.createActiveUser(
		t, identityE2EStudentID, identityE2EStudentCredID,
		identityE2EStudentEmail, identityE2EStudentPassword, true, now,
	)
	harness.createActiveUser(
		t, identityE2ERecoveryID, identityE2ERecoveryCredID,
		identityE2ERecoveryEmail, identityE2ERecoveryPassword, false, now,
	)
	assignments := []identity.RoleAssignment{
		{ID: identityE2EOwnerAssignmentID, UserID: identityE2EOwnerID, RoleID: identityE2EOwnerRoleID, GrantedAt: now.Add(2 * time.Second)},
		{ID: identityE2EStudentAssignmentID, UserID: identityE2EStudentID, RoleID: identityE2EStudentRoleID, GrantedAt: now.Add(2 * time.Second)},
	}
	for _, assignment := range assignments {
		if _, err := authorization.AssignRole(harness.ctx, assignment); err != nil {
			t.Fatalf("assign seeded role: %v", err)
		}
	}
}

func (harness *identityE2EHarness) createActiveUser(
	t *testing.T,
	userID identity.UserID,
	credentialID identity.CredentialID,
	email string,
	password string,
	verified bool,
	createdAt time.Time,
) {
	t.Helper()
	user, err := identity.NewUser(userID, email, createdAt)
	if err != nil {
		t.Fatalf("create user %s: %v", userID, err)
	}
	users := identity.NewUserRepository(harness.pool)
	user, err = users.Create(harness.ctx, user)
	if err != nil {
		t.Fatalf("store user %s: %v", userID, err)
	}
	activatedAt := createdAt.Add(time.Second)
	user.Status = identity.UserStatusActive
	user.StatusChangedAt = activatedAt
	if verified {
		user.EmailVerifiedAt = &activatedAt
	}
	user.UpdatedAt = activatedAt
	if _, err := users.Update(harness.ctx, user, createdAt); err != nil {
		t.Fatalf("activate user %s: %v", userID, err)
	}
	hash, err := identity.NewPasswordHasher().Hash([]byte(password))
	if err != nil {
		t.Fatalf("hash credential %s: %v", credentialID, err)
	}
	credential, err := identity.NewPasswordCredential(
		identity.NewPasswordCredentialParams{
			ID: credentialID, UserID: userID,
			Algorithm:   identity.PasswordAlgorithmArgon2id,
			EncodedHash: hash.Encoded(), CreatedAt: activatedAt,
		},
	)
	if err != nil {
		t.Fatalf("create credential %s: %v", credentialID, err)
	}
	if _, err := identity.NewCredentialRepository(harness.pool).Create(
		harness.ctx,
		credential,
	); err != nil {
		t.Fatalf("store credential %s: %v", credentialID, err)
	}
	harness.rememberSensitive(password)
}

func TestIdentityAPIEndToEndAgainstPostgreSQL(t *testing.T) {
	harness := newIdentityE2EHarness(t)

	t.Run("administrators and students share the browser authentication flow", func(t *testing.T) {
		harness.exerciseSessionLifecycle(
			t,
			identityE2EOwnerEmail,
			identityE2EOwnerPassword,
			identityE2EOwnerID,
		)
		harness.exerciseSessionLifecycle(
			t,
			identityE2EStudentEmail,
			identityE2EStudentPassword,
			identityE2EStudentID,
		)
	})

	t.Run("privileged instructor invitation and first login", func(t *testing.T) {
		harness.exerciseInvitationJourney(t)
	})

	t.Run("non enumerating recovery and email verification", func(t *testing.T) {
		harness.exerciseRecoveryJourney(t)
	})

	harness.assertDurableJourneyEvidence(t)
	harness.assertSensitiveValuesAbsentFromLogs(t)
}

func (harness *identityE2EHarness) exerciseSessionLifecycle(
	t *testing.T,
	email string,
	password string,
	wantUserID identity.UserID,
) {
	t.Helper()
	client := harness.newClient(t)
	login := harness.login(t, client, email, password, http.StatusOK)
	if login.User.ID != string(wantUserID) || login.MustChangePassword {
		t.Fatalf("login user/must-change = %s/%t", login.User.ID, login.MustChangePassword)
	}

	me := harness.request(t, client, http.MethodGet, "/v1/auth/me", nil, "")
	me.assertStatus(t, http.StatusOK)
	var current struct {
		Data struct {
			User      identityE2EUser `json:"user"`
			SessionID string          `json:"sessionId"`
		} `json:"data"`
	}
	me.decode(t, &current)
	if current.Data.User.ID != string(wantUserID) || current.Data.SessionID == "" {
		t.Fatalf("current user response = %+v", current.Data)
	}

	oldSession := harness.sessionSecret(t, client)
	refresh := harness.request(
		t,
		client,
		http.MethodPost,
		"/v1/auth/refresh",
		nil,
		login.CSRFToken,
	)
	refresh.assertStatus(t, http.StatusOK)
	var refreshed struct {
		Data struct {
			CSRFToken string `json:"csrfToken"`
		} `json:"data"`
	}
	refresh.decode(t, &refreshed)
	newSession := harness.sessionSecret(t, client)
	if newSession == oldSession || refreshed.Data.CSRFToken == login.CSRFToken {
		t.Fatal("refresh did not rotate both browser secrets")
	}
	if bytes.Contains(refresh.body, []byte(oldSession)) ||
		bytes.Contains(refresh.body, []byte(newSession)) {
		t.Fatal("refresh response exposed an opaque session secret")
	}
	harness.rememberSensitive(oldSession, newSession, refreshed.Data.CSRFToken)

	staleCSRF := harness.request(
		t,
		client,
		http.MethodPost,
		"/v1/auth/logout",
		nil,
		login.CSRFToken,
	)
	staleCSRF.assertError(t, http.StatusForbidden, "CSRF_VALIDATION_FAILED")

	logout := harness.request(
		t,
		client,
		http.MethodPost,
		"/v1/auth/logout",
		nil,
		refreshed.Data.CSRFToken,
	)
	logout.assertStatus(t, http.StatusNoContent)
	if len(logout.body) != 0 || len(harness.cookies(t, client)) != 0 {
		t.Fatalf("logout body/cookies = %q/%+v", logout.body, harness.cookies(t, client))
	}

	me = harness.request(t, client, http.MethodGet, "/v1/auth/me", nil, "")
	me.assertError(t, http.StatusUnauthorized, ErrorCodeAuthenticationRequired)
}

func (harness *identityE2EHarness) exerciseInvitationJourney(t *testing.T) {
	t.Helper()
	ownerClient := harness.newClient(t)
	owner := harness.login(
		t,
		ownerClient,
		identityE2EOwnerEmail,
		identityE2EOwnerPassword,
		http.StatusOK,
	)
	studentClient := harness.newClient(t)
	student := harness.login(
		t,
		studentClient,
		identityE2EStudentEmail,
		identityE2EStudentPassword,
		http.StatusOK,
	)
	denied := harness.requestJSON(
		t,
		studentClient,
		http.MethodPost,
		"/v1/identity/invitations",
		map[string]any{"email": "denied-instructor@example.com", "target": "instructor"},
		student.CSRFToken,
	)
	denied.assertError(t, http.StatusForbidden, "INVITATION_FORBIDDEN")
	if _, delivered := harness.delivery.invitation("denied-instructor@example.com"); delivered {
		t.Fatal("forbidden invitation reached the delivery boundary")
	}

	instructorEmail := "invited-instructor@example.com"
	issued := harness.requestJSON(
		t,
		ownerClient,
		http.MethodPost,
		"/v1/identity/invitations",
		map[string]any{"email": instructorEmail, "target": "instructor"},
		owner.CSRFToken,
	)
	issued.assertStatus(t, http.StatusCreated)
	var invitationResponse struct {
		Data struct {
			Invitation struct {
				ID   string          `json:"id"`
				User identityE2EUser `json:"user"`
				Role struct {
					Key string `json:"key"`
				} `json:"role"`
			} `json:"invitation"`
		} `json:"data"`
	}
	issued.decode(t, &invitationResponse)
	delivered, ok := harness.delivery.invitation(instructorEmail)
	if !ok {
		t.Fatal("issued invitation did not reach the delivery boundary")
	}
	invitationToken := delivered.Token.Encoded()
	harness.rememberSensitive(invitationToken, identityE2EInstructorPassword, identityE2EInstructorNewPassword)
	if invitationResponse.Data.Invitation.ID != string(delivered.Secret.ID) ||
		invitationResponse.Data.Invitation.User.Status != string(identity.UserStatusPending) ||
		invitationResponse.Data.Invitation.Role.Key != identity.PrivilegedRoleInstructor {
		t.Fatalf("invitation response = %+v", invitationResponse.Data.Invitation)
	}
	if bytes.Contains(issued.body, []byte(invitationToken)) ||
		bytes.Contains(issued.body, []byte(harness.sessionSecret(t, ownerClient))) {
		t.Fatal("invitation response exposed a one-time or session secret")
	}

	accepted := harness.requestJSON(
		t,
		harness.newClient(t),
		http.MethodPost,
		"/v1/identity/invitations/accept",
		map[string]any{
			"token": invitationToken, "password": identityE2EInstructorPassword,
		},
		"",
	)
	accepted.assertStatus(t, http.StatusOK)
	var acceptedResponse struct {
		Data struct {
			User               identityE2EUser `json:"user"`
			MustChangePassword bool            `json:"mustChangePassword"`
		} `json:"data"`
	}
	accepted.decode(t, &acceptedResponse)
	if !acceptedResponse.Data.MustChangePassword ||
		acceptedResponse.Data.User.Status != string(identity.UserStatusActive) {
		t.Fatalf("accepted invitation response = %+v", acceptedResponse.Data)
	}
	invitedUserID := acceptedResponse.Data.User.ID

	reused := harness.requestJSON(
		t,
		harness.newClient(t),
		http.MethodPost,
		"/v1/identity/invitations/accept",
		map[string]any{
			"token": invitationToken, "password": identityE2EInstructorPassword,
		},
		"",
	)
	reused.assertError(t, http.StatusBadRequest, "INVALID_INVITATION")

	instructorClient := harness.newClient(t)
	instructor := harness.login(
		t,
		instructorClient,
		instructorEmail,
		identityE2EInstructorPassword,
		http.StatusOK,
	)
	if !instructor.MustChangePassword || instructor.User.ID != invitedUserID {
		t.Fatalf("temporary instructor login = %+v", instructor)
	}
	temporarySession := harness.sessionSecret(t, instructorClient)
	changed := harness.requestJSON(
		t,
		instructorClient,
		http.MethodPost,
		"/v1/auth/password/first-login",
		map[string]any{
			"currentPassword": identityE2EInstructorPassword,
			"newPassword":     identityE2EInstructorNewPassword,
		},
		instructor.CSRFToken,
	)
	changed.assertStatus(t, http.StatusNoContent)
	if len(harness.cookies(t, instructorClient)) != 0 {
		t.Fatal("first-login password change did not clear the browser cookie")
	}
	harness.rememberSensitive(temporarySession)
	current := harness.request(
		t,
		harness.clientWithSession(t, temporarySession),
		http.MethodGet,
		"/v1/auth/me",
		nil,
		"",
	)
	current.assertError(t, http.StatusUnauthorized, ErrorCodeAuthenticationRequired)
	harness.login(
		t,
		harness.newClient(t),
		instructorEmail,
		identityE2EInstructorPassword,
		http.StatusUnauthorized,
	)
	instructorClient = harness.newClient(t)
	instructor = harness.login(
		t,
		instructorClient,
		instructorEmail,
		identityE2EInstructorNewPassword,
		http.StatusOK,
	)
	if instructor.MustChangePassword {
		t.Fatal("replacement instructor password still requires first-login change")
	}

	forbidden := harness.requestJSON(
		t,
		instructorClient,
		http.MethodPost,
		"/v1/identity/invitations",
		map[string]any{"email": "forbidden-admin@example.com", "target": "administrator"},
		instructor.CSRFToken,
	)
	forbidden.assertError(t, http.StatusForbidden, "INVITATION_FORBIDDEN")

	revokedEmail := "revoked-admin@example.com"
	revocable := harness.requestJSON(
		t,
		ownerClient,
		http.MethodPost,
		"/v1/identity/invitations",
		map[string]any{"email": revokedEmail, "target": "administrator"},
		owner.CSRFToken,
	)
	revocable.assertStatus(t, http.StatusCreated)
	revokedDelivery, ok := harness.delivery.invitation(revokedEmail)
	if !ok {
		t.Fatal("revocable invitation did not reach delivery")
	}
	revokedToken := revokedDelivery.Token.Encoded()
	harness.rememberSensitive(revokedToken)
	revoked := harness.requestJSON(
		t,
		ownerClient,
		http.MethodPost,
		fmt.Sprintf(
			"/v1/identity/invitations/%s/revoke",
			revokedDelivery.Secret.ID,
		),
		map[string]any{"reason": "access no longer required"},
		owner.CSRFToken,
	)
	revoked.assertStatus(t, http.StatusNoContent)
	revokedAccept := harness.requestJSON(
		t,
		harness.newClient(t),
		http.MethodPost,
		"/v1/identity/invitations/accept",
		map[string]any{
			"token": revokedToken, "password": "revoked-admin-password-92",
		},
		"",
	)
	harness.rememberSensitive("revoked-admin-password-92")
	revokedAccept.assertError(t, http.StatusBadRequest, "INVALID_INVITATION")

	var roleKey string
	var mustChange bool
	if err := harness.pool.QueryRow(harness.ctx, `
		SELECT r.role_key, c.must_change_at_next_login
		FROM auth.users AS u
		JOIN auth.role_assignments AS ra ON ra.user_id = u.id
		JOIN auth.roles AS r ON r.id = ra.role_id
		JOIN auth.credentials AS c ON c.user_id = u.id
		WHERE u.id = $1::uuid`,
		invitedUserID,
	).Scan(&roleKey, &mustChange); err != nil {
		t.Fatalf("inspect accepted instructor state: %v", err)
	}
	if roleKey != identity.PrivilegedRoleInstructor || mustChange {
		t.Fatalf("accepted instructor role/must-change = %s/%t", roleKey, mustChange)
	}
}

func (harness *identityE2EHarness) exerciseRecoveryJourney(t *testing.T) {
	t.Helper()
	client := harness.newClient(t)
	login := harness.login(
		t,
		client,
		identityE2ERecoveryEmail,
		identityE2ERecoveryPassword,
		http.StatusOK,
	)
	activeSession := harness.sessionSecret(t, client)
	harness.rememberSensitive(activeSession, login.CSRFToken)

	unknownVerification := harness.requestJSON(
		t,
		harness.newClient(t),
		http.MethodPost,
		"/v1/auth/email-verification/request",
		map[string]any{"email": "unknown-verification@example.com"},
		"",
	)
	knownVerification := harness.requestJSON(
		t,
		harness.newClient(t),
		http.MethodPost,
		"/v1/auth/email-verification/request",
		map[string]any{"email": identityE2ERecoveryEmail},
		"",
	)
	unknownVerification.assertStatus(t, http.StatusAccepted)
	knownVerification.assertStatus(t, http.StatusAccepted)
	if !bytes.Equal(unknownVerification.body, knownVerification.body) {
		t.Fatalf(
			"verification request enumerates account eligibility: unknown=%s known=%s",
			unknownVerification.body,
			knownVerification.body,
		)
	}
	if _, delivered := harness.delivery.verificationFor("unknown-verification@example.com"); delivered {
		t.Fatal("unknown verification request reached delivery")
	}
	verification, ok := harness.delivery.verificationFor(identityE2ERecoveryEmail)
	if !ok {
		t.Fatal("eligible verification request did not reach delivery")
	}
	verificationToken := verification.Token.Encoded()
	harness.rememberSensitive(verificationToken)
	if bytes.Contains(knownVerification.body, []byte(verificationToken)) {
		t.Fatal("verification request response exposed its token")
	}
	verified := harness.requestJSON(
		t,
		harness.newClient(t),
		http.MethodPost,
		"/v1/auth/email-verification/confirm",
		map[string]any{"token": verificationToken},
		"",
	)
	verified.assertStatus(t, http.StatusOK)
	var verificationResponse struct {
		Data struct {
			User identityE2EUser `json:"user"`
		} `json:"data"`
	}
	verified.decode(t, &verificationResponse)
	if verificationResponse.Data.User.EmailVerifiedAt == nil {
		t.Fatal("verification response omitted the persisted verification time")
	}
	verificationReuse := harness.requestJSON(
		t,
		harness.newClient(t),
		http.MethodPost,
		"/v1/auth/email-verification/confirm",
		map[string]any{"token": verificationToken},
		"",
	)
	verificationReuse.assertError(
		t,
		http.StatusBadRequest,
		"INVALID_EMAIL_VERIFICATION",
	)

	unknownReset := harness.requestJSON(
		t,
		harness.newClient(t),
		http.MethodPost,
		"/v1/auth/password-reset/request",
		map[string]any{"email": "unknown-reset@example.com"},
		"",
	)
	knownReset := harness.requestJSON(
		t,
		harness.newClient(t),
		http.MethodPost,
		"/v1/auth/password-reset/request",
		map[string]any{"email": identityE2ERecoveryEmail},
		"",
	)
	unknownReset.assertStatus(t, http.StatusAccepted)
	knownReset.assertStatus(t, http.StatusAccepted)
	if !bytes.Equal(unknownReset.body, knownReset.body) {
		t.Fatalf(
			"password-reset request enumerates account eligibility: unknown=%s known=%s",
			unknownReset.body,
			knownReset.body,
		)
	}
	if _, delivered := harness.delivery.passwordResetFor("unknown-reset@example.com"); delivered {
		t.Fatal("unknown password-reset request reached delivery")
	}
	reset, ok := harness.delivery.passwordResetFor(identityE2ERecoveryEmail)
	if !ok {
		t.Fatal("eligible password-reset request did not reach delivery")
	}
	resetToken := reset.Token.Encoded()
	harness.rememberSensitive(resetToken, identityE2ERecoveryNewPassword)
	if bytes.Contains(knownReset.body, []byte(resetToken)) {
		t.Fatal("password-reset request response exposed its token")
	}
	completed := harness.requestJSON(
		t,
		harness.newClient(t),
		http.MethodPost,
		"/v1/auth/password-reset/confirm",
		map[string]any{
			"token": resetToken, "newPassword": identityE2ERecoveryNewPassword,
		},
		"",
	)
	completed.assertStatus(t, http.StatusNoContent)
	resetReuse := harness.requestJSON(
		t,
		harness.newClient(t),
		http.MethodPost,
		"/v1/auth/password-reset/confirm",
		map[string]any{
			"token": resetToken, "newPassword": "unused-recovery-password-45",
		},
		"",
	)
	harness.rememberSensitive("unused-recovery-password-45")
	resetReuse.assertError(t, http.StatusBadRequest, "INVALID_PASSWORD_RESET")

	current := harness.request(t, client, http.MethodGet, "/v1/auth/me", nil, "")
	current.assertError(t, http.StatusUnauthorized, ErrorCodeAuthenticationRequired)
	harness.login(
		t,
		harness.newClient(t),
		identityE2ERecoveryEmail,
		identityE2ERecoveryPassword,
		http.StatusUnauthorized,
	)
	recoveredClient := harness.newClient(t)
	recovered := harness.login(
		t,
		recoveredClient,
		identityE2ERecoveryEmail,
		identityE2ERecoveryNewPassword,
		http.StatusOK,
	)
	if recovered.User.EmailVerifiedAt == nil {
		t.Fatal("recovered login lost the verified email state")
	}

	var revokedSessions int
	if err := harness.pool.QueryRow(harness.ctx, `
		SELECT COUNT(*)
		FROM auth.sessions
		WHERE user_id = $1::uuid
		  AND status = 'revoked'
		  AND revocation_reason = 'password_reset'`,
		identityE2ERecoveryID,
	).Scan(&revokedSessions); err != nil {
		t.Fatalf("inspect password-reset session revocation: %v", err)
	}
	if revokedSessions < 1 {
		t.Fatalf("password-reset revoked sessions = %d, want at least one", revokedSessions)
	}
}

type identityE2EUser struct {
	ID              string     `json:"id"`
	Email           string     `json:"email"`
	Status          string     `json:"status"`
	EmailVerifiedAt *time.Time `json:"emailVerifiedAt"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

type identityE2ELoginData struct {
	User               identityE2EUser `json:"user"`
	CSRFToken          string          `json:"csrfToken"`
	SessionExpiresAt   time.Time       `json:"sessionExpiresAt"`
	MustChangePassword bool            `json:"mustChangePassword"`
}

type identityE2EResponse struct {
	status  int
	header  http.Header
	body    []byte
	cookies []*http.Cookie
}

func (response identityE2EResponse) assertStatus(t *testing.T, want int) {
	t.Helper()
	if response.status != want {
		t.Fatalf("HTTP status/body = %d/%s, want %d", response.status, response.body, want)
	}
	if response.header.Get("X-Request-ID") == "" {
		t.Fatal("Gateway response omitted X-Request-ID")
	}
	if response.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", response.header.Get("Cache-Control"))
	}
}

func (response identityE2EResponse) assertError(
	t *testing.T,
	wantStatus int,
	wantCode string,
) {
	t.Helper()
	response.assertStatus(t, wantStatus)
	var envelope ErrorEnvelope
	response.decode(t, &envelope)
	if envelope.Error.Code != wantCode || envelope.Error.Message == "" {
		t.Fatalf("error response = %+v, want code %s", envelope.Error, wantCode)
	}
}

func (response identityE2EResponse) decode(t *testing.T, target any) {
	t.Helper()
	if err := json.Unmarshal(response.body, target); err != nil {
		t.Fatalf("decode HTTP response %q: %v", response.body, err)
	}
}

func (harness *identityE2EHarness) newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}
	return &http.Client{Jar: jar, Timeout: 20 * time.Second}
}

func (harness *identityE2EHarness) clientWithSession(
	t *testing.T,
	secret string,
) *http.Client {
	t.Helper()
	client := harness.newClient(t)
	serverURL, err := url.Parse(harness.server.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	client.Jar.SetCookies(serverURL, []*http.Cookie{{
		Name: identityE2ECookieName, Value: secret, Path: "/",
	}})
	return client
}

func (harness *identityE2EHarness) cookies(
	t *testing.T,
	client *http.Client,
) []*http.Cookie {
	t.Helper()
	serverURL, err := url.Parse(harness.server.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	return client.Jar.Cookies(serverURL)
}

func (harness *identityE2EHarness) sessionSecret(
	t *testing.T,
	client *http.Client,
) string {
	t.Helper()
	for _, cookie := range harness.cookies(t, client) {
		if cookie.Name == identityE2ECookieName {
			return cookie.Value
		}
	}
	t.Fatal("browser has no Identity session cookie")
	return ""
}

func (harness *identityE2EHarness) requestJSON(
	t *testing.T,
	client *http.Client,
	method string,
	path string,
	payload any,
	csrf string,
) identityE2EResponse {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("encode %s payload: %v", path, err)
	}
	return harness.request(t, client, method, path, body, csrf)
}

func (harness *identityE2EHarness) request(
	t *testing.T,
	client *http.Client,
	method string,
	path string,
	body []byte,
	csrf string,
) identityE2EResponse {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(
		harness.ctx,
		method,
		harness.server.URL+path,
		reader,
	)
	if err != nil {
		t.Fatalf("create %s %s request: %v", method, path, err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && method != http.MethodHead {
		request.Header.Set("Origin", identityE2EOrigin)
	}
	if csrf != "" {
		request.Header.Set(CSRFHeaderName, csrf)
	}
	request.Header.Set("X-Request-ID", "identity-e2e-"+strings.Trim(path, "/"))
	request.Header.Set("User-Agent", "Kybern Identity API end-to-end test")
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("perform %s %s: %v", method, path, err)
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		t.Fatalf("read %s %s response: %v", method, path, err)
	}
	return identityE2EResponse{
		status: response.StatusCode, header: response.Header.Clone(),
		body: responseBody, cookies: response.Cookies(),
	}
}

func (harness *identityE2EHarness) login(
	t *testing.T,
	client *http.Client,
	email string,
	password string,
	wantStatus int,
) identityE2ELoginData {
	t.Helper()
	response := harness.requestJSON(
		t,
		client,
		http.MethodPost,
		"/v1/auth/login",
		map[string]any{"email": email, "password": password},
		"",
	)
	if wantStatus != http.StatusOK {
		response.assertError(t, wantStatus, "INVALID_CREDENTIALS")
		if bytes.Contains(response.body, []byte(email)) ||
			bytes.Contains(response.body, []byte(password)) {
			t.Fatal("invalid-login response exposed submitted credentials")
		}
		return identityE2ELoginData{}
	}
	response.assertStatus(t, http.StatusOK)
	var envelope struct {
		Data identityE2ELoginData `json:"data"`
	}
	response.decode(t, &envelope)
	if envelope.Data.CSRFToken == "" || envelope.Data.SessionExpiresAt.IsZero() {
		t.Fatalf("login response = %+v", envelope.Data)
	}
	var sessionCookie *http.Cookie
	for _, cookie := range response.cookies {
		if cookie.Name == identityE2ECookieName {
			sessionCookie = cookie
			break
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly || sessionCookie.Path != "/" ||
		sessionCookie.SameSite != http.SameSiteLaxMode || sessionCookie.MaxAge < 1 {
		t.Fatalf("login session cookie = %+v", sessionCookie)
	}
	if bytes.Contains(response.body, []byte(password)) ||
		bytes.Contains(response.body, []byte(sessionCookie.Value)) {
		t.Fatal("login response exposed a password or opaque session secret")
	}
	harness.rememberSensitive(password, sessionCookie.Value, envelope.Data.CSRFToken)
	return envelope.Data
}

func (harness *identityE2EHarness) rememberSensitive(values ...string) {
	for _, value := range values {
		if value != "" {
			harness.sensitive = append(harness.sensitive, value)
		}
	}
}

func (harness *identityE2EHarness) assertDurableJourneyEvidence(t *testing.T) {
	t.Helper()
	rows, err := harness.pool.Query(harness.ctx, `
		SELECT event_type, payload::text
		FROM shared.outbox_events
		ORDER BY occurred_at, id`)
	if err != nil {
		t.Fatalf("query Identity journey events: %v", err)
	}
	defer rows.Close()
	securityOperations := make(map[string]int)
	domainEvents := make(map[string]int)
	for rows.Next() {
		var eventType, payload string
		if err := rows.Scan(&eventType, &payload); err != nil {
			t.Fatalf("scan Identity journey event: %v", err)
		}
		for _, sensitive := range harness.sensitive {
			if strings.Contains(payload, sensitive) {
				t.Errorf("outbox event %s contains a sensitive value", eventType)
			}
		}
		if eventType == identity.SecurityAuditEventType {
			var audit struct {
				Operation string `json:"operation"`
			}
			if err := json.Unmarshal([]byte(payload), &audit); err != nil {
				t.Fatalf("decode security audit payload: %v", err)
			}
			securityOperations[audit.Operation]++
			continue
		}
		domainEvents[eventType]++
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate Identity journey events: %v", err)
	}
	for operation, minimum := range map[string]int{
		"login": 8, "session_refresh": 2, "session_logout": 2,
		"invitation_issue": 2, "invitation_accept": 1,
		"invitation_revoke": 1, "first_login_password_change": 1,
		"password_reset_request": 1, "password_reset_confirm": 1,
		"email_verification_request": 1, "email_verification_confirm": 1,
	} {
		if securityOperations[operation] < minimum {
			t.Errorf(
				"security operation %q count = %d, want at least %d",
				operation,
				securityOperations[operation],
				minimum,
			)
		}
	}
	for eventType, minimum := range map[string]int{
		"identity.password.changed.v1":    2,
		"identity.user.email_verified.v1": 2,
		"identity.user.role_changed.v1":   1,
	} {
		if domainEvents[eventType] < minimum {
			t.Errorf(
				"domain event %q count = %d, want at least %d",
				eventType,
				domainEvents[eventType],
				minimum,
			)
		}
	}
}

func (harness *identityE2EHarness) assertSensitiveValuesAbsentFromLogs(
	t *testing.T,
) {
	t.Helper()
	logged := harness.logs.String()
	for _, sensitive := range harness.sensitive {
		if strings.Contains(logged, sensitive) {
			t.Errorf("structured Gateway logs contain a sensitive value")
		}
	}
}
