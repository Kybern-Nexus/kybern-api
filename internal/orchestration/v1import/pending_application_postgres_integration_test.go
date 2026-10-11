package v1import

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/google/uuid"
)

// Runs after the existing real Identity/catalogue/paid-import CLI journey.
// Source remains read-only to the executable. Only isolated test DBs change.
func testPendingApplicationCLI(t *testing.T, v VerifiedFinancialWriteIntent, binary string, env []string, key ed25519.PrivateKey, source, target *database.Pool) {
	t.Helper()
	ctx := t.Context()
	c := pendingReviewFixture()
	c.Config = v.config.Config
	c.Scope = PendingApplicationScope
	c.Version = 1
	c.BatchSize = 0
	c.RunID = uuid.NewString()
	c.ReviewedAt = time.Now().Add(-time.Microsecond)
	at := c.CutoverAt.Add(-24 * time.Hour).UTC().Truncate(time.Microsecond)
	execSQL := func(pool *database.Pool, q string, args ...any) {
		t.Helper()
		if _, e := pool.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	users := []string{uuid.NewString(), uuid.NewString()}
	sourceIDs := []string{"101", "102"}
	emails := []string{"private-draft@example.test", "private-expired@example.test"}
	for i := range users {
		execSQL(source, `INSERT INTO public.users(id,username,email,password_hash,first_name,last_name,created_at) VALUES($1::text::integer,$4,$2,'','Private','Applicant',$3)`, sourceIDs[i], emails[i], at, "pending-"+sourceIDs[i])
		if err := target.WithinTransaction(ctx, func(tx database.Transaction) error {
			u, e := identity.NewUser(identity.UserID(users[i]), emails[i], at)
			if e != nil {
				return e
			}
			if replay, e := identity.ImportLegacyPrincipal(ctx, tx, identity.LegacyPrincipal{User: u}); e != nil || replay {
				return ErrConflict
			}
			_, e = migration.NewLegacyIDRepository(tx).Resolve(ctx, migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: "users", SourceID: sourceIDs[i], TargetEntity: "auth.users"}, TargetID: users[i], Method: migration.LegacyIDMappingGenerated, CreatedByRunID: uuid.NewString()})
			return e
		}); err != nil {
			t.Fatal(err)
		}
	}
	draft, expired, held := uuid.NewString(), uuid.NewString(), uuid.NewString()
	execSQL(source, `INSERT INTO public.waitlist(id,name,email,whatsapp_number,joined_at,deposit_paid,total_amount_paid) VALUES($1,'Private Draft',$2,'1234567890',$3,false,0)`, draft, emails[0], at)
	execSQL(source, `INSERT INTO public.cohort_applications(id,first_name,last_name,email,phone,role,goal,reference,payment_status,created_at,experience_level,has_laptop) VALUES($1,'Private','Expired',$2,'1234567890','Engineer','Private goal','pending-test-reference','Pending',$3,'beginner',true),($4,'Private','Held','private-paid@example.test','1234567890','Engineer','Private goal','held-paid-reference','Paid',$3,'beginner',true)`, expired, emails[1], at, held)
	d := v.enrollment.config.Students[0]
	c.Decisions = []PendingApplicationDecision{
		{SourceTable: "waitlist", SourceID: draft, Disposition: "import", SourceCohortID: "1", CohortID: d.CohortID, CourseID: d.CourseID, UserID: users[0], FirstName: "Private", LastName: "Draft"},
		{SourceTable: "cohort_applications", SourceID: expired, Disposition: "import", SourceCohortID: "1", CohortID: d.CohortID, CourseID: d.CourseID, UserID: users[1]},
		{SourceTable: "cohort_applications", SourceID: held, Disposition: "hold", HoldReason: "paid_or_ambiguous"},
	}
	var sourceURL string
	for _, e := range env {
		if strings.HasPrefix(e, "KYBERN_V1_DATABASE_URL=") {
			sourceURL = strings.TrimPrefix(e, "KYBERN_V1_DATABASE_URL=")
		}
	}
	snapshot, e := InspectPendingApplications(ctx, sourceURL)
	if e != nil {
		t.Fatal(e)
	}
	c.SourceRows = snapshot.Rows
	c.SourceSHA256 = snapshot.SHA256
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "pending.json"), filepath.Join(dir, "pending.sig")}
	sign := func() {
		t.Helper()
		raw, _ := json.Marshal(c)
		for i, b := range [][]byte{raw, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, raw)))} {
			if e := os.WriteFile(paths[i], b, 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	sign()
	fingerprint := func(pool *database.Pool, query string) string {
		t.Helper()
		var s string
		if e := pool.QueryRow(ctx, query).Scan(&s); e != nil {
			t.Fatal(e)
		}
		return s
	}
	allTarget := `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (
	SELECT row_to_json(r)::text v FROM shared.import_runs r UNION ALL SELECT row_to_json(r)::text FROM shared.import_checkpoints r UNION ALL SELECT row_to_json(r)::text FROM shared.import_completions r UNION ALL SELECT row_to_json(r)::text FROM shared.legacy_id_mappings r UNION ALL SELECT row_to_json(r)::text FROM academy.applications r UNION ALL SELECT row_to_json(r)::text FROM academy.application_profiles r) s`
	silentTarget := `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (
	SELECT row_to_json(r)::text v FROM auth.users r UNION ALL SELECT row_to_json(r)::text FROM auth.credentials r UNION ALL SELECT row_to_json(r)::text FROM auth.role_assignments r UNION ALL SELECT row_to_json(r)::text FROM shared.outbox_events r UNION ALL SELECT row_to_json(r)::text FROM academy.enrollments r UNION ALL SELECT row_to_json(r)::text FROM academy.seat_reservations r UNION ALL SELECT row_to_json(r)::text FROM billing.payments r UNION ALL SELECT row_to_json(r)::text FROM billing.transactions r UNION ALL SELECT row_to_json(r)::text FROM billing.receipts r UNION ALL SELECT row_to_json(r)::text FROM billing.installment_plans r) s`
	sourceFingerprint := `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(r)::text v FROM public.waitlist r UNION ALL SELECT row_to_json(r)::text FROM public.cohort_applications r UNION ALL SELECT row_to_json(r)::text FROM public.users r) s`
	run := func(mode string, success, writes bool) PendingApplicationReport {
		t.Helper()
		before, silent, sb := fingerprint(target, allTarget), fingerprint(target, silentTarget), fingerprint(source, sourceFingerprint)
		args := append([]string{mode}, paths...)
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Env = env
		var out, diagnostics bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diagnostics
		err := cmd.Run()
		if (err == nil) != success {
			t.Fatalf("pending CLI %s expected=%t err=%v %s", mode, success, err, diagnostics.String())
		}
		if !writes && before != fingerprint(target, allTarget) {
			t.Fatal("failed/replayed pending import mutated target")
		}
		if silent != fingerprint(target, silentTarget) || sb != fingerprint(source, sourceFingerprint) {
			t.Fatal("pending import mutated identity/access/billing/enrollment/source")
		}
		for _, private := range append(emails, users...) {
			if strings.Contains(out.String()+diagnostics.String(), private) {
				t.Fatal("CLI disclosed PII")
			}
		}
		var r PendingApplicationReport
		if success && (json.Unmarshal(out.Bytes(), &r) != nil || r.TargetWritten != writes || r.FullMigrationComplete || r.NotificationsSent) {
			t.Fatal("pending report overclaimed", out.String())
		}
		return r
	}
	run("apply-pending-applications", false, false)
	grant := func() {
		execSQL(target, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key=$1 ON CONFLICT DO NOTHING`, PermissionApplyPendingApplications)
	}
	grant()
	r := run("validate-pending-applications", true, false)
	if r.Drafts != 1 || r.Expired != 1 || r.Held != 1 {
		t.Fatal("preflight counts")
	}
	// A late second profile failure must roll back first graph, maps and journal.
	execSQL(target, `ALTER TABLE academy.application_profiles ADD CONSTRAINT test_pending_profile CHECK(last_name<>'Expired')`)
	run("apply-pending-applications", false, false)
	execSQL(target, `ALTER TABLE academy.application_profiles DROP CONSTRAINT test_pending_profile`)
	// A reviewed paid row cannot be made importable merely by signing it.
	original := c.Decisions[2]
	c.Decisions[2] = PendingApplicationDecision{SourceTable: "cohort_applications", SourceID: held, Disposition: "import", SourceCohortID: "1", CohortID: d.CohortID, CourseID: d.CourseID, UserID: uuid.NewString()}
	sign()
	run("apply-pending-applications", false, false)
	c.Decisions[2] = original
	sign()
	execSQL(source, `UPDATE public.cohort_applications SET goal='Changed source' WHERE id=$1`, expired)
	run("apply-pending-applications", false, false)
	execSQL(source, `UPDATE public.cohort_applications SET goal='Private goal' WHERE id=$1`, expired)
	// Two actual processes compete for the same stage. A busy process can be
	// retried, but the pair must produce exactly one atomic initial import.
	type result struct {
		report PendingApplicationReport
		err    error
		output string
	}
	results := make(chan result, 2)
	silentBefore, sourceBefore := fingerprint(target, silentTarget), fingerprint(source, sourceFingerprint)
	for range 2 {
		go func() {
			cmd := exec.CommandContext(ctx, binary, append([]string{"apply-pending-applications"}, paths...)...)
			cmd.Env = env
			output, err := cmd.CombinedOutput()
			var r PendingApplicationReport
			if err == nil {
				err = json.Unmarshal(output, &r)
			}
			results <- result{r, err, string(output)}
		}()
	}
	var imported int64
	for range 2 {
		x := <-results
		if x.err != nil {
			if strings.TrimSpace(x.output) != ErrBusy.Error() {
				t.Fatal("concurrent pending CLI", x.err, x.output)
			}
			continue
		}
		if x.report.Held != 1 || x.report.Drafts != 1 || x.report.Expired != 1 || x.report.FullMigrationComplete || x.report.NotificationsSent {
			t.Fatal("concurrent counts")
		}
		imported += x.report.Imported
	}
	if imported != 2 || silentBefore != fingerprint(target, silentTarget) || sourceBefore != fingerprint(source, sourceFingerprint) {
		t.Fatal("concurrent writer duplicated or mutated unrelated state")
	}
	r = run("apply-pending-applications", true, false)
	if r.Replayed != 2 || r.Imported != 0 {
		t.Fatal("replay duplicated")
	}
	var updated time.Time
	var verified bool
	if e := target.QueryRow(ctx, `SELECT a.updated_at,u.email_verified_at IS NOT NULL FROM academy.applications a JOIN auth.users u ON a.applicant_user_id=u.id WHERE a.id=$1::uuid`, financialEntityID(c.Config, "unpaid-application", "waitlist", draft)).Scan(&updated, &verified); e != nil || !updated.Equal(at) || verified {
		t.Fatal("draft refreshed or account verified", e)
	}
	execSQL(target, `DELETE FROM auth.role_permissions rp USING auth.permissions p WHERE rp.permission_id=p.id AND p.permission_key=$1`, PermissionApplyPendingApplications)
	run("apply-pending-applications", false, false)
	grant()
	// Account lifecycle changes after import survive replay without reactivation.
	execSQL(target, `UPDATE auth.users SET status='suspended' WHERE id=$1::uuid`, users[0])
	run("apply-pending-applications", true, false)
	execSQL(target, `UPDATE academy.application_profiles SET learning_goal='Live edit' WHERE application_id=$1::uuid`, financialEntityID(c.Config, "unpaid-application", "cohort_applications", expired))
	run("apply-pending-applications", false, false)
	t.Log("compiled pending CLI: preflight, late rollback, paid exclusion, source drift, apply, replay, authority revocation, suspended account and live-profile drift passed")
}
