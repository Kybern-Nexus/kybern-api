package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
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
	"github.com/google/uuid"
)

// Composed into the full-payment compiled-CLI fixture, after genuine Identity,
// catalogue and Academy/Billing imports. No fabricated prerequisite mappings.
func testCapstoneHistoryCLI(t *testing.T, prior VerifiedFinancialWriteIntent, binary string, env []string, key ed25519.PrivateKey, source, target *database.Pool) {
	t.Helper()
	ctx := t.Context()
	sourceURL := ""
	env = append([]string{}, env...)
	for _, v := range env {
		if strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") {
			sourceURL = strings.TrimPrefix(v, "KYBERN_V1_DATABASE_URL=")
		}
	}
	execSource := func(q string, args ...any) {
		t.Helper()
		if _, err := source.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	execTarget := func(q string, args ...any) {
		t.Helper()
		if _, err := target.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	c := CapstoneHistoryReview{Config: prior.config.Config, TargetSchemaVersion: AcademyApplyTargetVersion, ReviewedAt: time.Now().UTC().Add(-time.Millisecond)}
	c.Scope = CapstoneHistoryScope
	c.RunID = uuid.NewString()
	c.Version = 1
	sourceID := prior.config.Students[0].SourceStudentID
	var enrollmentID, reviewer, heldID string
	var expected time.Time
	if err := target.QueryRow(ctx, `SELECT id::text,updated_at FROM academy.enrollments WHERE user_id=$1::uuid`, prior.enrollment.config.Students[0].UserID).Scan(&enrollmentID, &expected); err != nil {
		t.Fatal(err)
	}
	if err := target.QueryRow(ctx, `SELECT target_id::text FROM shared.legacy_id_mappings WHERE source_entity_type='users' AND source_id='1' AND target_entity_type='auth.users'`).Scan(&reviewer); err != nil {
		t.Fatal(err)
	}
	if err := source.QueryRow(ctx, `SELECT id::text FROM public.students WHERE id::text<>$1 LIMIT 1`, sourceID).Scan(&heldID); err != nil {
		t.Fatal(err)
	}
	execTarget(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='academy.graduation.manage' ON CONFLICT DO NOTHING`)
	created, reviewed, published := c.CutoverAt.Add(-20*time.Minute), c.CutoverAt.Add(-10*time.Minute), c.CutoverAt.Add(-5*time.Minute)
	execSource(`INSERT INTO public.capstone_projects(id,student_id,project_title,description,repo_url,status,created_at,feedback) VALUES(1,$1,' Private legacy project ',' Preserved learning history ','https://github.com/example/legacy','approved',$3,' Source review feedback '),(2,$2,'Held','Held project','http://invalid.test','approved',$3,NULL)`, sourceID, heldID, created.Format(time.RFC3339Nano))
	execSource(`INSERT INTO public.alumni_profiles(id,student_id,slug,cohort_name,linkedin_url,github_url,created_at) VALUES(1,$1,'original-alumni-slug','Old cohort label','http://unsafe.test','https://github.com/example',$3),(2,$2,'held-alumni-slug','Held cohort',NULL,NULL,$3)`, sourceID, heldID, published.Format(time.RFC3339Nano))
	c.Capstones = []CapstoneDecision{{SourceID: "1", Disposition: "import", EvidenceRef: "history/source-1", EnrollmentID: enrollmentID, ExpectedEnrollmentUpdatedAt: expected, ReviewerSourceTable: "users", ReviewerSourceID: "1", ReviewerUserID: reviewer, ReviewAt: &reviewed, ReviewEvidenceRef: "history/approval-1"}, {SourceID: "2", Disposition: "hold", HoldReason: "approval_evidence_missing"}}
	c.Alumni = []CapstoneAlumniDecision{{SourceID: "1", Disposition: "publish", CapstoneSourceID: "1", EvidenceRef: "history/publication-1"}, {SourceID: "2", Disposition: "hold", HoldReason: "invalid_publication"}}
	refresh := func() {
		t.Helper()
		s, err := InspectCapstoneHistory(ctx, sourceURL)
		if err != nil {
			t.Fatal(err)
		}
		c.SourceRows, c.SourceSHA256 = s.Snapshot.Rows, s.Snapshot.SHA256
	}
	refresh()
	dir := t.TempDir()
	path, sig := filepath.Join(dir, "capstones.json"), filepath.Join(dir, "capstones.sig")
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
	fingerprint := func(pool *database.Pool, query string) string {
		t.Helper()
		var out string
		if err := pool.QueryRow(ctx, query).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	sourceFP := func() string {
		return fingerprint(source, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(r)::text v FROM public.capstone_projects r UNION ALL SELECT row_to_json(r)::text FROM public.alumni_profiles r UNION ALL SELECT row_to_json(r)::text FROM public.students r) s`)
	}
	targetFP := func() string {
		return fingerprint(target, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(r)::text v FROM academy.capstones r UNION ALL SELECT row_to_json(r)::text FROM academy.capstone_revisions r UNION ALL SELECT row_to_json(r)::text FROM academy.capstone_reviews r UNION ALL SELECT row_to_json(r)::text FROM academy.graduations r UNION ALL SELECT row_to_json(r)::text FROM academy.alumni_profiles r UNION ALL SELECT row_to_json(r)::text FROM academy.enrollments r UNION ALL SELECT row_to_json(r)::text FROM shared.legacy_id_mappings r UNION ALL SELECT row_to_json(r)::text FROM shared.import_runs r UNION ALL SELECT row_to_json(r)::text FROM shared.import_checkpoints r UNION ALL SELECT row_to_json(r)::text FROM shared.import_completions r UNION ALL SELECT row_to_json(r)::text FROM shared.outbox_events r UNION ALL SELECT row_to_json(r)::text FROM auth.users r UNION ALL SELECT row_to_json(r)::text FROM auth.role_assignments r) s`)
	}
	run := func(mode string, success, writes bool) CapstoneHistoryReport {
		t.Helper()
		before, sbefore := targetFP(), sourceFP()
		cmd := exec.CommandContext(ctx, binary, mode+"-capstone-history", path, sig)
		cmd.Env = env
		if mode != "apply" {
			cmd.Env = append([]string{}, env...)
			for i, entry := range cmd.Env {
				if strings.HasPrefix(entry, "KYBERN_IMPORT_DATABASE_URL=") {
					cmd.Env[i] = entry + "&default_transaction_read_only=on"
				}
			}
		}
		var out, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diag
		err := cmd.Run()
		if (err == nil) != success {
			t.Fatalf("capstone %s success=%t err=%v output=%s diag=%s", mode, success, err, &out, &diag)
		}
		if sourceFP() != sbefore || !writes && targetFP() != before {
			t.Fatal("capstone command changed source or read-only/rejected target")
		}
		for _, private := range []string{"Private legacy project", "Source review feedback", "original-alumni-slug", sourceID, reviewer} {
			if strings.Contains(out.String()+diag.String(), private) {
				t.Fatal("CLI leaked source history")
			}
		}
		var report CapstoneHistoryReport
		if success && json.Unmarshal(out.Bytes(), &report) != nil {
			t.Fatal("invalid report")
		}
		if report.FullMigrationComplete {
			t.Fatal("full migration falsely complete")
		}
		return report
	}
	write()
	run("validate", true, false)
	run("apply", false, false)
	run("reconcile", false, false)
	c.Version = 2
	write()
	// Correct signatures cannot bypass missing evidence or prerequisite mappings.
	oldReview := c.Capstones[0].ReviewAt
	c.Capstones[0].ReviewAt = nil
	c.Capstones[0].ReviewerSourceTable = ""
	c.Capstones[0].ReviewerSourceID = ""
	c.Capstones[0].ReviewerUserID = ""
	c.Capstones[0].ReviewEvidenceRef = ""
	write()
	run("apply", false, false)
	c.Capstones[0].ReviewAt = oldReview
	c.Capstones[0].ReviewerSourceTable = "users"
	c.Capstones[0].ReviewerSourceID = "1"
	c.Capstones[0].ReviewerUserID = reviewer
	c.Capstones[0].ReviewEvidenceRef = "history/approval-1"
	write()
	c.Capstones[0].ExpectedEnrollmentUpdatedAt = expected.Add(time.Second)
	write()
	run("apply", false, false)
	c.Capstones[0].ExpectedEnrollmentUpdatedAt = expected
	write()
	// A late publication failure must roll back history, completion, mappings
	// and journal together, not merely skip the public record.
	execTarget(`CREATE FUNCTION academy.reject_test_alumni_import() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected import failure'; END $$; CREATE TRIGGER reject_test_alumni_import BEFORE INSERT ON academy.alumni_profiles FOR EACH ROW EXECUTE FUNCTION academy.reject_test_alumni_import()`)
	run("apply", false, false)
	execTarget(`DROP TRIGGER reject_test_alumni_import ON academy.alumni_profiles; DROP FUNCTION academy.reject_test_alumni_import()`)
	// Expiry after destination work starts must also roll back every write.
	// A test-only sequence proves that the late trigger actually ran; unlike
	// the domain graph its increment intentionally survives transaction rollback.
	execTarget(`CREATE SEQUENCE academy.capstone_expiry_probe; CREATE FUNCTION academy.expire_test_alumni_import() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM nextval('academy.capstone_expiry_probe'); PERFORM pg_sleep(2); RETURN NEW; END $$; CREATE TRIGGER expire_test_alumni_import BEFORE INSERT ON academy.alumni_profiles FOR EACH ROW EXECUTE FUNCTION academy.expire_test_alumni_import()`)
	expires := c.ExpiresAt
	c.ExpiresAt = time.Now().UTC().Add(1500 * time.Millisecond)
	write()
	run("apply", false, false)
	var reached bool
	if err := target.QueryRow(ctx, `SELECT is_called FROM academy.capstone_expiry_probe`).Scan(&reached); err != nil || !reached {
		t.Fatal("expiry fixture did not reach late destination work", err)
	}
	execTarget(`DROP TRIGGER expire_test_alumni_import ON academy.alumni_profiles; DROP FUNCTION academy.expire_test_alumni_import(); DROP SEQUENCE academy.capstone_expiry_probe`)
	c.ExpiresAt = expires
	write()
	if report := run("validate", true, false); report.HeldCapstones != 1 || report.HeldAlumni != 1 || report.OptionalURLsCleared != 1 || report.CohortNamesCanonicalized != 1 {
		t.Fatalf("wrong source coverage: %+v", report)
	}
	// Verify the domain graph and immutable comparison in a rolled-back target
	// transaction before testing the equivalent compiled coordinator commit.
	conn, stx, name, err := openSource(ctx, sourceURL)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := readCapstoneSource(ctx, stx, name)
	stx.Rollback(ctx)
	conn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("native graph verification rollback")
	err = target.WithinTransaction(ctx, func(tx database.Transaction) error {
		e, h, course, _, err := academy.LegacyCapstoneContext(ctx, tx, academy.EnrollmentID(enrollmentID))
		if err != nil {
			return err
		}
		g, _, err := capstoneGraph(c, c.Capstones[0], snapshot.Projects["1"], snapshot.Students[sourceID], c.Alumni[0], snapshot.Alumni, e, h, course)
		if err != nil {
			return err
		}
		if err := academy.ImportLegacyCapstone(ctx, tx, g, capstoneReviewerLookup{tx}); err != nil {
			return err
		}
		matches, err := academy.InspectLegacyCapstoneHistory(ctx, tx, g)
		if err != nil {
			return err
		}
		if !matches {
			return errors.New("native historical comparison did not match")
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("native capstone graph verification: %v", err)
	}
	publication := c.Alumni[0]
	c.Alumni[0] = CapstoneAlumniDecision{SourceID: publication.SourceID, Disposition: "hold", HoldReason: "publication_withheld"}
	write()
	if report := run("validate", true, false); report.HeldAlumni != 2 || report.PublishedSnapshots != 0 {
		t.Fatalf("graduation review did not preserve publication holds: %+v", report)
	}
	err = target.WithinTransaction(ctx, func(tx database.Transaction) error {
		e, h, course, _, err := academy.LegacyCapstoneContext(ctx, tx, academy.EnrollmentID(enrollmentID))
		if err != nil {
			return err
		}
		g, _, err := capstoneGraph(c, c.Capstones[0], snapshot.Projects["1"], snapshot.Students[sourceID], CapstoneAlumniDecision{}, snapshot.Alumni, e, h, course)
		if err != nil {
			return err
		}
		if g.Graduation == nil || g.Alumni != nil {
			return errors.New("graduation-only graph must not contain an alumni profile")
		}
		if err := academy.ImportLegacyCapstone(ctx, tx, g, capstoneReviewerLookup{tx}); err != nil {
			return err
		}
		var completed bool
		if err := tx.QueryRow(ctx, `SELECT e.status='completed' AND EXISTS(SELECT FROM academy.graduations WHERE enrollment_id=e.id)
			AND NOT EXISTS(SELECT FROM academy.alumni_profiles WHERE enrollment_id=e.id)
			FROM academy.enrollments e WHERE e.id=$1::uuid`, enrollmentID).Scan(&completed); err != nil {
			return err
		}
		if !completed {
			return errors.New("expected completed enrollment and graduation without publication")
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("graduation-only graph verification: %v", err)
	}
	t.Log("historical graduation: signed publication hold and native completion without alumni row verified")
	c.Alumni[0] = publication
	write()
	// Independent operator processes must produce one import, then either an
	// exact replay or an explicit busy response that is safe to retry.
	type processResult struct {
		out, diag []byte
		err       error
	}
	results := make(chan processResult, 2)
	beforeSource := sourceFP()
	for range 2 {
		go func() {
			cmd := exec.CommandContext(ctx, binary, "apply-capstone-history", path, sig)
			cmd.Env = env
			var out, diag bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &diag
			err := cmd.Run()
			results <- processResult{out.Bytes(), diag.Bytes(), err}
		}()
	}
	var report CapstoneHistoryReport
	imported := 0
	for range 2 {
		result := <-results
		if result.err != nil {
			if !strings.Contains(string(result.diag), ErrBusy.Error()) {
				t.Fatalf("competing capstone process: %v %s", result.err, result.diag)
			}
			continue
		}
		var value CapstoneHistoryReport
		if json.Unmarshal(result.out, &value) != nil {
			t.Fatal("invalid competing process report")
		}
		imported += value.Imported
		if value.Imported == 1 {
			report = value
		}
	}
	if imported != 1 || beforeSource != sourceFP() {
		t.Fatal("concurrent import duplicated records or changed source")
	}
	if report.Imported != 1 || report.PublishedSnapshots != 1 || !report.TargetWritten {
		t.Fatalf("import: %+v", report)
	}
	if report := run("apply", true, false); report.Replayed != 1 || report.Imported != 0 || report.TargetWritten {
		t.Fatalf("replay: %+v", report)
	}
	if report := run("reconcile", true, false); !report.HistoricalTargetMatches || report.Compared != 1 || report.HeldCapstones != 1 || report.HeldAlumni != 1 {
		t.Fatalf("reconcile: %+v", report)
	}
	c.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	write()
	run("apply", true, false)
	run("reconcile", true, false)
	c.Capstones[0].EvidenceRef = "history/different-approved-intent"
	write()
	run("apply", false, false)
	c.Capstones[0].EvidenceRef = "history/source-1"
	write()
	// Actual HTTP publication after the real source-to-CLI migration.
	service, err := academy.NewPostgreSQLCapstoneService(target, capstoneTestAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	api := &httpapi.AcademyAPI{}
	if err := api.ConfigureCapstones(service); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mux)
	defer server.Close()
	get := func(expected int) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/academy/alumni/original-alumni-slug", nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != expected {
			t.Fatalf("public HTTP status %d", response.StatusCode)
		}
		if expected == http.StatusOK {
			var body struct {
				Data map[string]any `json:"data"`
			}
			if json.NewDecoder(response.Body).Decode(&body) != nil || body.Data["capstoneTitle"] != "Private legacy project" || body.Data["slug"] != "original-alumni-slug" {
				t.Fatal("wrong migrated public snapshot")
			}
			for _, k := range []string{"email", "userId", "enrollmentId", "feedback", "reviews"} {
				if _, ok := body.Data[k]; ok {
					t.Fatal("private HTTP field", k)
				}
			}
		}
	}
	get(http.StatusOK)
	execTarget(`UPDATE academy.alumni_profiles SET status='unpublished',unpublished_reason='Withdraw publication',unpublished_by_user_id=$1::uuid,unpublished_at=now(),updated_at=now() WHERE slug='original-alumni-slug'`, c.ActorID)
	run("apply", true, false)
	run("reconcile", true, false)
	get(http.StatusNotFound)
	// Immutable source history drift is a discrepancy, never repaired by replay.
	execTarget(`UPDATE academy.capstone_revisions SET description='Changed source snapshot' WHERE capstone_id=$1::uuid`, capstoneID(c.Config, "capstone_projects", "1", "academy.capstones"))
	run("reconcile", false, false)
	run("apply", false, false)
	execTarget(`UPDATE academy.capstone_revisions SET description='Preserved learning history' WHERE capstone_id=$1::uuid`, capstoneID(c.Config, "capstone_projects", "1", "academy.capstones"))
	execTarget(`DELETE FROM auth.role_permissions rp USING auth.roles r,auth.permissions p WHERE rp.role_id=r.id AND rp.permission_id=p.id AND r.role_key='migration.reviewer' AND p.permission_key='academy.graduation.manage'`)
	run("apply", false, false)
	run("reconcile", false, false)
	execTarget(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='academy.graduation.manage'`)
	// Source drift invalidates the signed snapshot, including held rows.
	execSource(`UPDATE public.capstone_projects SET description='Changed held source' WHERE id::text='2'`)
	run("apply", false, false)
	execSource(`UPDATE public.capstone_projects SET description='Held project' WHERE id::text='2'`)
	// An unrelated extra mapping cannot hide behind otherwise matching expected
	// rows. This is deliberate isolated target corruption, not a prerequisite.
	if _, err := migration.NewLegacyIDRepository(target).Resolve(ctx, migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: "capstone_projects", SourceID: "999999", TargetEntity: "academy.capstones"}, TargetID: uuid.NewString(), Method: migration.LegacyIDMappingSynthetic, CreatedByRunID: c.RunID}); err != nil {
		t.Fatal(err)
	}
	run("reconcile", false, false)
	run("apply", false, false)
	t.Log("real capstone CLI: reviewed holds, validation/apply separation, atomic rollback, replay, reconciliation and public HTTP verified")
}

type capstoneTestAuthorizer struct{}

func (capstoneTestAuthorizer) HasPermission(context.Context, academy.UserID, string) (bool, error) {
	return false, nil
}
