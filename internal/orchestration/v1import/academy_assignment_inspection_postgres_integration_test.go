package v1import

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAcademyAssignmentInspectionCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	pool := source.OpenPool(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	sql := func(q string, args ...any) {
		t.Helper()
		if _, e := pool.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	sql(`TRUNCATE public.cohorts,public.cohort_weeks,public.students,public.assignments CASCADE`)
	sql(`INSERT INTO public.cohorts(id,name,status,created_at) VALUES(1,'Private cohort','active',$1),(2,'Other private cohort','active',$1)`, at.Add(-48*time.Hour))
	sql(`INSERT INTO public.cohort_weeks(id,cohort_id,week_number,title,assignment_instructions,created_at,updated_at,assignment_due_date) VALUES(1,1,1,'Private week','Private instructions',$1,$1,$2),(2,1,2,'Submission only',NULL,$1,$1,NULL),(3,1,3,'Due only',NULL,$1,$1,$2)`, at.Add(-24*time.Hour), at.Add(time.Hour))
	student, submission := uuid.NewString(), uuid.NewString()
	sql(`INSERT INTO public.students(id,username,first_name,last_name,email,password_hash,cohort_id) VALUES($1,'private-student','Private','Student','private@example.test','private-secret',1)`, student)
	sql(`INSERT INTO public.assignments(id,student_id,week_id,github_url,status,admin_feedback,created_at,score,submission_file_keys,comment) VALUES($1,$2,2,'','pending','Private feedback',NULL,NULL,'{"private-object-key"}','Private comment')`, submission, student)
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	if out, e := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); e != nil {
		t.Fatalf("build: %v %s", e, out)
	}
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") && !strings.HasPrefix(v, "KYBERN_IMPORT_") {
			env = append(env, v)
		}
	}
	env = append(env, "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL=invalid-unused-target")
	fingerprint := func() string {
		t.Helper()
		var s string
		if e := pool.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(c)::text v FROM public.cohorts c UNION ALL SELECT row_to_json(w)::text FROM public.cohort_weeks w UNION ALL SELECT row_to_json(s)::text FROM public.students s UNION ALL SELECT row_to_json(a)::text FROM public.assignments a) s`).Scan(&s); e != nil {
			t.Fatal(e)
		}
		return s
	}
	run := func(success bool) AcademyAssignmentInspection {
		t.Helper()
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, "inspect-academy-assignments", at.Format(time.RFC3339Nano))
		cmd.Env = env
		var out, diagnostics bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diagnostics
		e := cmd.Run()
		if (e == nil) != success {
			t.Fatalf("success=%t error=%v out=%s diagnostics=%s", success, e, &out, &diagnostics)
		}
		if before != fingerprint() {
			t.Fatal("source changed")
		}
		for _, secret := range []string{"Private", student, submission, "private-object-key", "private@example.test", "private-secret"} {
			if strings.Contains(out.String()+diagnostics.String(), secret) {
				t.Fatal("private source content exposed")
			}
		}
		var r AcademyAssignmentInspection
		if success {
			if json.Unmarshal(out.Bytes(), &r) != nil {
				t.Fatal("invalid report")
			}
		} else if out.Len() != 0 {
			t.Fatal("partial report")
		}
		return r
	}
	r := run(true)
	if r.Snapshot.Rows != 1 || r.Cohorts != 2 || r.Weeks != 3 || r.Students != 1 || r.DefinitionCandidates != 2 || r.SubmissionOnlyDefinitions != 1 || r.MissingInstructions != 1 || r.MissingDueDates != 1 || r.DueDatesWithoutDefinition != 1 || r.FileManifestReviewRows != 1 || r.SubmissionTimestampFallbacks != 1 || r.InvalidSubmissionRows != 0 || r.Status != "review_required" || r.DefinitionsApproved || r.EnrollmentVerified || r.FilesVerified || r.TargetWritten || r.FullMigrationComplete {
		t.Fatalf("unexpected report %+v", r)
	}
	if r.Snapshot.SHA256 != run(true).Snapshot.SHA256 {
		t.Fatal("unstable checksum")
	}
	old := r.Snapshot.SHA256
	sql(`UPDATE public.assignments SET comment='Changed private comment'`)
	if r = run(true); r.Snapshot.SHA256 == old {
		t.Fatal("submission drift omitted")
	}
	old = r.Snapshot.SHA256
	sql(`UPDATE public.cohort_weeks SET assignment_instructions='Changed private instructions' WHERE id::text='1'`)
	if r = run(true); r.Snapshot.SHA256 == old {
		t.Fatal("definition drift omitted")
	}
	old = r.Snapshot.SHA256
	sql(`UPDATE public.students SET cohort_id=2`)
	if r = run(true); r.Snapshot.SHA256 == old || r.Reasons["submission_cohort_mismatch"] != 1 || r.InvalidSubmissionRows != 1 {
		t.Fatal("cross-cohort mismatch omitted")
	}
	sql(`UPDATE public.assignments SET status='passed',score=NULL,created_at=$1`, at.Add(time.Second))
	if r = run(true); r.GradeReviewRows != 1 || r.Reasons["terminal_score_missing"] != 1 || r.Reasons["submission_timestamp_invalid"] != 1 {
		t.Fatal("grade/timestamp review omitted")
	}
	sql(`UPDATE public.assignments SET score=101`)
	if r = run(true); r.Reasons["score_out_of_range"] != 1 {
		t.Fatal("invalid score omitted")
	}
	// The generic inventory fixture deliberately permits malformed references;
	// real V1 constraints independently prohibit these shapes.
	if os.Getenv("KYBERN_V1_TEST_MIGRATIONS_DIR") == "" {
		sql(`INSERT INTO public.assignments SELECT * FROM public.assignments`)
		if r = run(true); r.RepeatedStudentWeekRows != 1 || r.Reasons["submission_id_invalid_or_duplicate"] != 1 {
			t.Fatal("duplicate omitted")
		}
		sql(`UPDATE public.assignments SET week_id='999',student_id='missing'`)
		if r = run(true); r.Reasons["submission_week_missing"] != 2 || r.Reasons["submission_student_missing"] != 2 {
			t.Fatal("orphan omitted")
		}
	}
	sql(`UPDATE public.schema_migrations SET dirty=true`)
	run(false)
	sql(`UPDATE public.schema_migrations SET dirty=false; ALTER TABLE public.assignments ADD COLUMN unexpected TEXT`)
	run(false)
	sql(`ALTER TABLE public.assignments DROP COLUMN unexpected; UPDATE public.cohort_weeks SET assignment_instructions=repeat('x',1048577) WHERE id::text='1'`)
	run(false)
	sql(`UPDATE public.cohort_weeks SET assignment_instructions=NULL; DELETE FROM public.assignments; DELETE FROM public.students; DELETE FROM public.cohort_weeks`)
	if empty := run(true); empty.Snapshot.Rows != 0 || empty.DefinitionCandidates != 0 || empty.FullMigrationComplete {
		t.Fatal("empty source falsely ready")
	}
	sql(`INSERT INTO public.cohort_weeks(id,cohort_id,week_number,title) SELECT n,1,n,'Bounded' FROM generate_series(1,10001) n`)
	run(false)
	sql(`DELETE FROM public.cohort_weeks WHERE id::int>80; UPDATE public.cohort_weeks SET assignment_instructions=repeat('x',900000)`)
	run(false) // Each row fits, but the total exceeds 64 MiB.
}
