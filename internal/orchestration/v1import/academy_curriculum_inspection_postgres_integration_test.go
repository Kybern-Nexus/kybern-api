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
)

func TestAcademyCurriculumInspectionCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	pool := source.OpenPool(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	// This is an automatically created test database, never operational V1.
	if _, err := pool.Exec(ctx, `TRUNCATE public.cohorts,public.cohort_weeks CASCADE; INSERT INTO public.cohorts(id,name,status,created_at) VALUES(1,'Private cohort','active',now()-interval '3 hour'),(2,'Empty cohort','active',now()-interval '3 hour'); INSERT INTO public.cohort_weeks(id,cohort_id,week_number,title,materials,transcript,recording_url,assignment_instructions,assignment_due_date,created_at,updated_at) VALUES(1,1,1,'Private week','[{"title":"Private guide","url":"https://example.test/private-guide"}]','private transcript','https://example.test/recording','private instructions',now(),NULL,NULL),(2,1,3,'Later week','[{"title":"bad","url":"http://example.test"}]',NULL,NULL,NULL,NULL,now()-interval '2 hour',now()-interval '2 hour')`); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	env := []string{}
	for _, s := range os.Environ() {
		if !strings.HasPrefix(s, "KYBERN_V1_DATABASE_URL=") && !strings.HasPrefix(s, "KYBERN_IMPORT_") {
			env = append(env, s)
		}
	}
	env = append(env, "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL=invalid-unused-target")
	fingerprint := func() string {
		t.Helper()
		var s string
		if err := pool.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(w)::text v FROM public.cohort_weeks w UNION ALL SELECT row_to_json(c)::text FROM public.cohorts c) x`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	run := func(success bool) AcademyCurriculumInspection {
		t.Helper()
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, "inspect-academy-curriculum", at.Format(time.RFC3339Nano))
		cmd.Env = env
		var out, diagnostics bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diagnostics
		err := cmd.Run()
		if (err == nil) != success {
			t.Fatalf("success %t err %v out %s errors %s", success, err, out.String(), diagnostics.String())
		}
		if before != fingerprint() {
			t.Fatal("source changed")
		}
		for _, secret := range []string{"Private week", "Private cohort", "private transcript", "private instructions", "private-guide"} {
			if strings.Contains(out.String()+diagnostics.String(), secret) {
				t.Fatal("content exposed")
			}
		}
		var r AcademyCurriculumInspection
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
	if r.Snapshot.Rows != 2 || r.Cohorts != 2 || r.EmptyCohorts != 1 || r.NoncontiguousCohorts != 1 || r.MaterialEntries != 2 || r.InvalidMaterialEntries != 1 || r.InvalidWeeks != 1 || r.CreatedAtFallbacks != 1 || r.UpdatedAtFallbacks != 1 || r.TranscriptArchiveRows != 1 || r.RecordingReviewRows != 1 || r.AssignmentReviewRows != 1 || r.DueDateReviewRows != 1 || r.Status != "review_required" || r.TargetWritten || r.CurriculumApproved || r.ArchiveMaterialized || r.FullMigrationComplete {
		t.Fatalf("report %+v", r)
	}
	if r.Snapshot.SHA256 != run(true).Snapshot.SHA256 {
		t.Fatal("unstable hash")
	}
	if _, err := pool.Exec(ctx, `UPDATE public.cohort_weeks SET transcript='changed private transcript' WHERE id::text='1'`); err != nil {
		t.Fatal(err)
	}
	if r.Snapshot.SHA256 == run(true).Snapshot.SHA256 {
		t.Fatal("archive drift not bound")
	}
	r = run(true)
	if _, err := pool.Exec(ctx, `UPDATE public.cohorts SET created_at=created_at-interval '1 hour' WHERE id::text='1'`); err != nil {
		t.Fatal(err)
	}
	if r.Snapshot.SHA256 == run(true).Snapshot.SHA256 {
		t.Fatal("fallback parent drift not bound")
	}
	if _, err := pool.Exec(ctx, `UPDATE public.schema_migrations SET dirty=true`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := pool.Exec(ctx, `UPDATE public.schema_migrations SET dirty=false; ALTER TABLE public.cohort_weeks ADD COLUMN unexpected TEXT`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := pool.Exec(ctx, `ALTER TABLE public.cohort_weeks DROP COLUMN unexpected; UPDATE public.cohort_weeks SET transcript=repeat('x',1048577) WHERE id::text='1'`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := pool.Exec(ctx, `TRUNCATE public.cohort_weeks CASCADE`); err != nil {
		t.Fatal(err)
	}
	r = run(true)
	if r.Snapshot.Rows != 0 || r.EmptyCohorts != 2 || r.Status != "review_required" {
		t.Fatal("empty source overclaimed")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO public.cohort_weeks(id,cohort_id,week_number,title,materials) SELECT n,1,n,'Bounded fixture','[]' FROM generate_series(1,10001) n`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := pool.Exec(ctx, `TRUNCATE public.cohort_weeks CASCADE; INSERT INTO public.cohort_weeks(id,cohort_id,week_number,title,materials,transcript) SELECT n,1,n,'Bounded fixture','[]',repeat('x',1000000) FROM generate_series(1,68) n`); err != nil {
		t.Fatal(err)
	}
	run(false)
}
