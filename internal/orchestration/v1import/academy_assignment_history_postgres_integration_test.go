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
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

func TestAssignmentHistoryReviewCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	c := assignmentHistoryReviewConfig()
	c.SourceDatabase = source.Name()
	c.TargetDatabase = target.Name()
	seedActor(t, tp, c.ActorID)
	sql := func(q string, args ...any) {
		t.Helper()
		if _, e := sp.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	execTarget := func(q string, args ...any) {
		t.Helper()
		if _, e := tp.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	created, due, submitted := c.CutoverAt.Add(-48*time.Hour), c.CutoverAt.Add(-24*time.Hour), c.CutoverAt.Add(-23*time.Hour)
	sql(`TRUNCATE public.cohorts,public.cohort_weeks,public.students,public.assignments CASCADE`)
	sql(`INSERT INTO public.cohorts(id,name,status,created_at) VALUES(1,'Private cohort','graduated',$1)`, created)
	sql(`INSERT INTO public.cohort_weeks(id,cohort_id,week_number,title,assignment_instructions,created_at,updated_at,assignment_due_date) VALUES(1,1,1,'Private assignment','Private instructions',$1,$1,$2)`, created, due)
	student := uuid.NewString()
	sql(`INSERT INTO public.students(id,username,first_name,last_name,email,password_hash,cohort_id) VALUES($1,'private-student','Private','Student','private@example.test','private-secret',1)`, student)
	// Outcome is preserved, not recalculated against an invented threshold.
	sql(`INSERT INTO public.assignments(id,student_id,week_id,github_url,status,admin_feedback,created_at,score,submission_file_keys,comment) VALUES($1,$2,1,'https://example.test/private-repo','passed',NULL,$3,40,'{"private-file"}','Private comment')`, c.Submissions[0].SourceID, student, submitted)
	refresh := func() {
		t.Helper()
		s, e := InspectAcademyAssignments(ctx, source.URL(), c.CutoverAt)
		if e != nil {
			t.Fatal(e)
		}
		c.SourceSHA256 = s.Snapshot.SHA256
	}
	refresh()
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	path, sigPath := filepath.Join(dir, "review.json"), filepath.Join(dir, "review.sig")
	if out, e := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); e != nil {
		t.Fatalf("build %v %s", e, out)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "KYBERN_IMPORT_") && !strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") {
			env = append(env, v)
		}
	}
	env = append(env, "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(pub), "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL="+target.URL()+"&default_transaction_read_only=on")
	fingerprint := func() string {
		t.Helper()
		var a, b string
		if e := sp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(w)::text v FROM public.cohort_weeks w UNION ALL SELECT row_to_json(s)::text FROM public.students s UNION ALL SELECT row_to_json(a)::text FROM public.assignments a) s`).Scan(&a); e != nil {
			t.Fatal(e)
		}
		if e := tp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(u)::text v FROM auth.users u UNION ALL SELECT row_to_json(a)::text FROM auth.role_assignments a UNION ALL SELECT row_to_json(p)::text FROM auth.role_permissions p UNION ALL SELECT row_to_json(a)::text FROM academy.assignments a UNION ALL SELECT row_to_json(s)::text FROM academy.assignment_submissions s UNION ALL SELECT row_to_json(g)::text FROM academy.assignment_grades g UNION ALL SELECT row_to_json(m)::text FROM academy.migration_approvals m UNION ALL SELECT row_to_json(r)::text FROM shared.import_runs r UNION ALL SELECT row_to_json(e)::text FROM shared.outbox_events e) s`).Scan(&b); e != nil {
			t.Fatal(e)
		}
		return a + b
	}
	run := func(success bool) AcademyAssignmentHistoryReport {
		t.Helper()
		raw, _ := json.Marshal(c)
		if e := os.WriteFile(path, raw, 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(sigPath, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))), 0600); e != nil {
			t.Fatal(e)
		}
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, "validate-academy-assignment-history", path, sigPath)
		cmd.Env = env
		out, e := cmd.CombinedOutput()
		if (e == nil) != success {
			t.Fatalf("success=%t err=%v output=%s", success, e, out)
		}
		if before != fingerprint() {
			t.Fatal("validation wrote source/target")
		}
		for _, secret := range []string{"Private", student, "private-file", "private-repo", c.ActorID} {
			if bytes.Contains(out, []byte(secret)) {
				t.Fatal("private output")
			}
		}
		var r AcademyAssignmentHistoryReport
		if success && json.Unmarshal(out, &r) != nil {
			t.Fatal("invalid report")
		}
		return r
	}
	run(false) // current actor lacks the explicit migration/assignment permissions
	execTarget(`INSERT INTO auth.permissions(permission_key,name) VALUES('academy.cohort.administer','Cohorts'),('academy.assignment.manage','Assignments') ON CONFLICT DO NOTHING`)
	execTarget(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key IN ('identity.legacy_import.apply','academy.cohort.administer','academy.assignment.manage','academy.legacy_approval.record') ON CONFLICT DO NOTHING`)
	r := run(true)
	if !r.HistoryReviewValidated || r.Status != "history_review_validated_read_only" || r.Definitions != 1 || r.Submissions != 1 || r.TerminalResults != 1 || r.LateSubmissions != 1 || r.FileManifestReviewRows != 1 || r.HistoricalAttributionReconstructed || r.HistoryImported || r.TargetWritten || r.EnrollmentVerified || r.FilesVerified || r.FullMigrationComplete {
		t.Fatalf("bad report %+v", r)
	}
	run(true)
	c.Definitions[0].SourceID = "2"
	run(false)
	c.Definitions[0].SourceID = "1"
	c.Submissions[0].SourceID = uuid.NewString()
	run(false)
	var sourceID string
	if e := sp.QueryRow(ctx, `SELECT id::text FROM public.assignments`).Scan(&sourceID); e != nil {
		t.Fatal(e)
	}
	c.Submissions[0].SourceID = sourceID
	sql(`UPDATE public.assignments SET comment='Changed private comment'`)
	run(false)
	refresh()
	run(true)
	sql(`UPDATE public.cohort_weeks SET assignment_due_date=$1`, c.CutoverAt.Add(time.Hour))
	refresh()
	run(false)
	sql(`UPDATE public.cohort_weeks SET assignment_due_date=$1,assignment_instructions=NULL`, due)
	refresh()
	run(false)
	sql(`UPDATE public.cohort_weeks SET assignment_instructions='Private instructions'; UPDATE public.assignments SET score=NULL`)
	refresh()
	run(false)
	sql(`UPDATE public.assignments SET score=40,created_at=NULL`)
	refresh()
	run(false)
	sql(`UPDATE public.assignments SET created_at=$1`, submitted)
	refresh()
	run(true)
	execTarget(`UPDATE auth.users SET status='suspended' WHERE id=$1::uuid`, c.ActorID)
	run(false)
	execTarget(`UPDATE auth.users SET status='active' WHERE id=$1::uuid`, c.ActorID)
	execTarget(`DELETE FROM auth.role_permissions WHERE permission_id=(SELECT id FROM auth.permissions WHERE permission_key='academy.assignment.manage')`)
	run(false)
}
