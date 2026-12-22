package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/httpapi"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

// Accept only the verified fictional PR #246 artifact. Rehearsal keys and all
// signed documents are temporary; neither production reviews nor AWS are used.
func TestOfflineRehearsalSnapshotAgainstPostgreSQL(t *testing.T) {
	dump := os.Getenv("KYBERN_TEST_SYNTHETIC_REHEARSAL_DUMP")
	if dump == "" {
		t.Skip("set KYBERN_TEST_SYNTHETIC_REHEARSAL_DUMP to the verified PR #246 artifact")
	}
	admin, err := url.Parse(os.Getenv(integration.DatabaseURLEnv))
	if err != nil || (admin.Scheme != "postgres" && admin.Scheme != "postgresql") ||
		(admin.Hostname() != "localhost" && admin.Hostname() != "127.0.0.1" && admin.Hostname() != "::1") ||
		admin.Path != "/postgres" || admin.RawQuery != "sslmode=disable" {
		t.Fatal("fixture rehearsal requires the local disposable PostgreSQL service with /postgres?sslmode=disable")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hash := func(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }
	f, err := os.Open(dump)
	must(err)
	defer f.Close()
	dir := privateArchiveDir(t)
	dumpBytes, err := io.ReadAll(io.LimitReader(f, 1024*1024))
	must(err)
	if hash(dumpBytes) != "f8af50cdbcc558bb309808d5fadeb727fb80512a28faef80e2611dff1dfdc312" {
		t.Fatal("unexpected synthetic source fingerprint")
	}
	fixture := filepath.Join(dir, "source.dump")
	must(os.WriteFile(fixture, dumpBytes, 0600))
	source := integration.NewPostgreSQL(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	if out, err := exec.CommandContext(ctx, "pg_restore", "--exit-on-error", "--single-transaction", "--no-owner", "--no-acl", "--dbname", source.URL(), fixture).CombinedOutput(); err != nil {
		t.Fatalf("restore fictional source: %v %s", err, out)
	}
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	srcURL, dstURL := source.URL()+"&default_transaction_read_only=on", target.URL()
	runSQL := func(pool *database.Pool, q string, args ...any) {
		t.Helper()
		_, err := pool.Exec(ctx, q, args...)
		must(err)
	}
	scalar := func(pool *database.Pool, q string, args ...any) string {
		t.Helper()
		var s string
		must(pool.QueryRow(ctx, q, args...).Scan(&s))
		return s
	}
	date := func(day int) time.Time { return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC) }
	cutoff := date(32)
	const student = "10000000-0000-4000-8000-000000000001"
	const submission = "10000000-0000-4000-8000-000000000002"
	const slug = "rehearsal-fictional-alumni"
	// Augment only the disposable restored copy, before taking source digests.
	runSQL(sp, `UPDATE public.capstone_projects SET status='approved',repo_url='https://repo.example.test/synthetic-capstone' WHERE student_id=$1::uuid`, student)
	runSQL(sp, `INSERT INTO public.alumni_profiles(id,student_id,slug,cohort_name,created_at)
		VALUES(1,$1::uuid,$2,'Synthetic Cohort',$3)`, student, slug, date(16))
	sourceFP := func() string {
		return scalar(sp, `SELECT encode(sha256(convert_to(string_agg(v,E'\n' ORDER BY v),'UTF8')),'hex') FROM (
		SELECT row_to_json(x)::text v FROM public.students x UNION ALL SELECT row_to_json(x)::text FROM public.users x
		UNION ALL SELECT row_to_json(x)::text FROM public.cohorts x UNION ALL SELECT row_to_json(x)::text FROM public.cohort_weeks x
		UNION ALL SELECT row_to_json(x)::text FROM public.assignments x UNION ALL SELECT row_to_json(x)::text FROM public.student_billing x
		UNION ALL SELECT row_to_json(x)::text FROM public.payment_history x UNION ALL SELECT row_to_json(x)::text FROM public.capstone_projects x
		UNION ALL SELECT row_to_json(x)::text FROM public.alumni_profiles x UNION ALL SELECT row_to_json(x)::text FROM public.class_sessions x
		UNION ALL SELECT row_to_json(x)::text FROM public.session_attendance x) a`)
	}
	before := sourceFP()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	now := time.Now().UTC()
	base := validConfig()
	base.ActorID, base.Namespace = uuid.NewString(), uuid.NewString()
	base.SourceDatabase, base.TargetDatabase = source.Name(), target.Name()
	base.CutoverAt, base.ExpiresAt = cutoff, now.Add(time.Hour)
	seedActor(t, tp, base.ActorID)
	runSQL(tp, `INSERT INTO auth.role_permissions(role_id,permission_id)
	SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer'
	AND p.permission_key IN ('identity.legacy_import.apply','academy.cohort.administer','academy.course.administer',
	'academy.curriculum.review','academy.legacy_approval.record','academy.enrollment.administer','billing.payment.record',
	'academy.legacy_learning.apply','academy.assignment.manage','academy.graduation.manage','academy.session.manage') ON CONFLICT DO NOTHING`)
	runSQL(tp, `INSERT INTO auth.role_permissions(role_id,permission_id)
	SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key=$1`, PermissionApplyAcademyImport)
	binary := filepath.Join(dir, "import-v1")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); err != nil {
		t.Fatalf("build importer: %v %s", err, out)
	}
	env := []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "KYBERN_IMPORT_") && !strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") && !strings.HasPrefix(v, "AWS_") {
			env = append(env, v)
		}
	}
	env = append(env, "KYBERN_V1_DATABASE_URL="+srcURL, "KYBERN_IMPORT_DATABASE_URL="+dstURL, "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(pub))
	write := func(name string, v any) (string, []byte) {
		t.Helper()
		raw, err := json.Marshal(v)
		must(err)
		path := filepath.Join(dir, name+".json")
		must(os.WriteFile(path, raw, 0600))
		return path, raw
	}
	sign := func(name string, v any) ([]string, string) {
		t.Helper()
		path, raw := write(name, v)
		sig := filepath.Join(dir, name+".sig")
		must(os.WriteFile(sig, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))), 0600))
		return []string{path, sig}, hash(raw)
	}
	cli := func(command string, out any, paths ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, binary, append([]string{command}, paths...)...)
		cmd.Env = env
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", command, err, data)
		}
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s report: %v", command, err)
		}
	}
	config := func(scope string, version int, snap Snapshot) Config {
		c := base
		c.Scope, c.Version, c.RunID, c.SourceRows, c.SourceSHA256 = scope, version, uuid.NewString(), snap.Rows, snap.SHA256
		return c
	}
	id, err := InspectIdentity(ctx, srcURL)
	must(err)
	instructor := SourcePrincipalRef{Table: "users", ID: "1"}
	learner := SourcePrincipalRef{Table: "students", ID: student}
	idReview := IdentityReviewConfig{Config: config(IdentityScope, 2, id.Snapshot), Principals: []PrincipalReview{
		{Canonical: instructor, Sources: []SourcePrincipalRef{instructor}, RequirePasswordSetup: true, AddressControl: &AddressControlReview{EvidenceRef: "fixture/non-routable-instructor", VerifiedAt: date(1)}},
		{Canonical: learner, Sources: []SourcePrincipalRef{learner}, RequirePasswordSetup: true},
	}}
	idReview.BatchSize = 1
	idPaths, _ := sign("identity", idReview)
	var identity IdentityReviewReport
	cli("validate-identity", &identity, idPaths...)
	cli("apply-identity", &identity, idPaths...)
	if identity.Imported != 2 {
		t.Fatal("wrong Identity import count")
	}
	lookup := func(entity, id, kind string) string {
		return scalar(tp, `SELECT target_id::text FROM shared.legacy_id_mappings
		  WHERE source_entity_type=$1 AND source_id=$2 AND target_entity_type=$3`, entity, id, kind)
	}
	owner := lookup("users", "1", "auth.users")
	user := lookup("students", student, "auth.users")
	role := uuid.NewString()
	runSQL(tp, `INSERT INTO auth.roles(id,role_key,name) VALUES($1,'test.instructor','Synthetic instructor')`, role)
	runSQL(tp, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT $1,id FROM auth.permissions WHERE permission_key='academy.curriculum.manage'`, role)
	runSQL(tp, `INSERT INTO auth.role_assignments(user_id,role_id,granted_at) VALUES($1,$2,now()-interval '1 minute')`, owner, role)

	cohorts, err := InspectAcademyCohorts(ctx, srcURL, cutoff)
	must(err)
	weeks, err := InspectAcademyCurriculum(ctx, srcURL, cutoff)
	must(err)
	cat := curriculumReviewConfig()
	cat.Version, cat.ApprovedAt = 2, now
	cat.Catalogue.Config = config(AcademyCatalogueScope, 1, cohorts.Snapshot)
	cat.CurriculumRows, cat.CurriculumSHA256 = weeks.Snapshot.Rows, weeks.Snapshot.SHA256
	cohort := &cat.Catalogue.Cohorts[0]
	ends, tuition := date(15), int64(25_000_000)
	cohort.ApplicationsOpenAt, cohort.ApplicationsCloseAt, cohort.StartsAt = date(1), date(2), date(3)
	cohort.EndsAt, cohort.StatusChangedAt, cohort.CompletedAt = ends, ends, &ends
	cohort.Course.CreatedAt, cohort.Course.TuitionAmountMinor = date(1), &tuition
	cohort.Course.LeadInstructorID, cohort.Course.CurriculumAuthorID = owner, owner
	cat.Approvals[0].AuthorAssignmentRole, cat.Approvals[0].EvidenceRef = "lead", "fixture/curriculum"
	catPaths, _ := sign("catalogue-record", cat)
	var cr AcademyCurriculumReviewReport
	cli("record-academy-approval", &cr, catPaths...)
	archive, archiveKey, _, _ := archiveReviewFixture(t)
	archive.Config = config(AcademyArchiveScope, 2, cohorts.Snapshot)
	archive.CreatedAt, archive.ContentPolicy = now, DeferredAcademyHistoryPolicy
	archive.CurriculumRows, archive.CurriculumSHA256 = cat.CurriculumRows, cat.CurriculumSHA256
	env = append(env, "KYBERN_IMPORT_ARCHIVE_DIR="+privateArchiveDir(t), "KYBERN_IMPORT_ARCHIVE_KEY="+base64.StdEncoding.EncodeToString(archiveKey))
	archivePaths, _ := sign("archive", archive)
	var ar AcademyArchiveReport
	cli("archive-academy", &ar, archivePaths...)
	cat.Version, cat.DeferredHistoryPolicy = 5, DeferredAcademyHistoryPolicy
	cat.Archive = &AcademyArchiveProof{RunID: archive.RunID, SHA256: ar.SHA256}
	catPaths, _ = sign("catalogue-apply", cat)
	cli("apply-academy-catalogue", &cr, catPaths...)
	if !cr.ArchiveProofVerified {
		t.Fatal("catalogue did not validate the historical archive")
	}
	t.Log("PR #246 snapshot: signed Identity, encrypted history archive and catalogue/curriculum applied")
	course := lookup("cohorts", "1", "academy.courses")
	cohortID := lookup("cohorts", "1", "academy.cohorts")

	fs, err := ReconcileFinancialSource(ctx, srcURL, cutoff)
	must(err)
	es, err := InspectAcademyEnrollments(ctx, srcURL, cutoff)
	must(err)
	paymentAt := date(2)
	fin := config(FinancialTuitionScope, 1, fs.Snapshot)
	tr := FinancialTuitionReview{Config: fin, ReviewedAt: now, EnrollmentSourceRows: es.Snapshot.Rows, EnrollmentSourceSHA256: es.Snapshot.SHA256,
		Students: []billing.LegacyTuitionDecision{{SourceID: student, Disposition: "candidate", UserID: user, CourseID: course, TuitionAmountMinor: &tuition, CatalogueAmountMinor: &tuition, Currency: billing.CurrencyNGN, PriceBasis: "catalogue", EvidenceRef: "fixture/tuition"}}}
	tuitionPaths, tuitionHash := sign("tuition", tr)
	fee := int64(150)
	evidence := FinancialEvidenceDocument{Version: 2, Scope: "normalized_legacy_payment_evidence",
		Rows: []billing.LegacyPaymentEvidence{{SourceTable: "payment_history", SourceID: "1", Kind: "paystack", Reference: "fixture-payment-001", AmountMinor: tuition, Currency: billing.CurrencyNGN, PayerEmailKey: "fixture-learner@example.test", SettledAt: paymentAt, Status: "success", ProviderTransactionID: "synthetic-provider-001", EvidenceRef: "fixture/fictional-payment", FeeMinor: &fee, FeeEvidenceRef: "fixture/fictional-fee"}}}
	evidencePath, evidenceRaw := write("evidence", evidence)
	payment := FinancialEvidenceReview{Config: config(FinancialEvidenceScope, 2, fs.Snapshot), ReviewedAt: now, EvidenceSHA256: hash(evidenceRaw)}
	paymentPaths, paymentHash := sign("payment", payment)
	plan := FinancialPlanReview{Config: config(FinancialPlanScope, 3, fs.Snapshot), ReviewedAt: now, PaymentReviewSHA256: paymentHash, TuitionReviewSHA256: tuitionHash,
		Obligations:          []billing.LegacyObligationProposal{{SourceStudentID: student, AmountDueMinor: tuition, Currency: billing.CurrencyNGN, CreatedAt: paymentAt, EvidenceRef: "fixture/obligation"}},
		Allocations:          []billing.LegacyAllocationProposal{{SourceTable: "payment_history", SourceID: "1", Disposition: "allocate", SourceStudentID: student, EvidenceRef: "fixture/allocation"}},
		InstallmentDecisions: []billing.LegacyInstallmentDecision{{SourceStudentID: student, Disposition: "full_payment", EvidenceRef: "fixture/full-payment"}},
		ReceiptDecisions:     []billing.LegacyReceiptDecision{{SourceTable: "payment_history", SourceID: "1", Disposition: "historical", Number: "FIXTURE-RECEIPT-001", AmountMinor: tuition, Currency: billing.CurrencyNGN, IssuedAt: &paymentAt, EvidenceRef: "fixture/receipt"}}}
	planPaths, planHash := sign("plan", plan)
	planPaths = append(append(append(planPaths, paymentPaths...), evidencePath), tuitionPaths...)
	var pr FinancialPlanReport
	cli("validate-financial-plan", &pr, planPaths...)
	er := AcademyEnrollmentReview{Config: config(AcademyEnrollmentReviewScope, 2, es.Snapshot), ReviewedAt: now,
		Students: []AcademyEnrollmentDecision{{SourceID: student, UserID: user, CourseID: course, CohortID: cohortID, Status: academy.EnrollmentStatusActive, Disposition: "candidate", EvidenceRef: "fixture/enrollment", Lifecycle: reviewedLifecycle(paymentAt)}}}
	er.Students[0].Lifecycle.Profile = &AcademyHistoricalProfile{FirstName: "Synthetic", LastName: "Learner", EvidenceRef: "fixture/profile"}
	enrollmentPaths, enrollmentHash := sign("enrollment", er)
	digest, err := FinancialWriteProposalDigest(enrollmentHash, planHash, student)
	must(err)
	intent := FinancialWriteIntent{Config: config(FinancialWriteIntentScope, 1, fs.Snapshot), ReviewedAt: now, EnrollmentReviewSHA256: enrollmentHash, FinancialPlanSHA256: planHash,
		Students: []FinancialWriteDecision{{SourceStudentID: student, Disposition: "propose_write", ProposalSHA256: digest, EvidenceRef: "fixture/write-proposal"}}}
	intentPaths, intentHash := sign("intent", intent)
	intentPaths = append(append(intentPaths, enrollmentPaths...), planPaths...)
	approval := AcademyApplyApproval{Config: intent.Config, ReviewedAt: now, IntentSHA256: intentHash, Transformation: AcademyApplyTransformation, TargetSchemaVersion: AcademyApplyTargetVersion}
	approval.Scope = AcademyApplyApprovalScope
	approvalPaths, _ := sign("apply", approval)
	approvalPaths = append(approvalPaths, intentPaths...)
	var apply AcademyApplyReport
	cli("validate-academy-apply-approval", &apply, approvalPaths...)
	cli("apply-academy-enrollments", &apply, approvalPaths...)
	if !apply.TargetWritten || apply.FullMigrationComplete {
		t.Fatal("fixture enrollment not applied")
	}
	cli("apply-academy-enrollments", &apply, approvalPaths...)
	if apply.TargetWritten {
		t.Fatal("enrollment replay modified target")
	}
	enrollment := scalar(tp, `SELECT id::text FROM academy.enrollments WHERE user_id=$1::uuid`, user)
	var financial FinancialTargetReconciliationReport
	cli("reconcile-financial-target", &financial, approvalPaths...)
	if financial.Status != "billing_target_graphs_match" || financial.VerifiedTargetAmountMinor != tuition ||
		financial.MatchingPaymentGraphs != 1 || financial.MatchingReceipts != 1 ||
		financial.TargetWritten || financial.FinanciallyReconciled {
		t.Fatal("fixture financial graph did not reconcile cleanly")
	}
	t.Log("PR #246 snapshot: signed fixture payment and enrollment applied and replayed; target payment graph and receipt matched")

	caps, err := InspectCapstoneHistory(ctx, srcURL)
	must(err)
	var updated time.Time
	must(tp.QueryRow(ctx, `SELECT updated_at FROM academy.enrollments WHERE id=$1::uuid`, enrollment).Scan(&updated))
	reviewed := date(14)
	cap := CapstoneHistoryReview{Config: config(CapstoneHistoryScope, 2, caps.Snapshot), TargetSchemaVersion: AcademyApplyTargetVersion, ReviewedAt: now,
		Capstones: []CapstoneDecision{{SourceID: "1", Disposition: "import", EvidenceRef: "fixture/capstone", EnrollmentID: enrollment, ExpectedEnrollmentUpdatedAt: updated, ReviewerSourceTable: "users", ReviewerSourceID: "1", ReviewerUserID: owner, ReviewAt: &reviewed, ReviewEvidenceRef: "fixture/capstone-approval"}},
		Alumni:    []CapstoneAlumniDecision{{SourceID: "1", Disposition: "publish", CapstoneSourceID: "1", EvidenceRef: "fixture/alumni-publication"}}}
	capPaths, _ := sign("capstone", cap)
	var capReport CapstoneHistoryReport
	cli("validate-capstone-history", &capReport, capPaths...)
	cli("apply-capstone-history", &capReport, capPaths...)
	if capReport.PublishedSnapshots != 1 {
		t.Fatal("fixture alumni was not published")
	}
	cli("reconcile-capstone-history", &capReport, capPaths...)
	if !capReport.HistoricalTargetMatches {
		t.Fatal("capstone reconciliation did not match")
	}
	service, err := academy.NewPostgreSQLCapstoneService(tp, capstoneTestAuthorizer{})
	must(err)
	api := &httpapi.AcademyAPI{}
	must(api.ConfigureCapstones(service))
	mux := http.NewServeMux()
	must(api.Register(mux))
	server := httptest.NewServer(mux)
	defer server.Close()
	resp, err := server.Client().Get(server.URL + "/v1/academy/alumni/" + slug)
	must(err)
	defer resp.Body.Close()
	var profile struct{ Data map[string]any }
	must(json.NewDecoder(resp.Body).Decode(&profile))
	if resp.StatusCode != http.StatusOK || profile.Data["slug"] != slug || profile.Data["capstoneTitle"] != "Synthetic capstone" {
		t.Fatal("wrong public alumni result")
	}
	for _, key := range []string{"email", "userId", "enrollmentId", "feedback", "reviews"} {
		if _, ok := profile.Data[key]; ok {
			t.Fatalf("public alumni exposed %s", key)
		}
	}
	t.Log("PR #246 snapshot: synthetic capstone/alumni reconciled; public alumni HTTP 200, private fields absent")

	ls, err := InspectLearningSessions(ctx, srcURL)
	must(err)
	publish := date(5).Add(12*time.Hour + 15*time.Minute)
	teacher := &LearningActorEvidence{SourceTable: "users", SourceID: "1", UserID: owner, EvidenceRef: "fixture/session-instructor"}
	lr := LearningSessionReview{Config: config(LearningSessionScope, 2, ls.Snapshot), TargetSchemaVersion: AcademyApplyTargetVersion, ReviewedAt: now,
		Sessions: []LearningSessionDecision{
			{SourceID: "1", Disposition: "import", EvidenceRef: "fixture/session", DurationMinutes: 15, Creator: teacher, Recording: &LearningRecordingDecision{Disposition: "publish", PublishedAt: &publish, Publisher: teacher}},
			{SourceID: "2", Disposition: "hold", HoldReason: "locked_recording"},
		},
		Attendance:     []LearningAttendanceDecision{{SourceID: "1", Disposition: "import", EnrollmentID: enrollment, EvidenceRef: "fixture/attendance"}},
		WeekRecordings: []LearningWeekRecordingDecision{{SourceID: "1", Disposition: "hold", HoldReason: "ambiguous_relationship"}},
	}
	learningPaths, _ := sign("learning", lr)
	var learning LearningSessionReport
	cli("validate-learning-sessions", &learning, learningPaths...)
	cli("apply-learning-sessions", &learning, learningPaths...)
	cli("reconcile-learning-sessions", &learning, learningPaths...)
	if !learning.HistoricalTargetMatches {
		t.Fatal("learning reconciliation did not match")
	}
	testLearningHistoryHTTP(t, tp, enrollment, user, base.ActorID)
	t.Log("PR #246 snapshot: signed learning history and attendance reconciled; locked and ambiguous references held")

	as, err := InspectAcademyAssignments(ctx, srcURL, cutoff)
	must(err)
	yes := true
	assignment := AcademyAssignmentHistoryReview{Config: config(AcademyAssignmentHistoryScope, 2, as.Snapshot), Policy: "read_only_legacy", ReviewedAt: now, TargetSchemaVersion: AcademyApplyTargetVersion,
		Definitions: []AssignmentHistoryDecision{{SourceID: "1", EvidenceRef: "fixture/assignment", PreserveAsRecorded: &yes}},
		Submissions: []AssignmentHistoryDecision{{SourceID: submission, EvidenceRef: "fixture/submission", PreserveAsRecorded: &yes}}}
	assignmentPaths, _ := sign("assignment", assignment)
	var history AssignmentHistoryImportReport
	cli("validate-assignment-history-import", &history, assignmentPaths...)
	cli("apply-assignment-history-import", &history, assignmentPaths...)
	cli("reconcile-assignment-history-import", &history, assignmentPaths...)
	if !history.HistoricalTargetMatches || history.Compared != 2 {
		t.Fatal("assignment reconciliation did not match")
	}
	body, err := os.ReadFile("../../../docs/migration/rehearsal-media/synthetic-assignment.txt")
	must(err)
	testAssignmentMediaFixture(t, assignment, binary, env, priv, tp, body, "legacy/synthetic-assignment.txt", "synthetic-assignment.txt", "text/plain", "legacy/synthetic-missing.txt")
	if before != sourceFP() {
		t.Fatal("import changed frozen synthetic source records")
	}
	t.Log("PR #246 snapshot: source fingerprint unchanged; no production or V1 activity")
}
