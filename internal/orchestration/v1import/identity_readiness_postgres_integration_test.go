package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

func TestIdentityReadinessCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	c := reviewConfig()
	c.Version, c.BatchSize = 2, 2
	c.SourceDatabase, c.TargetDatabase = source.Name(), target.Name()
	c.SourceRows = 7
	c.Principals = nil
	seedActor(t, tp, c.ActorID)
	if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='identity.legacy_import.apply'`); err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("Synthetic readiness password 83!"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	userIDs := make([]identity.UserID, 7)
	for i := 1; i <= 7; i++ {
		id := strconv.Itoa(i)
		email := "readiness-" + id + "@example.test"
		if _, err := sp.Exec(ctx, `INSERT INTO public.users(id,username,email,password_hash,first_name,last_name,created_at,role,is_first_login) VALUES($1,$2,$3,$4,'Synthetic','Readiness',$5,'admin',$6)`, id, "readiness-"+id, email, string(hash), c.CutoverAt.Add(-time.Hour), i == 3); err != nil {
			t.Fatal(err)
		}
		ref := SourcePrincipalRef{Table: "users", ID: id}
		p := PrincipalReview{Canonical: ref, Sources: []SourcePrincipalRef{ref}, RequirePasswordSetup: true}
		if i != 1 && i != 7 {
			p.AddressControl = &AddressControlReview{EvidenceRef: "private-readiness-evidence", VerifiedAt: c.CutoverAt}
		}
		if i == 3 || i == 4 {
			p.RequirePasswordSetup = false
			p.CredentialSource = &p.Canonical
		}
		c.Principals = append(c.Principals, p)
		userIDs[i-1] = identity.UserID(uuid.NewSHA1(uuid.MustParse(c.Namespace), []byte("kybern-v1/identity/principal/v1\x00users\x00"+id)).String())
	}
	snapshot, err := InspectIdentity(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	c.SourceSHA256 = snapshot.SHA256
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	configPath, signaturePath := filepath.Join(dir, "review.json"), filepath.Join(dir, "review.sig")
	writeReview := func(config IdentityReviewConfig) {
		t.Helper()
		raw, _ := json.Marshal(config)
		if err := os.WriteFile(configPath, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(signaturePath, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(private, raw))), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeReview(c)
	env := []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "KYBERN_V1_DATABASE_URL=") && !strings.HasPrefix(entry, "KYBERN_IMPORT_") {
			env = append(env, entry)
		}
	}
	// Both connections enforce read-only even before the command's own SET.
	env = append(env, "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL="+target.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(public))
	fingerprint := func(pool *database.Pool) string {
		t.Helper()
		var parts []string
		for _, table := range []string{"auth.users", "auth.credentials", "auth.one_time_secrets", "auth.sessions", "auth.role_assignments", "auth.legacy_import_receipts", "shared.legacy_id_mappings", "shared.import_runs", "shared.import_checkpoints", "shared.import_completions", "shared.outbox_events"} {
			var digest string
			if err := pool.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(row_to_json(t)::text,E'\n' ORDER BY row_to_json(t)::text),'')) FROM `+table+` t`).Scan(&digest); err != nil {
				t.Fatal(err)
			}
			parts = append(parts, digest)
		}
		return strings.Join(parts, ":")
	}
	run := func(wantSuccess bool) IdentityReadinessReport {
		t.Helper()
		before := fingerprint(tp)
		cmd := exec.CommandContext(ctx, binary, "audit-identity-readiness", configPath, signaturePath)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if (err == nil) != wantSuccess {
			t.Fatalf("unexpected audit outcome: %v %s", err, out)
		}
		for _, secret := range []string{string(hash), "readiness-1@example.test", "readiness-4@example.test", "private-readiness-evidence", string(userIDs[0]), "postgres://"} {
			if strings.Contains(string(out), secret) {
				t.Fatal("audit exposed sensitive values")
			}
		}
		var report IdentityReadinessReport
		if err := json.Unmarshal(bytes.SplitN(out, []byte("\n"), 2)[0], &report); err != nil {
			t.Fatalf("invalid aggregate report: %v %s", err, out)
		}
		if report.FullMigrationComplete || report.AuthenticationVerified || report.AuthorizationVerified || report.DeliveryVerified {
			t.Fatal("audit claimed untested readiness")
		}
		if !wantSuccess && (report.Observation != nil || report.Status != "blocked") {
			t.Fatal("failed audit published partial observations")
		}
		if fingerprint(tp) != before {
			t.Fatal("read-only audit changed target records")
		}
		t.Logf("live read-only audit: %s", out)
		return report
	}
	run(false) // No run: must not create the import header.
	if _, err := tp.Exec(ctx, `ALTER TABLE auth.users ADD CONSTRAINT readiness_forced_failure CHECK (normalized_email <> 'readiness-7@example.test')`); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyIdentity(ctx, signReview(t, c), source.URL(), target.URL()); err == nil {
		t.Fatal("expected interrupted import")
	}
	run(false) // A partly committed import cannot become a completed audit.
	if _, err := tp.Exec(ctx, `ALTER TABLE auth.users DROP CONSTRAINT readiness_forced_failure`); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyIdentity(ctx, signReview(t, c), source.URL(), target.URL()); err != nil {
		t.Fatal(err)
	}
	setState := func(index int, status identity.UserStatus, verified bool) {
		t.Helper()
		repo := identity.NewUserRepository(tp)
		u, err := repo.FindByID(ctx, userIDs[index-1])
		if err != nil {
			t.Fatal(err)
		}
		old := u.UpdatedAt
		now := time.Now().UTC()
		u.Status, u.StatusChangedAt, u.UpdatedAt = status, now, now
		if verified {
			u.EmailVerifiedAt = &now
		} else {
			u.EmailVerifiedAt = nil
		}
		if _, err := repo.Update(ctx, u, old); err != nil {
			t.Fatal(err)
		}
	}
	setState(5, identity.UserStatusSuspended, true)
	setState(6, identity.UserStatusDeactivated, true)
	setState(7, identity.UserStatusPending, true)
	want := IdentityReadinessObservation{Principals: 7, Suspended: 1, Deactivated: 1, VerificationRequired: 1, PasswordSetupRequired: 1, PasswordChangeRequired: 1, CredentialPresent: 1, ManualReviewRequired: 1}
	assertObservation := func(report IdentityReadinessReport) {
		t.Helper()
		if report.Status != "audit_completed" || report.Observation == nil || report.Observation.ObservedAt.IsZero() {
			t.Fatal("missing complete observation")
		}
		got := *report.Observation
		got.ObservedAt = time.Time{}
		if got != want {
			t.Fatalf("readiness=%+v want=%+v", got, want)
		}
	}
	assertObservation(run(true))
	assertObservation(run(true))
	recovery, err := identity.NewPostgreSQLRecoveryService(tp, identity.DefaultRecoveryConfig())
	if err != nil {
		t.Fatal(err)
	}
	verification, err := recovery.RequestEmailVerification(ctx, "readiness-1@example.test")
	if err != nil || verification == nil {
		t.Fatal("missing verification")
	}
	if _, err := recovery.VerifyEmail(ctx, verification.Token.Encoded()); err != nil {
		t.Fatal(err)
	}
	setup, err := recovery.RequestPasswordSetup(ctx, "readiness-1@example.test")
	if err != nil || setup == nil {
		t.Fatal("missing setup")
	}
	if _, err := recovery.SetupPassword(ctx, setup.Token.Encoded(), []byte("Readiness new first password 49!")); err != nil {
		t.Fatal(err)
	}
	want.VerificationRequired = 0
	want.CredentialPresent = 2
	assertObservation(run(true))
	reset, err := recovery.RequestPasswordReset(ctx, "readiness-3@example.test")
	if err != nil || reset == nil {
		t.Fatal("missing reset")
	}
	if _, err := recovery.ResetPassword(ctx, reset.Token.Encoded(), []byte("Readiness new reset password 93!")); err != nil {
		t.Fatal(err)
	}
	want.PasswordChangeRequired = 0
	want.CredentialPresent = 3
	assertObservation(run(true))
	if _, err := tp.Exec(ctx, `UPDATE auth.credentials SET status='revoked',revoked_at=now(),updated_at=now() WHERE user_id=$1 AND status='active'`, userIDs[3]); err != nil {
		t.Fatal(err)
	}
	want.PasswordSetupRequired = 2
	want.CredentialPresent = 2
	assertObservation(run(true))
	if _, err := ApplyIdentity(ctx, signReview(t, c), source.URL(), target.URL()); err != nil {
		t.Fatal(err)
	}
	assertObservation(run(true)) // Reimport must not restore old state.
	for _, change := range []func(*IdentityReviewConfig){
		func(c *IdentityReviewConfig) { c.Version, c.BatchSize = 1, 0 }, func(c *IdentityReviewConfig) { c.RunID = uuid.NewString() }, func(c *IdentityReviewConfig) { c.BatchSize = 3 }, func(c *IdentityReviewConfig) { c.Namespace = uuid.NewString() },
	} {
		changed := c
		change(&changed)
		writeReview(changed)
		run(false)
	}
	writeReview(c)
	if _, err := tp.Exec(ctx, `UPDATE public.schema_migrations SET dirty=true`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := tp.Exec(ctx, `UPDATE public.schema_migrations SET dirty=false`); err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Exec(ctx, `DELETE FROM auth.role_permissions WHERE permission_id=(SELECT id FROM auth.permissions WHERE permission_key='identity.legacy_import.apply')`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='identity.legacy_import.apply'`); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, `UPDATE public.users SET email='source-drift@example.test' WHERE id::text='1'`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := sp.Exec(ctx, `UPDATE public.users SET email='readiness-1@example.test' WHERE id::text='1'`); err != nil {
		t.Fatal(err)
	}
	// Removal is a synthetic privileged corruption exercise, never a repair path.
	if _, err := tp.Exec(ctx, `ALTER TABLE shared.legacy_id_mappings DISABLE TRIGGER USER`); err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Exec(ctx, `DELETE FROM shared.legacy_id_mappings WHERE target_id=$1::uuid AND target_entity_type='auth.users'`, userIDs[6]); err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Exec(ctx, `ALTER TABLE shared.legacy_id_mappings ENABLE TRIGGER USER`); err != nil {
		t.Fatal(err)
	}
	run(false)
	after, err := InspectIdentity(ctx, source.URL())
	if err != nil || after != snapshot {
		t.Fatal("audit changed the reviewed source")
	}
}
