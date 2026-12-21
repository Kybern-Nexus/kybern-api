package v1import

import (
	"bytes"
	"context"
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
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/httpapi"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/google/uuid"
)

// Runs after real Identity, catalogue, paid-enrollment and capstone CLI stages.
// No prerequisite completion or mapping is fabricated for this stage.
func testLearningSessionsCLI(t *testing.T, prior VerifiedFinancialWriteIntent, binary string, env []string, key ed25519.PrivateKey, source, target *database.Pool) {
	t.Helper()
	ctx := t.Context()
	execute := func(pool *database.Pool, q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	var sourceURL string
	for _, e := range env {
		if strings.HasPrefix(e, "KYBERN_V1_DATABASE_URL=") {
			sourceURL = strings.TrimPrefix(e, "KYBERN_V1_DATABASE_URL=")
		}
	}
	var enrollment, creator string
	if err := target.QueryRow(ctx, `SELECT id::text FROM academy.enrollments WHERE user_id=$1::uuid`, prior.enrollment.config.Students[0].UserID).Scan(&enrollment); err != nil {
		t.Fatal(err)
	}
	if err := target.QueryRow(ctx, `SELECT target_id::text FROM shared.legacy_id_mappings WHERE source_entity_type='users' AND source_id='1' AND target_entity_type='auth.users'`).Scan(&creator); err != nil {
		t.Fatal(err)
	}
	c := LearningSessionReview{Config: prior.config.Config, TargetSchemaVersion: AcademyApplyTargetVersion, ReviewedAt: time.Now().UTC().Add(-time.Millisecond)}
	c.Scope = LearningSessionScope
	c.RunID = uuid.NewString()
	c.Version = 2
	starts := c.CutoverAt.Add(-40 * time.Minute)
	created := starts.Add(-time.Minute)
	published := starts.Add(15 * time.Minute)
	execute(source, `INSERT INTO public.class_sessions(id,cohort_week_id,title,recording_url,session_date,created_at,status,meeting_url,scheduled_at,visibility_status,reminder_sent) VALUES(1,1,'Private historical session','https://recordings.example.test/original',$1,$2,'archived','',$1,'published',false)`, starts.Format(time.RFC3339Nano), created.Format(time.RFC3339Nano))
	execute(source, `INSERT INTO public.session_attendance(id,session_id,student_id,joined_at) VALUES(1,1,$1,$2)`, prior.config.Students[0].SourceStudentID, starts.Format(time.RFC3339Nano))
	execute(source, `UPDATE public.cohort_weeks SET recording_url='https://recordings.example.test/original' WHERE id::text='1'`)
	actor := &LearningActorEvidence{SourceTable: "users", SourceID: "1", UserID: creator, EvidenceRef: "learning/original-instructor"}
	c.Sessions = []LearningSessionDecision{{SourceID: "1", Disposition: "import", DurationMinutes: 15, Creator: actor, EvidenceRef: "learning/session-1", Recording: &LearningRecordingDecision{Disposition: "publish", PublishedAt: &published, Publisher: actor}}}
	c.Attendance = []LearningAttendanceDecision{{SourceID: "1", Disposition: "import", EnrollmentID: enrollment, EvidenceRef: "learning/attendance-1"}}
	c.WeekRecordings = []LearningWeekRecordingDecision{{SourceID: "1", Disposition: "alias", SessionSourceID: "1", EvidenceRef: "learning/recording-alias-1"}}
	inspection, err := InspectLearningSessions(ctx, sourceURL)
	if err != nil {
		t.Fatal(err)
	}
	c.SourceRows, c.SourceSHA256 = inspection.Snapshot.Rows, inspection.Snapshot.SHA256
	execute(target, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key IN('academy.legacy_learning.apply','academy.session.manage') ON CONFLICT DO NOTHING`)
	dir := t.TempDir()
	path, sig := filepath.Join(dir, "learning.json"), filepath.Join(dir, "learning.sig")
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
		return fingerprint(target, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(r)::text v FROM academy.class_sessions r UNION ALL SELECT row_to_json(r)::text FROM academy.class_session_recordings r UNION ALL SELECT row_to_json(r)::text FROM academy.attendance_records r UNION ALL SELECT row_to_json(r)::text FROM academy.legacy_session_receipts r UNION ALL SELECT row_to_json(r)::text FROM academy.legacy_attendance_receipts r UNION ALL SELECT row_to_json(r)::text FROM shared.import_runs r UNION ALL SELECT row_to_json(r)::text FROM shared.import_checkpoints r UNION ALL SELECT row_to_json(r)::text FROM shared.import_completions r UNION ALL SELECT row_to_json(r)::text FROM shared.legacy_id_mappings r UNION ALL SELECT row_to_json(r)::text FROM shared.outbox_events r UNION ALL SELECT row_to_json(r)::text FROM academy.enrollments r) s`)
	}
	sourceFP := func() string {
		return fingerprint(source, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(r)::text v FROM public.class_sessions r UNION ALL SELECT row_to_json(r)::text FROM public.session_attendance r UNION ALL SELECT row_to_json(r)::text FROM public.cohort_weeks r) s`)
	}
	run := func(mode string, success, writes bool) LearningSessionReport {
		t.Helper()
		before, sbefore := targetFP(), sourceFP()
		cmd := exec.CommandContext(ctx, binary, mode+"-learning-sessions", path, sig)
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
			t.Fatalf("learning %s success=%t: %v out=%s diagnostics=%s", mode, success, err, &out, &diag)
		}
		if sourceFP() != sbefore || !writes && targetFP() != before {
			t.Fatal("source or rejected/read-only target was changed")
		}
		for _, private := range []string{"Private historical session", "https://recordings.example.test/original", enrollment, creator} {
			if strings.Contains(out.String()+diag.String(), private) {
				t.Fatal("private command output")
			}
		}
		var r LearningSessionReport
		if json.Unmarshal(out.Bytes(), &r) != nil {
			t.Fatal("invalid aggregate report", out.String())
		}
		return r
	}
	// A newly signed validation-only review cannot authorize writes.
	c.Version = 1
	write()
	run("apply", false, false)
	run("validate", true, false)
	c.Version = 2
	write()
	r := run("apply", true, true)
	if r.Imported != 1 || r.Recordings != 1 || r.RecordingAliases != 1 || r.Attendance != 1 || !r.TargetWritten || r.MediaBytesVerified || r.FullMigrationComplete {
		t.Fatalf("incorrect import counts: %+v", r)
	}
	run("apply", true, false)
	r = run("reconcile", true, false)
	if !r.HistoricalTargetMatches || r.Compared != 1 {
		t.Fatalf("reconcile: %+v", r)
	}
	testLearningHistoryHTTP(t, target, enrollment, prior.enrollment.config.Students[0].UserID, creator)
	execute(source, `UPDATE public.class_sessions SET title='Changed source' WHERE id::text='1'`)
	run("apply", false, false)
	run("reconcile", false, false)
	execute(source, `UPDATE public.class_sessions SET title='Private historical session' WHERE id::text='1'`)
	execute(target, `DELETE FROM auth.role_permissions rp USING auth.roles r,auth.permissions p WHERE rp.role_id=r.id AND rp.permission_id=p.id AND r.role_key='migration.reviewer' AND p.permission_key='academy.legacy_learning.apply'`)
	run("apply", false, false)
	run("reconcile", false, false)
	t.Log("real learning CLI: native session/recording/attendance, completed learner, explicit URL alias, no-adoption replay, read-only reconciliation, source drift and current permission verified")
}

// Session verification is the test boundary; the production router, middleware,
// ownership/eligibility queries, pagination and imported DB rows are real.
type learningHistorySessionVerifier struct{ owner, other string }

func (v learningHistorySessionVerifier) VerifySession(_ context.Context, secret string) (gatewayauth.Principal, error) {
	id := v.owner
	if secret == strings.Repeat("b", 43) {
		id = v.other
	}
	return gatewayauth.Principal{UserID: id, SessionID: "d6000000-0000-4000-8000-000000000001"}, nil
}
func (v learningHistorySessionVerifier) VerifyBrowserMutation(ctx context.Context, secret, _ string) (gatewayauth.Principal, error) {
	return v.VerifySession(ctx, secret)
}

type unusedLearningRoutes struct {
	httpapi.AcademyAdministrationUseCases
	httpapi.AcademyApplicationUseCases
	httpapi.AcademyCatalogUseCases
}

func testLearningHistoryHTTP(t *testing.T, target *database.Pool, enrollment, owner, other string) {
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
	if err := api.ConfigureLearningHistory(academy.NewLearningHistoryService(target)); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mux)
	defer server.Close()
	get := func(secret, query string, want int) {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), "GET", server.URL+"/v1/academy/enrollments/"+enrollment+"/history/sessions"+query, nil)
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
			t.Fatalf("history HTTP %d want %d: %s", res.StatusCode, want, body)
		}
		if !strings.Contains(res.Header.Get("Cache-Control"), "no-store") {
			t.Fatal("history cacheable")
		}
		if want == 200 {
			var result struct {
				Data academy.HistoricalLearning `json:"data"`
			}
			if json.Unmarshal(body, &result) != nil || len(result.Data.Items) != 1 || len(result.Data.Items[0].Recordings) != 1 || result.Data.Items[0].FirstJoinedAt == nil {
				t.Fatalf("wrong imported history HTTP body: %s", body)
			}
			for _, s := range []string{"meetingUrl", "userId", "importedBy", "evidence_ref"} {
				if bytes.Contains(body, []byte(s)) {
					t.Fatal("private provenance exposed")
				}
			}
		}
	}
	get("", "", 401)
	get(strings.Repeat("b", 43), "", 404)
	get(strings.Repeat("a", 43), "", 200)
	get(strings.Repeat("a", 43), "?limit=0", 400)
}
