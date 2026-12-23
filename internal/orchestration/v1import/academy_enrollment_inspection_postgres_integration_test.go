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

func TestAcademyEnrollmentInspectionCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	pool := source.OpenPool(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	student := uuid.NewString()
	secondStudent := uuid.NewString()
	for _, setup := range []struct {
		query string
		args  []any
	}{
		{`TRUNCATE public.payment_history,public.student_billing,public.students,public.cohorts CASCADE`, nil},
		{`INSERT INTO public.cohorts(id,name,status,created_at) VALUES(1,'Private cohort','active',$1)`, []any{at.Add(-time.Hour)}},
		{`INSERT INTO public.students(id,first_name,last_name,email,password_hash,username,cohort_id,status,created_at,is_manually_locked) VALUES
			($2,'Private','Student','private@example.test','private-hash','private-student',1,'active',$1,false),
			($3,'Private','Second','private-second@example.test','private-hash','private-second',1,'suspended',$1,true)`, []any{at.Add(-time.Hour), student, secondStudent}},
		{`INSERT INTO public.student_billing(student_id,billing_status) VALUES($1,'good_standing')`, []any{student}},
		{`INSERT INTO public.payment_history(student_id,amount_paid,gateway,reference_id,created_at) VALUES($1,1000,'paystack','private-reference',$2)`, []any{student, at.Add(-time.Hour).Format(time.RFC3339Nano)}},
	} {
		if _, err := pool.Exec(ctx, setup.query, setup.args...); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	env := []string{}
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "KYBERN_V1_DATABASE_URL=") && !strings.HasPrefix(value, "KYBERN_IMPORT_") {
			env = append(env, value)
		}
	}
	env = append(env, "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL=unused")
	fingerprint := func() string {
		t.Helper()
		var value string
		if err := pool.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(s)::text v FROM public.students s UNION ALL SELECT row_to_json(b)::text FROM public.student_billing b UNION ALL SELECT row_to_json(p)::text FROM public.payment_history p) rows`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	run := func(ok bool) AcademyEnrollmentInspection {
		t.Helper()
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, "inspect-academy-enrollments", at.Format(time.RFC3339Nano))
		cmd.Env = env
		var out, diagnostics bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diagnostics
		err := cmd.Run()
		if (err == nil) != ok {
			t.Fatalf("success=%t error=%v out=%s diagnostics=%s", ok, err, out.String(), diagnostics.String())
		}
		if before != fingerprint() {
			t.Fatal("source changed")
		}
		if strings.Contains(out.String()+diagnostics.String(), student) || strings.Contains(out.String(), "Private cohort") {
			t.Fatal("private source content exposed")
		}
		var report AcademyEnrollmentInspection
		if ok {
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
		} else if out.Len() != 0 {
			t.Fatal("partial report")
		}
		return report
	}
	r := run(true)
	if r.Students != 2 || r.BillingRecords != 1 || r.PaymentHistoryRows != 1 || r.ActiveStudents != 1 || r.NonActiveStudents != 1 || r.ManuallyLockedStudents != 1 || r.StudentsWithoutBilling != 1 || r.EnrollmentImportReady || r.BillingReconciled || r.StudentRolesAssigned || r.TargetWritten || r.FullMigrationComplete || r.Status != "review_required" {
		t.Fatalf("unexpected report %+v", r)
	}
	if r.Snapshot.SHA256 != run(true).Snapshot.SHA256 {
		t.Fatal("unstable checksum")
	}
	if _, err := pool.Exec(ctx, `UPDATE public.students SET status='unknown' WHERE id=$1`, student); err != nil {
		t.Fatal(err)
	}
	if drift := run(true); drift.Snapshot.SHA256 == r.Snapshot.SHA256 || drift.UnknownStudentStatus != 1 {
		t.Fatalf("relationship/status drift omitted %+v", drift)
	}
	if _, err := pool.Exec(ctx, `UPDATE public.students SET status='graduated' WHERE id=$1`, student); err != nil {
		t.Fatal(err)
	}
	if got := run(true); got.GraduatedStudents != 1 || got.UnknownStudentStatus != 0 ||
		got.Reasons["historical_graduation_review_required"] != 1 || got.EnrollmentImportReady || got.TargetWritten {
		t.Fatalf("graduation should be recognized but not imported or activated: %+v", got)
	}
	// The generic fixture deliberately permits a broken foreign key. The real
	// V1 schema independently prevents this shape, so its behavior is covered
	// by the real-schema test above without corrupting that source fixture.
	if os.Getenv("KYBERN_V1_TEST_MIGRATIONS_DIR") == "" {
		if _, err := pool.Exec(ctx, `UPDATE public.students SET cohort_id='missing' WHERE id=$1`, student); err != nil {
			t.Fatal(err)
		}
		if drift := run(true); drift.InvalidRelationships != 1 {
			t.Fatalf("relationship drift omitted %+v", drift)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE public.schema_migrations SET dirty=true`); err != nil {
		t.Fatal(err)
	}
	run(false)
}
