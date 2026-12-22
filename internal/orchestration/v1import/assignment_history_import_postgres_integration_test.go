package v1import

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/httpapi"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

func testAssignmentHistoryImportCLI(t *testing.T, prior VerifiedFinancialWriteIntent, binary string, env []string, key ed25519.PrivateKey, source, target *database.Pool) {
	t.Helper()
	ctx := t.Context()
	execute := func(pool *database.Pool, q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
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
	var enrollment string
	if err := target.QueryRow(ctx, `SELECT id::text FROM academy.enrollments WHERE user_id=$1::uuid`, prior.enrollment.config.Students[0].UserID).Scan(&enrollment); err != nil {
		t.Fatal(err)
	}
	c := AcademyAssignmentHistoryReview{Config: prior.config.Config, Policy: "read_only_legacy", ReviewedAt: time.Now().UTC().Add(-time.Millisecond)}
	c.Scope = AcademyAssignmentHistoryScope
	c.RunID = uuid.NewString()
	c.Version = 1
	yes := true
	sourceID := uuid.NewString()
	due, submitted := c.CutoverAt.Add(-45*time.Minute), c.CutoverAt.Add(-30*time.Minute)
	execute(source, `UPDATE public.cohort_weeks SET assignment_instructions=$1,assignment_due_date=$2 WHERE id::text='1'`, " Original instructions — preserved\n", due)
	execute(source, `INSERT INTO public.assignments(id,student_id,week_id,github_url,status,admin_feedback,created_at,score,submission_file_keys,comment) VALUES($1,$2,1,'https://example.test/private-assignment-repo','passed',NULL,$3,40,'{"legacy/private-assignment-file"}',' Original comment ')`, sourceID, prior.config.Students[0].SourceStudentID, submitted)
	c.Definitions = []AssignmentHistoryDecision{{SourceID: "1", EvidenceRef: "learning/definition-1", PreserveAsRecorded: &yes}}
	c.Submissions = []AssignmentHistoryDecision{{SourceID: sourceID, EvidenceRef: "learning/result-1", PreserveAsRecorded: &yes}}
	inspection, err := InspectAcademyAssignments(ctx, sourceURL, c.CutoverAt)
	if err != nil {
		t.Fatal(err)
	}
	c.SourceRows, c.SourceSHA256 = inspection.Snapshot.Rows, inspection.Snapshot.SHA256
	execute(target, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key IN('identity.legacy_import.apply','academy.legacy_learning.apply','academy.cohort.administer','academy.assignment.manage','academy.legacy_approval.record') ON CONFLICT DO NOTHING`)
	dir := t.TempDir()
	path, sig := filepath.Join(dir, "assignments.json"), filepath.Join(dir, "assignments.sig")
	write := func() {
		t.Helper()
		raw, _ := json.Marshal(c)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sig, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, raw))), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	fingerprint := func(pool *database.Pool, q string) string {
		t.Helper()
		var s string
		if err := pool.QueryRow(ctx, q).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	targetFP := func() string {
		return fingerprint(target, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(r)::text v FROM academy.legacy_assignment_definitions r UNION ALL SELECT row_to_json(r)::text FROM academy.legacy_assignment_results r UNION ALL SELECT row_to_json(r)::text FROM shared.import_runs r UNION ALL SELECT row_to_json(r)::text FROM shared.import_checkpoints r UNION ALL SELECT row_to_json(r)::text FROM shared.import_completions r UNION ALL SELECT row_to_json(r)::text FROM shared.legacy_id_mappings r UNION ALL SELECT row_to_json(r)::text FROM academy.enrollments r UNION ALL SELECT row_to_json(r)::text FROM academy.assignments r UNION ALL SELECT row_to_json(r)::text FROM academy.assignment_submissions r UNION ALL SELECT row_to_json(r)::text FROM academy.assignment_grades r UNION ALL SELECT row_to_json(r)::text FROM shared.outbox_events r UNION ALL SELECT row_to_json(r)::text FROM auth.users r UNION ALL SELECT row_to_json(r)::text FROM auth.role_assignments r) s`)
	}
	sourceFP := func() string {
		return fingerprint(source, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(r)::text v FROM public.cohort_weeks r UNION ALL SELECT row_to_json(r)::text FROM public.assignments r UNION ALL SELECT row_to_json(r)::text FROM public.students r UNION ALL SELECT row_to_json(r)::text FROM public.cohorts r) s`)
	}
	run := func(mode string, success, writes bool) AssignmentHistoryImportReport {
		t.Helper()
		before, sbefore := targetFP(), sourceFP()
		cmd := exec.CommandContext(ctx, binary, mode+"-assignment-history-import", path, sig)
		cmd.Env = append([]string{}, env...)
		if mode != "apply" {
			for i, e := range cmd.Env {
				if strings.HasPrefix(e, "KYBERN_IMPORT_DATABASE_URL=") {
					cmd.Env[i] = e + "&default_transaction_read_only=on"
				}
			}
		}
		var out, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diag
		err := cmd.Run()
		if (err == nil) != success {
			t.Fatalf("assignment %s success=%t: %v out=%s diagnostics=%s", mode, success, err, &out, &diag)
		}
		if sourceFP() != sbefore || !writes && targetFP() != before {
			t.Fatal("command changed source or read-only/rejected target")
		}
		for _, private := range []string{sourceID, "private-assignment-repo", "private-assignment-file", "Original instructions", enrollment} {
			if strings.Contains(out.String()+diag.String(), private) {
				t.Fatal("private command output")
			}
		}
		var r AssignmentHistoryImportReport
		if len(out.Bytes()) > 0 && json.Unmarshal(out.Bytes(), &r) != nil {
			t.Fatal("invalid report")
		}
		return r
	}
	run("apply", false, false)
	run("validate", true, false) // old v1 assent is not write authority
	c.Version = 2
	c.TargetSchemaVersion = AcademyApplyTargetVersion
	write()
	run("validate", true, false)
	// Failure occurs after definition insertion: data, journal and mappings must
	// all roll back. No weakened production trigger or synthetic prerequisite.
	execute(target, `CREATE FUNCTION academy.reject_assignment_history_fixture() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test late failure'; END $$; CREATE TRIGGER reject_assignment_history_fixture BEFORE INSERT ON academy.legacy_assignment_results FOR EACH ROW EXECUTE FUNCTION academy.reject_assignment_history_fixture()`)
	run("apply", false, false)
	execute(target, `DROP TRIGGER reject_assignment_history_fixture ON academy.legacy_assignment_results; DROP FUNCTION academy.reject_assignment_history_fixture()`)
	var events int
	if err := target.QueryRow(ctx, `SELECT count(*) FROM shared.outbox_events`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	r := run("apply", true, true)
	if r.Imported != 2 || r.TerminalResults != 1 || r.LateSubmissions != 1 || r.UnverifiedFileRows != 1 || !r.TargetWritten || r.FilesVerified || r.HistoricalAttributionReconstructed || r.FullMigrationComplete {
		t.Fatalf("bad aggregate report: %+v", r)
	}
	r = run("apply", true, false)
	if r.Replayed != 2 || r.TargetWritten {
		t.Fatalf("replay: %+v", r)
	}
	r = run("reconcile", true, false)
	if !r.HistoricalTargetMatches || r.Compared != 2 {
		t.Fatalf("reconcile: %+v", r)
	}
	var rawFiles string
	if err := source.QueryRow(ctx, `SELECT submission_file_keys::text FROM public.assignments WHERE id::text=$1`, sourceID).Scan(&rawFiles); err != nil {
		t.Fatal(err)
	}
	var exact bool
	if err := target.QueryRow(ctx, `SELECT d.source_record->>'assignment_instructions'=$1 AND a.source_record->'admin_feedback'='null'::jsonb AND a.source_record->>'status'='passed' AND a.source_record->>'score'='40' AND a.source_record->>'comment'=' Original comment ' AND a.source_record->>'submission_file_keys'=$3 AND (SELECT count(*) FROM academy.assignments)=0 AND (SELECT count(*) FROM academy.assignment_submissions)=0 AND (SELECT count(*) FROM academy.assignment_grades)=0 AND (SELECT count(*) FROM shared.outbox_events)=$2 FROM academy.legacy_assignment_definitions d JOIN academy.legacy_assignment_results a ON a.definition_id=d.id`, " Original instructions — preserved\n", events, rawFiles).Scan(&exact); err != nil || !exact {
		t.Fatalf("original evidence changed or live events fabricated: %v", err)
	}
	for _, q := range []string{`UPDATE academy.legacy_assignment_results SET source_record='{}'`, `DELETE FROM academy.legacy_assignment_definitions`} {
		if _, err := target.Exec(ctx, q); err == nil {
			t.Fatal("historical evidence mutable")
		}
	}
	testAssignmentHistoryHTTP(t, target, enrollment, prior.enrollment.config.Students[0].UserID, c.ActorID)
	c.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	write()
	run("apply", true, false)
	c.Submissions[0].EvidenceRef = "learning/different-decision"
	write()
	run("apply", false, false)
	c.Submissions[0].EvidenceRef = "learning/result-1"
	write()
	execute(source, `UPDATE public.assignments SET score=41 WHERE id::text=$1`, sourceID)
	run("apply", false, false)
	run("reconcile", false, false)
	execute(source, `UPDATE public.assignments SET score=40 WHERE id::text=$1`, sourceID)
	testAssignmentMediaCopyCLI(t, c, binary, env, key, target)
	execute(target, `DELETE FROM auth.role_permissions rp USING auth.roles r,auth.permissions p WHERE rp.role_id=r.id AND rp.permission_id=p.id AND r.role_key='migration.reviewer' AND p.permission_key='academy.legacy_learning.apply'`)
	run("apply", false, false)
	run("reconcile", false, false)
	// A populated downgrade must not erase evidence. Use only this disposable
	// test database; its normal dirty-on-failed-migration state is not forced away.
	before := targetFP()
	engine, err := migration.New(targetURL, migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	_, downErr := engine.Run(ctx, migration.Command{Direction: migration.DirectionDown, Steps: 1})
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	if downErr == nil || !strings.Contains(downErr.Error(), "cannot erase imported historical assignment evidence") || targetFP() != before {
		t.Fatal("populated rollback erased history or failed for an unexpected reason", downErr)
	}
	t.Log("assignment history: real CLI after genuine prerequisites, late rollback, exact original outcome/score/nulls, replay/renewal, source drift, authority revocation, immutable private history and HTTP ownership verified")
}

func testAssignmentHistoryHTTP(t *testing.T, target *database.Pool, enrollment, owner, other string) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	policy, err := httpapi.NewBrowserPolicy(httpapi.BrowserPolicyConfig{Environment: "local", SessionCookie: httpapi.DefaultLocalSessionCookieName, SameSite: "lax", TrustedOrigins: []string{"http://localhost:3000"}})
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := httpapi.NewSessionMiddleware(logger, policy, learningHistorySessionVerifier{owner: owner, other: other})
	if err != nil {
		t.Fatal(err)
	}
	unused := unusedLearningRoutes{}
	api, err := httpapi.NewAcademyAPI(logger, sessions, unused, unused, unused, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := api.ConfigureAssignmentHistory(academy.NewLearningHistoryService(target)); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mux)
	defer server.Close()
	get := func(secret, query string, want, items int) {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), "GET", server.URL+"/v1/academy/enrollments/"+enrollment+"/history/assignments"+query, nil)
		if secret != "" {
			req.AddCookie(&http.Cookie{Name: httpapi.DefaultLocalSessionCookieName, Value: secret})
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("assignment HTTP %d want %d: %s", res.StatusCode, want, body)
		}
		if !strings.Contains(res.Header.Get("Cache-Control"), "no-store") {
			t.Fatal("history cacheable")
		}
		if want == 200 {
			var result struct {
				Data academy.HistoricalAssignmentPage `json:"data"`
			}
			if json.Unmarshal(body, &result) != nil || len(result.Data.Items) != items {
				t.Fatalf("HTTP page: %s", body)
			}
			if items == 1 {
				a := result.Data.Items[0]
				r := a.Result
				if !a.ReadOnly || a.WeekPosition != 1 || a.CurriculumWeekID == "" || r == nil || r.Score == nil || *r.Score != 40 || r.Status != "passed" || r.Feedback != nil || !r.Late || r.FilesStatus != "not_migrated" || r.HistoricalAttributionKnown {
					t.Fatalf("HTTP changed historical meaning: %s", body)
				}
			}
			for _, private := range []string{"private-assignment-file", "student_id", "imported_by", "passingScore", "graderUserId", "gradedAt"} {
				if bytes.Contains(body, []byte(private)) {
					t.Fatal("private provenance or invented grading metadata exposed")
				}
			}
		}
	}
	get("", "", 401, 0)
	get(strings.Repeat("b", 43), "", 404, 0)
	get(strings.Repeat("a", 43), "", 200, 1)
	get(strings.Repeat("a", 43), "?offset=1", 200, 0)
	get(strings.Repeat("a", 43), "?limit=0", 400, 0)
}
