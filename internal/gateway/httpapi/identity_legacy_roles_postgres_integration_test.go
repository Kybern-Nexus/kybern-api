package httpapi

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

func TestLegacyRoleAuthorizationAgainstPostgreSQL(t *testing.T) {
	h := newIdentityE2EHarness(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	user, err := identity.NewUser(identity.UserID(uuid.NewString()), "role-import-http@example.test", at)
	if err != nil {
		t.Fatal(err)
	}
	user.Status = identity.UserStatusActive
	user.EmailVerifiedAt = &at
	password := "Synthetic role import password 94!"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := identity.NewPasswordCredential(identity.NewPasswordCredentialParams{ID: identity.CredentialID(uuid.NewString()), UserID: user.ID, Algorithm: identity.PasswordAlgorithmBcrypt, EncodedHash: string(hash), CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.pool.WithinTransaction(h.ctx, func(tx database.Transaction) error {
		_, err := identity.ImportLegacyPrincipal(h.ctx, tx, identity.LegacyPrincipal{User: user, Credential: &credential})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	repo := identity.NewAuthorizationRepository(h.pool)
	if _, err := repo.GrantPermission(h.ctx, identity.RolePermission{RoleID: identityE2EAdminRoleID, PermissionID: identityE2EInviteInstructorPermissionID, GrantedAt: at}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatal(err)
	}
	rows, err := h.pool.Query(h.ctx, `SELECT p.permission_key FROM auth.role_permissions rp JOIN auth.permissions p ON p.id=rp.permission_id WHERE rp.role_id=$1::uuid ORDER BY p.permission_key COLLATE "C"`, identityE2EAdminRoleID)
	if err != nil {
		t.Fatal(err)
	}
	permissions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	actor := identityE2EOwnerID
	grant := identity.LegacyRoleGrant{Assignment: identity.RoleAssignment{ID: identity.RoleAssignmentID(uuid.NewString()), UserID: user.ID, RoleID: identityE2EAdminRoleID, GrantedBy: &actor, GrantedAt: at}, RoleKey: identity.PrivilegedRoleAdministrator, ExpectedPermissions: permissions, EvidenceDigest: sha256.Sum256([]byte("synthetic-reviewed-admin-evidence"))}
	apply := func() bool {
		t.Helper()
		var replay bool
		if err := h.pool.WithinTransaction(h.ctx, func(tx database.Transaction) error {
			var err error
			replay, err = identity.ImportLegacyRoleGrant(h.ctx, tx, grant)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return replay
	}
	client := h.newClient(t)
	login := h.login(t, client, user.Email, password, http.StatusOK)
	invite := func(email string, status int) {
		t.Helper()
		r := h.requestJSON(t, client, http.MethodPost, "/v1/identity/invitations", map[string]any{"email": email, "target": "instructor"}, login.CSRFToken)
		r.assertStatus(t, status)
	}
	invite("before-role@example.test", http.StatusForbidden)
	var before int
	if err := h.pool.QueryRow(h.ctx, `SELECT count(*) FROM shared.outbox_events`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if apply() {
		t.Fatal("initial role was replay")
	}
	var after int
	if err := h.pool.QueryRow(h.ctx, `SELECT count(*) FROM shared.outbox_events`).Scan(&after); err != nil || before != after {
		t.Fatal("role import emitted onboarding event")
	}
	invite("after-role@example.test", http.StatusCreated)
	if _, err := repo.RevokeRoleAssignment(h.ctx, grant.Assignment.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	invite("after-revoke@example.test", http.StatusForbidden)
	if !apply() {
		t.Fatal("revoked role did not replay")
	}
	invite("after-replay@example.test", http.StatusForbidden)
	if _, delivered := h.delivery.invitation("after-replay@example.test"); delivered {
		t.Fatal("revoked privilege sent invitation")
	}
	h.rememberSensitive(password, string(hash))
	h.assertSensitiveValuesAbsentFromLogs(t)
}
