package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

func TestIdentityImportCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	c := reviewConfig()
	c.Version, c.BatchSize = 2, 1
	c.SourceDatabase, c.TargetDatabase = source.Name(), target.Name()
	c.SourceRows = 3
	seedActor(t, tp, c.ActorID)
	hash, err := bcrypt.GenerateFromPassword([]byte("Synthetic imported password 53!"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	student := SourcePrincipalRef{Table: "students", ID: uuid.NewString()}
	setup := SourcePrincipalRef{Table: "users", ID: "2"}
	if _, err := sp.Exec(ctx, `INSERT INTO public.cohorts(id,name,status) SELECT '1','Synthetic cohort','active' WHERE NOT EXISTS(SELECT 1 FROM public.cohorts WHERE id::text='1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, `INSERT INTO public.users(id,username,email,password_hash,first_name,last_name,created_at,role,is_first_login)
		VALUES('1','import-primary','shared-import@example.test',$1,'Import','Primary',$2,'admin',false),
		('2','import-setup','setup-import@example.test','unsupported','Import','Setup',NULL,'admin',NULL)`, string(hash), c.CutoverAt.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, `INSERT INTO public.students(id,username,first_name,last_name,email,password_hash,is_first_login,created_at,cohort_id,role,status,reset_token,email_verify_token)
		VALUES($1,'import-student','Import','Student','Shared-Import@Example.test',$2,true,$3,'1','instructor','disqualified','obsolete-reset-token','obsolete-verification-token')`, student.ID, string(hash), c.CutoverAt.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	c.Principals[0].Sources = append(c.Principals[0].Sources, student)
	c.Principals[0].RequirePasswordSetup = false
	c.Principals[0].CredentialSource = &c.Principals[0].Canonical
	c.Principals[0].AddressControl = &AddressControlReview{EvidenceRef: "review-import-1", VerifiedAt: c.CutoverAt}
	c.Principals = append(c.Principals, PrincipalReview{Canonical: setup, Sources: []SourcePrincipalRef{setup}, RequirePasswordSetup: true})
	snapshot, err := InspectIdentity(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	c.SourceSHA256 = snapshot.SHA256
	if _, err := tp.Exec(ctx, `INSERT INTO auth.permissions(permission_key,name) VALUES('identity.admin.invite','Invite administrators') ON CONFLICT DO NOTHING;
		INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='identity.admin.invite'`); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyIdentity(ctx, signReview(t, c), source.URL(), target.URL()); !errors.Is(err, ErrTarget) {
		t.Fatalf("onboarding permission authorized import=%v", err)
	}
	if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='identity.legacy_import.apply'`); err != nil {
		t.Fatal(err)
	}
	old := c
	old.Version, old.BatchSize = 1, 0
	if _, err := ApplyIdentity(ctx, signReview(t, old), source.URL(), target.URL()); !errors.Is(err, ErrConfig) {
		t.Fatalf("old review authorized writes=%v", err)
	}
	directory := t.TempDir()
	binary := filepath.Join(directory, "import-v1")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	configPath, signaturePath := filepath.Join(directory, "review.json"), filepath.Join(directory, "review.sig")
	writeReview := func(c IdentityReviewConfig) {
		t.Helper()
		raw, _ := json.Marshal(c)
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
	env = append(env, "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL="+target.URL(), "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(public))
	run := func(mode string, wantSuccess bool) IdentityReviewReport {
		t.Helper()
		cmd := exec.CommandContext(ctx, binary, mode, configPath, signaturePath)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if (err == nil) != wantSuccess {
			t.Fatalf("%s unexpected outcome: %v %s", mode, err, out)
		}
		for _, secret := range []string{string(hash), "shared-import@example.test", student.ID, "obsolete-reset-token", "obsolete-verification-token"} {
			if strings.Contains(strings.ToLower(string(out)), strings.ToLower(secret)) {
				t.Fatal("import log exposed sensitive values")
			}
		}
		var report IdentityReviewReport
		if err := json.Unmarshal(bytes.SplitN(out, []byte("\n"), 2)[0], &report); err != nil {
			t.Fatalf("report: %v %s", err, out)
		}
		t.Logf("live %s: %s", mode, out)
		return report
	}
	counts := func(users, credentials, mappings, receipts, batches, complete int) {
		t.Helper()
		var a, b, d, e, f, g int
		if err := tp.QueryRow(ctx, `SELECT (SELECT count(*)-1 FROM auth.users),(SELECT count(*) FROM auth.credentials),
		(SELECT count(*) FROM shared.legacy_id_mappings),(SELECT count(*) FROM auth.legacy_import_receipts),
		(SELECT count(*) FROM shared.import_checkpoints),(SELECT count(*) FROM shared.import_completions)`).Scan(&a, &b, &d, &e, &f, &g); err != nil {
			t.Fatal(err)
		}
		if a != users || b != credentials || d != mappings || e != receipts || f != batches || g != complete {
			t.Fatalf("counts=%d/%d/%d/%d/%d/%d", a, b, d, e, f, g)
		}
	}
	run("validate-identity", true)
	counts(0, 0, 0, 0, 0, 0)
	if _, err := tp.Exec(ctx, `ALTER TABLE auth.users ADD CONSTRAINT force_import_failure CHECK (normalized_email <> 'setup-import@example.test')`); err != nil {
		t.Fatal(err)
	}
	// A later failure inside one batch also rolls back its earlier principal,
	// selected credential, all aliases and receipt, not just the failing row.
	atomic := c
	atomic.RunID, atomic.BatchSize = uuid.NewString(), 2
	writeReview(atomic)
	rolledBack := run("apply-identity", false)
	if rolledBack.Imported != 0 || rolledBack.Processed != 0 || rolledBack.CommittedBatches != 0 || rolledBack.Status != "interrupted" {
		t.Fatalf("rollback report=%+v", rolledBack)
	}
	counts(0, 0, 0, 0, 0, 0)
	writeReview(c)
	failed := run("apply-identity", false)
	if failed.Imported != 1 || failed.Status != "interrupted" || failed.Processed != 1 || failed.CommittedBatches != 1 {
		t.Fatalf("partial report=%+v", failed)
	}
	counts(1, 1, 3, 1, 1, 0)
	changed := c
	changed.BatchSize = 2
	if _, err := ApplyIdentity(ctx, signReview(t, changed), source.URL(), target.URL()); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed intent reused run=%v", err)
	}
	if _, err := tp.Exec(ctx, `ALTER TABLE auth.users DROP CONSTRAINT force_import_failure`); err != nil {
		t.Fatal(err)
	}
	c.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	writeReview(c)
	resumed := run("apply-identity", true)
	if resumed.Imported != 1 || resumed.Resumed != 1 || resumed.Processed != 2 || resumed.CommittedBatches != 2 {
		t.Fatalf("resume=%+v", resumed)
	}
	counts(2, 1, 4, 2, 2, 1)
	finished := run("apply-identity", true)
	if finished.Resumed != 2 || finished.Imported != 0 {
		t.Fatalf("completed rerun=%+v", finished)
	}
	counts(2, 1, 4, 2, 2, 1)
	run("validate-identity", true)
	newRun := c
	newRun.RunID = uuid.NewString()
	writeReview(newRun)
	replayed := run("apply-identity", true)
	if replayed.Replayed != 2 || replayed.Imported != 0 {
		t.Fatalf("new-run replay=%+v", replayed)
	}
	counts(2, 1, 4, 2, 4, 2)
	var roles, events, sessions int
	var pending, algorithm string
	if err := tp.QueryRow(ctx, `SELECT (SELECT count(*)-1 FROM auth.role_assignments),(SELECT count(*) FROM shared.outbox_events),
		(SELECT count(*) FROM auth.sessions),(SELECT status FROM auth.users WHERE normalized_email='setup-import@example.test'),
		(SELECT password_algorithm FROM auth.credentials LIMIT 1)`).Scan(&roles, &events, &sessions, &pending, &algorithm); err != nil || roles != 0 || events != 0 || sessions != 0 || pending != "pending" || algorithm != "bcrypt" {
		t.Fatalf("unexpected imported state: %d/%d/%d/%s/%s %v", roles, events, sessions, pending, algorithm, err)
	}
	// The same session lock excludes another Identity importer; no authority
	// is inferred from a fresh run ID or a previously successful signed plan.
	acquired, err := tp.WithAdvisoryLock(ctx, 730003, 2, func(*database.LockedSession) error {
		if _, err := ApplyIdentity(ctx, signReview(t, c), source.URL(), target.URL()); !errors.Is(err, ErrBusy) {
			t.Fatalf("concurrent import=%v", err)
		}
		return nil
	})
	if err != nil || !acquired {
		t.Fatal("lock guard failed")
	}
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='suspended' WHERE id=$1::uuid`, c.ActorID); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyIdentity(ctx, signReview(t, c), source.URL(), target.URL()); !errors.Is(err, ErrTarget) {
		t.Fatalf("suspended reviewer replay=%v", err)
	}
	after, err := InspectIdentity(ctx, source.URL())
	if err != nil || after != snapshot {
		t.Fatal("import modified source")
	}
}
