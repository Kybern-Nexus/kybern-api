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

func TestAcademyCohortInspectionCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	pool := source.OpenPool(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	// Real V1 migrations seed cohort weeks referencing the default cohort. Clear
	// only this automatically created temporary fixture, never the V1 database.
	if _, err := pool.Exec(ctx, `TRUNCATE public.cohorts CASCADE; INSERT INTO public.cohorts(id,name,status,created_at,telegram_chat_id) VALUES('1','Private cohort one','active',now()-interval '2 hour','private-routing-value'),('2','Cohort two','onboarding',now()-interval '2 hour',NULL),('3','Cohort three','graduated',now()-interval '2 hour',NULL),('4','Cohort four','unexpected',now()+interval '1 day',NULL)`); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); err != nil {
		t.Fatalf("build %v %s", err, out)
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
		if err := pool.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(row_to_json(t)::text,E'\n' ORDER BY row_to_json(t)::text),'')) FROM public.cohorts t`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	run := func(want bool) AcademyCohortInspection {
		t.Helper()
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, "inspect-academy-cohorts", at.Format(time.RFC3339Nano))
		cmd.Env = env
		var out, diagnostics bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diagnostics
		err := cmd.Run()
		if (err == nil) != want {
			t.Fatalf("success=%t err=%v output=%s errors=%s", want, err, out.String(), diagnostics.String())
		}
		if fingerprint() != before {
			t.Fatal("source changed")
		}
		if strings.Contains(out.String()+diagnostics.String(), "private-routing-value") || strings.Contains(out.String(), "Private cohort one") {
			t.Fatal("source fields exposed")
		}
		var report AcademyCohortInspection
		if want {
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
		} else if out.Len() != 0 {
			t.Fatal("partial snapshot exposed on failure")
		}
		return report
	}
	r := run(true)
	if r.Snapshot.Rows != 4 || r.Onboarding != 1 || r.Active != 1 || r.Graduated != 1 || r.UnknownStatus != 1 || r.InvalidCohorts != 1 || r.RoutingArchiveRows != 1 || r.ArchiveMaterialized || r.TargetWritten || r.FullMigrationComplete || r.Status != "review_required" {
		t.Fatalf("report %+v", r)
	}
	if r.Snapshot.SHA256 != run(true).Snapshot.SHA256 {
		t.Fatal("unstable snapshot")
	}
	if _, err := pool.Exec(ctx, `UPDATE public.cohorts SET telegram_chat_id='changed-routing' WHERE id::text='1'`); err != nil {
		t.Fatal(err)
	}
	if r.Snapshot.SHA256 == run(true).Snapshot.SHA256 {
		t.Fatal("archive input not bound to snapshot")
	}
	if _, err := pool.Exec(ctx, `UPDATE public.schema_migrations SET dirty=true`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := pool.Exec(ctx, `UPDATE public.schema_migrations SET dirty=false; ALTER TABLE public.cohorts ADD COLUMN unexpected TEXT`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := pool.Exec(ctx, `ALTER TABLE public.cohorts DROP COLUMN unexpected; DELETE FROM public.cohorts`); err != nil {
		t.Fatal(err)
	}
	if r := run(true); r.Snapshot.Rows != 0 || r.Status != "review_required" {
		t.Fatal("empty source overclaimed readiness")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO public.cohorts(id,name,status,created_at) SELECT n,'Bounded fixture','active',now()-interval '2 hour' FROM generate_series(1,10001) n`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := pool.Exec(ctx, `DELETE FROM public.cohorts; ALTER TABLE public.cohorts ALTER COLUMN name TYPE TEXT; INSERT INTO public.cohorts(id,name,status,created_at) VALUES('1',repeat('x',4097),'active',now()-interval '2 hour')`); err != nil {
		t.Fatal(err)
	}
	run(false)
}
