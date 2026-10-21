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
func testPendingApplicationCLI(t *testing.T, v VerifiedFinancialWriteIntent, binary string, env []string, key ed25519.PrivateKey, source, target *database.Pool, expiryMode bool) {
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
	var sourceURL, targetURL string
	for _, e := range env {
		if strings.HasPrefix(e, "KYBERN_V1_DATABASE_URL=") {
			sourceURL = strings.TrimPrefix(e, "KYBERN_V1_DATABASE_URL=")
		}
		if strings.HasPrefix(e, "KYBERN_IMPORT_DATABASE_URL=") {
			targetURL = strings.TrimPrefix(e, "KYBERN_IMPORT_DATABASE_URL=")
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
	if expiryMode {
		// Renew before the first committed write, so the immutable journal is
		// bound to the actual short-lived signed review consumed by reporting.
		c.ExpiresAt = time.Now().UTC().Add(8 * time.Second)
		sign()
	}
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
	if expiryMode {
		testPendingReconciliationExpiryCLI(t, binary, append([]string{"reconcile-pending-applications"}, paths...), env, c.ExpiresAt, target,
			func() string { return fingerprint(source, sourceFingerprint) },
			func() string { return fingerprint(target, allTarget) },
			func() string { return fingerprint(target, silentTarget) }, append(emails, users...))
		return
	}
	rawReview, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal("read signed pending review", err)
	}
	encodedSignature, err := os.ReadFile(paths[1])
	if err != nil {
		t.Fatal("read pending signature", err)
	}
	signature, err := base64.StdEncoding.DecodeString(string(encodedSignature))
	if err != nil {
		t.Fatal("decode pending signature", err)
	}
	verifiedReview, err := VerifyPendingApplications(rawReview, signature, key.Public().(ed25519.PublicKey), time.Now())
	if err != nil {
		t.Fatal("verify pending review for reconciliation", err)
	}
	beforeReconcile := fingerprint(target, allTarget)
	reconciled, err := ReconcilePendingApplications(ctx, verifiedReview, sourceURL, targetURL)
	if err != nil || !reconciled.ImportRunVerified || !reconciled.ImportCompleted || !reconciled.SourceSnapshotVerified || reconciled.Decisions != 3 || reconciled.ImportedDecisions != 2 || reconciled.HeldDecisions != 1 || reconciled.ApplicationSourceRows != 2 || reconciled.ImportedApplications != 1 || reconciled.HeldApplications != 1 || reconciled.WaitlistSourceRows != 1 || reconciled.ImportedWaitlistRows != 1 || reconciled.HeldWaitlistRows != 0 || reconciled.ApplicationMappingRows != 4 || !reconciled.ApplicationMappingsMatch || reconciled.ApplicationsCompared != 2 || reconciled.MatchingApplications != 2 || !reconciled.TargetCompared || reconciled.TargetWritten || reconciled.FullMigrationComplete {
		t.Fatal("pending reconciliation failed exact target coverage", reconciled, err)
	}
	if beforeReconcile != fingerprint(target, allTarget) {
		t.Fatal("pending reconciliation mutated target")
	}
	command := exec.CommandContext(ctx, binary, append([]string{"reconcile-pending-applications"}, paths...)...)
	command.Env = env
	var reconcileOutput, reconcileDiagnostics bytes.Buffer
	command.Stdout, command.Stderr = &reconcileOutput, &reconcileDiagnostics
	if err := command.Run(); err != nil {
		t.Fatal("compiled reconciliation CLI failed", err, reconcileDiagnostics.String())
	}
	var cliReport PendingApplicationReconciliationReport
	if json.Unmarshal(reconcileOutput.Bytes(), &cliReport) != nil || cliReport != reconciled || beforeReconcile != fingerprint(target, allTarget) {
		t.Fatal("compiled reconciliation CLI report or read-only guarantee mismatch", reconcileOutput.String())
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
	afterLiveEdit := fingerprint(target, allTarget)
	if _, err := ReconcilePendingApplications(ctx, verifiedReview, sourceURL, targetURL); err == nil || afterLiveEdit != fingerprint(target, allTarget) {
		t.Fatal("reconciliation must fail closed on target graph drift without repairing it")
	}
	run("apply-pending-applications", false, false)
	extraMapping := migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: "waitlist", SourceID: "999999", TargetEntity: "academy.applications"}, TargetID: uuid.NewString(), Method: migration.LegacyIDMappingSynthetic, CreatedByRunID: c.RunID}
	if err := target.WithinTransaction(ctx, func(tx database.Transaction) error {
		_, err := migration.NewLegacyIDRepository(tx).Resolve(ctx, extraMapping)
		return err
	}); err != nil {
		t.Fatal("insert extra migration mapping fixture", err)
	}
	afterExtraMapping := fingerprint(target, allTarget)
	if _, err := ReconcilePendingApplications(ctx, verifiedReview, sourceURL, targetURL); err == nil || afterExtraMapping != fingerprint(target, allTarget) {
		t.Fatal("reconciliation must reject extra run mappings without modifying target")
	}
	t.Log("compiled pending CLI: preflight, late rollback, paid exclusion, source drift, apply, replay, authority revocation, suspended account and live-profile drift passed")

	// Application-only subjects are provisioned in a separate, signed Identity
	// stage first. Two unpaid source rows sharing an address are explicitly
	// grouped as one pending/no-credential user with immutable aliases.
	waitID, appID := uuid.NewString(), uuid.NewString()
	newEmail := "private-applicant-only@example.test"
	execSQL(source, `INSERT INTO public.waitlist(id,name,email,whatsapp_number,joined_at,deposit_paid,total_amount_paid) VALUES($1,'Private New Applicant',$2,'1234567890',$3,false,0)`, waitID, newEmail, at)
	execSQL(source, `INSERT INTO public.cohort_applications(id,first_name,last_name,email,phone,role,goal,reference,payment_status,created_at,experience_level,has_laptop) VALUES($1,'Private','New Applicant',$2,'1234567890','Engineer','Private goal','applicant-only-reference','Pending',$3,'beginner',true)`, appID, newEmail, at)
	identitySnapshot, err := InspectPendingApplications(ctx, sourceURL)
	if err != nil {
		t.Fatal("inspect applicant identities", err)
	}
	appConfig := ApplicantIdentityReview{Config: c.Config, TargetSchemaVersion: AcademyApplyTargetVersion, ReviewedAt: time.Now().UTC().Truncate(time.Microsecond)}
	appConfig.Scope, appConfig.RunID, appConfig.SourceRows, appConfig.SourceSHA256 = ApplicantIdentityScope, uuid.NewString(), identitySnapshot.Rows, identitySnapshot.SHA256
	appConfig.BatchSize = 0
	appConfig.ReviewedAt = time.Now().UTC().Truncate(time.Microsecond)
	refWait, refApp := ApplicantSourceRef{Table: "waitlist", ID: waitID}, ApplicantSourceRef{Table: "cohort_applications", ID: appID}
	appConfig.Groups = []ApplicantIdentityGroup{
		{Disposition: "hold", Sources: []ApplicantSourceRef{{Table: "waitlist", ID: draft}, {Table: "cohort_applications", ID: expired}}, EvidenceRef: "evidence/applicant-review.csv-existing", HoldReason: "existing_identity"},
		{Disposition: "hold", Sources: []ApplicantSourceRef{{Table: "cohort_applications", ID: held}}, EvidenceRef: "evidence/applicant-review.csv-paid", HoldReason: "paid_or_ambiguous"},
		{Disposition: "create_pending", Canonical: &refApp, Sources: []ApplicantSourceRef{refWait, refApp}, EvidenceRef: "evidence/applicant-review.csv-new-group"},
	}
	appPaths := []string{filepath.Join(dir, "applicant-identities.json"), filepath.Join(dir, "applicant-identities.sig")}
	signApplicant := func() {
		t.Helper()
		raw, e := json.Marshal(appConfig)
		if e != nil {
			t.Fatal(e)
		}
		for i, b := range [][]byte{raw, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, raw)))} {
			if e := os.WriteFile(appPaths[i], b, 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	signApplicant()
	appRun := func(mode string, success bool) ApplicantIdentityReport {
		t.Helper()
		cmd := exec.CommandContext(ctx, binary, append([]string{mode}, appPaths...)...)
		cmd.Env = env
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if (err == nil) != success {
			t.Fatalf("applicant identity CLI %s expected=%t err=%v %s", mode, success, err, stderr.String())
		}
		for _, secret := range []string{newEmail, waitID, appID} {
			if strings.Contains(stdout.String()+stderr.String(), secret) {
				t.Fatal("applicant identity CLI disclosed PII")
			}
		}
		var report ApplicantIdentityReport
		if success && json.Unmarshal(stdout.Bytes(), &report) != nil {
			t.Fatal("invalid applicant report", stdout.String())
		}
		return report
	}
	appGrant := func(permission string, enabled bool) {
		t.Helper()
		q := `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key=$1 ON CONFLICT DO NOTHING`
		if !enabled {
			q = `DELETE FROM auth.role_permissions rp USING auth.roles r,auth.permissions p WHERE rp.role_id=r.id AND rp.permission_id=p.id AND r.role_key='migration.reviewer' AND p.permission_key=$1`
		}
		execSQL(target, q, permission)
	}
	appGrant(PermissionApplyApplicantIdentities, true)
	appGrant(identity.PermissionImportLegacyPrincipals, false)
	appRun("validate-applicant-identities", false)
	appGrant(identity.PermissionImportLegacyPrincipals, true)
	if r := appRun("validate-applicant-identities", true); r.Candidates != 1 || r.Held != 3 || r.TargetWritten || r.NotificationsSent {
		t.Fatal("applicant identity preflight", r)
	}
	// A DB-level late insert failure proves user, aliases and journal are atomic.
	execSQL(target, `ALTER TABLE auth.users ADD CONSTRAINT test_applicant_identity CHECK(normalized_email <> 'private-applicant-only@example.test')`)
	appRun("apply-applicant-identities", false)
	execSQL(target, `ALTER TABLE auth.users DROP CONSTRAINT test_applicant_identity`)
	if r := appRun("apply-applicant-identities", true); r.Created != 1 || r.Mappings != 2 || r.Held != 3 || !r.TargetWritten || r.NotificationsSent || r.FullMigrationComplete {
		t.Fatal("applicant identity apply", r)
	}
	var userID string
	var emailVerified, hasCredential, hasRole bool
	if err := target.QueryRow(ctx, `SELECT u.id::text,u.email_verified_at IS NOT NULL,EXISTS(SELECT 1 FROM auth.credentials c WHERE c.user_id=u.id),EXISTS(SELECT 1 FROM auth.role_assignments a WHERE a.user_id=u.id) FROM auth.users u WHERE normalized_email=$1`, newEmail).Scan(&userID, &emailVerified, &hasCredential, &hasRole); err != nil || emailVerified || hasCredential || hasRole {
		t.Fatal("applicant account not pending/passwordless/unprivileged", err)
	}
	for _, ref := range []ApplicantSourceRef{refWait, refApp} {
		m, err := migration.NewLegacyIDRepository(target).Lookup(ctx, migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: ref.Table, SourceID: ref.ID, TargetEntity: "auth.users"})
		if err != nil || m.TargetID != userID || m.CreatedByRunID != appConfig.RunID {
			t.Fatal("applicant alias missing", ref, err)
		}
	}
	if r := appRun("apply-applicant-identities", true); r.Replayed != 1 || r.TargetWritten {
		t.Fatal("applicant replay duplicated account", r)
	}
	// The pending application stage may now consume only the reviewed source
	// application; the corresponding waitlist row remains an explicit duplicate
	// hold. This proves the two separately authorized stages compose by durable
	// provenance rather than by matching email alone.
	var newUserID string
	if err := target.QueryRow(ctx, `SELECT id::text FROM auth.users WHERE normalized_email=$1`, newEmail).Scan(&newUserID); err != nil {
		t.Fatal("lookup newly provisioned applicant", err)
	}
	newSnapshot, err := InspectPendingApplications(ctx, sourceURL)
	if err != nil {
		t.Fatal("inspect composed pending application snapshot", err)
	}
	c.RunID = uuid.NewString()
	c.SourceRows, c.SourceSHA256 = newSnapshot.Rows, newSnapshot.SHA256
	c.ReviewedAt = time.Now().UTC().Truncate(time.Microsecond)
	c.Decisions = []PendingApplicationDecision{
		{SourceTable: "waitlist", SourceID: draft, Disposition: "hold", HoldReason: "duplicate"},
		{SourceTable: "cohort_applications", SourceID: expired, Disposition: "hold", HoldReason: "duplicate"},
		{SourceTable: "cohort_applications", SourceID: held, Disposition: "hold", HoldReason: "paid_or_ambiguous"},
		{SourceTable: "waitlist", SourceID: waitID, Disposition: "hold", HoldReason: "duplicate"},
		{SourceTable: "cohort_applications", SourceID: appID, Disposition: "import", SourceCohortID: "1", CohortID: d.CohortID, CourseID: d.CourseID, UserID: newUserID},
	}
	sign()
	if r := run("validate-pending-applications", true, false); r.Expired != 1 || r.Held != 4 {
		t.Fatal("new applicant application preflight", r)
	}
	if r := run("apply-pending-applications", true, true); r.Expired != 1 || r.Imported != 1 || r.Held != 4 {
		t.Fatal("new applicant application apply", r)
	}
	var newStatus string
	if err := target.QueryRow(ctx, `SELECT status FROM auth.users WHERE id=$1::uuid`, newUserID).Scan(&newStatus); err != nil || newStatus != "pending" {
		t.Fatal("new applicant account missing after application import", newStatus, err)
	}
	execSQL(target, `UPDATE auth.users SET status='suspended' WHERE id=$1::uuid`, newUserID)
	if r := appRun("apply-applicant-identities", true); r.Replayed != 1 || r.TargetWritten {
		t.Fatal("applicant replay overwrote later account lifecycle", r)
	}
	var currentStatus string
	if err := target.QueryRow(ctx, `SELECT status FROM auth.users WHERE id=$1::uuid`, newUserID).Scan(&currentStatus); err != nil || currentStatus != "suspended" {
		t.Fatal("later suspension was not preserved", currentStatus, err)
	}
	appGrant(PermissionApplyApplicantIdentities, false)
	appRun("apply-applicant-identities", false)
	t.Log("compiled applicant Identity CLI: dual authority, read-only validation, atomic rollback, pending/passwordless/no-role user, canonical+alias mappings, replay, and pending-application composition passed")
}
