package httpapi

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

func TestLegacyIdentityLoginReplayAgainstPostgreSQL(t *testing.T) {
	h := newIdentityE2EHarness(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	user, err := identity.NewUser(identity.UserID(uuid.NewString()), "legacy-login@example.test", at)
	if err != nil {
		t.Fatal(err)
	}
	user.Status = identity.UserStatusActive
	user.EmailVerifiedAt = &at
	password := "Synthetic legacy credential 78!"
	encoded, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := identity.NewPasswordCredential(identity.NewPasswordCredentialParams{ID: identity.CredentialID(uuid.NewString()), UserID: user.ID, Algorithm: identity.PasswordAlgorithmBcrypt, EncodedHash: string(encoded), MustChangeAtNextLogin: true, CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.LegacyPrincipal{User: user, Credential: &credential}
	apply := func() (bool, error) {
		var replay bool
		err := h.pool.WithinTransaction(h.ctx, func(tx database.Transaction) error {
			var err error
			replay, err = identity.ImportLegacyPrincipal(h.ctx, tx, principal)
			return err
		})
		return replay, err
	}
	var before int
	if err := h.pool.QueryRow(h.ctx, `SELECT count(*) FROM shared.outbox_events`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if replay, err := apply(); err != nil || replay {
		t.Fatalf("import=%t %v", replay, err)
	}
	var after, roles int
	if err := h.pool.QueryRow(h.ctx, `SELECT (SELECT count(*) FROM shared.outbox_events),(SELECT count(*) FROM auth.role_assignments WHERE user_id=$1::uuid)`, user.ID).Scan(&after, &roles); err != nil || after != before || roles != 0 {
		t.Fatalf("import emitted events or granted roles: %d/%d/%d %v", before, after, roles, err)
	}
	client := h.newClient(t)
	login := h.login(t, client, user.Email, password, http.StatusOK)
	if !login.MustChangePassword {
		t.Fatal("mandatory password change was lost")
	}
	credentials := identity.NewCredentialRepository(h.pool)
	upgraded, err := credentials.FindByID(h.ctx, credential.ID)
	if err != nil || upgraded.PasswordAlgorithm != identity.PasswordAlgorithmArgon2id {
		t.Fatal("live login did not upgrade bcrypt")
	}
	if replay, err := apply(); err != nil || !replay {
		t.Fatalf("post-login replay=%t %v", replay, err)
	}
	retained, err := credentials.FindByID(h.ctx, credential.ID)
	if err != nil || retained.PasswordHash.Encoded() != upgraded.PasswordHash.Encoded() {
		t.Fatal("replay restored obsolete bcrypt")
	}
	newPassword := "Completely new live password 93!"
	changed := h.requestJSON(t, client, http.MethodPost, "/v1/auth/password/first-login", map[string]any{"currentPassword": password, "newPassword": newPassword}, login.CSRFToken)
	changed.assertStatus(t, http.StatusNoContent)
	if replay, err := apply(); err != nil || !replay {
		t.Fatalf("post-change replay=%t %v", replay, err)
	}
	h.login(t, h.newClient(t), user.Email, password, http.StatusUnauthorized)
	current := h.login(t, h.newClient(t), user.Email, newPassword, http.StatusOK)
	if current.MustChangePassword {
		t.Fatal("replay restored mandatory-change flag")
	}
	// Current email/status are owned by live Identity operations, not V1.
	if _, err := h.pool.Exec(h.ctx, `UPDATE auth.users SET email='changed@example.test',normalized_email='changed@example.test',status='suspended' WHERE id=$1::uuid`, user.ID); err != nil {
		t.Fatal(err)
	}
	if replay, err := apply(); err != nil || !replay {
		t.Fatalf("status/email replay=%t %v", replay, err)
	}
	stored, err := identity.NewUserRepository(h.pool).FindByID(h.ctx, user.ID)
	if err != nil || stored.Status != identity.UserStatusSuspended || stored.Email != "changed@example.test" {
		t.Fatal("replay reset operational identity state")
	}
	principal.User.Email = "another-source@example.test"
	principal.User.NormalizedEmail = principal.User.Email
	if _, err := apply(); !errors.Is(err, identity.ErrLegacyImportConflict) {
		t.Fatalf("changed original intent=%v", err)
	}
	if _, err := h.pool.Exec(h.ctx, `UPDATE auth.legacy_import_receipts SET imported_at=NOW() WHERE user_id=$1::uuid`, user.ID); err == nil {
		t.Fatal("mutable import receipt")
	}
	if _, err := h.pool.Exec(h.ctx, `DELETE FROM auth.credentials WHERE id=$1::uuid`, credential.ID); err == nil {
		t.Fatal("original credential provenance could be deleted")
	}
	h.rememberSensitive(password, newPassword, string(encoded), upgraded.PasswordHash.Encoded())
	h.assertSensitiveValuesAbsentFromLogs(t)
}
