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

func TestFinancialSourceReconciliationCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	pool := source.OpenPool(t)
	cutover := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	at := cutover.Add(-time.Hour).Format(time.RFC3339Nano)
	student, waitlist, application, waitpay := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	sql := func(q string, args ...any) {
		t.Helper()
		if _, e := pool.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	sql(`TRUNCATE public.students,public.student_billing,public.payment_history,public.waitlist,public.waitlist_transactions,public.cohort_applications,public.cohorts CASCADE`)
	sql(`INSERT INTO public.cohorts(id,name,status,created_at) VALUES(1,'Private cohort','active',$1)`, at)
	sql(`INSERT INTO public.students(id,username,first_name,last_name,email,password_hash,cohort_id,created_at,status,is_manually_locked) VALUES($1,'private-student','Private','Student','private-student@example.test','private-secret',1,$2,'active',false)`, student, at)
	sql(`INSERT INTO public.student_billing(student_id,total_due,total_paid,billing_status) VALUES($1,20000,10000,'good_standing')`, student)
	sql(`INSERT INTO public.payment_history(id,student_id,amount_paid,gateway,reference_id,created_at) VALUES(1,$1,10000,'paystack','private-student-ref',$2)`, student, at)
	sql(`INSERT INTO public.waitlist(id,name,email,whatsapp_number,joined_at,total_amount_paid,deposit_paid) VALUES($1,'Private waitlist','private-waitlist@example.test','private-phone',$2,4000,true)`, waitlist, at)
	sql(`INSERT INTO public.waitlist_transactions(id,waitlist_id,amount,reference,created_at) VALUES($1,$2,4000,'private-waitlist-ref',$3)`, waitpay, waitlist, at)
	sql(`INSERT INTO public.cohort_applications(id,first_name,last_name,email,phone,role,goal,reference,payment_status,created_at) VALUES($1,'Private','Applicant','Private-Student@Example.test','private-phone','student','Private goal','private-student-ref','Paid',$2)`, application, at)
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	if out, e := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); e != nil {
		t.Fatalf("build: %v %s", e, out)
	}
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "KYBERN_IMPORT_") && !strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") {
			env = append(env, v)
		}
	}
	env = append(env, "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL=invalid-unused-target")
	fingerprint := func() string {
		t.Helper()
		var v string
		if e := pool.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(s)::text v FROM public.students s UNION ALL SELECT row_to_json(b)::text FROM public.student_billing b UNION ALL SELECT row_to_json(p)::text FROM public.payment_history p UNION ALL SELECT row_to_json(w)::text FROM public.waitlist w UNION ALL SELECT row_to_json(t)::text FROM public.waitlist_transactions t UNION ALL SELECT row_to_json(a)::text FROM public.cohort_applications a) s`).Scan(&v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	run := func(success bool) FinancialSourceReport {
		t.Helper()
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, "reconcile-financial-source", cutover.Format(time.RFC3339Nano))
		cmd.Env = env
		var out, diagnostics bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diagnostics
		e := cmd.Run()
		if (e == nil) != success {
			t.Fatalf("success=%t err=%v out=%s diagnostics=%s", success, e, &out, &diagnostics)
		}
		if before != fingerprint() {
			t.Fatal("source changed")
		}
		for _, private := range []string{student, waitlist, application, waitpay, "private-student@example.test", "private-student-ref", "private-secret", "Private goal", "private-phone"} {
			if strings.Contains(out.String()+diagnostics.String(), private) {
				t.Fatal("private source evidence exposed")
			}
		}
		var r FinancialSourceReport
		if success {
			if e := json.Unmarshal(out.Bytes(), &r); e != nil {
				t.Fatal(e)
			}
			if r.ProviderEvidenceVerified || r.ReviewedTuitionVerified || r.TargetCompared || r.FinanciallyReconciled || r.TargetWritten || r.FullMigrationComplete {
				t.Fatal("source report falsely approves financial migration")
			}
		} else if out.Len() != 0 {
			t.Fatal("partial report")
		}
		return r
	}
	r := run(true)
	if !r.SourceChecksPassed || !r.TotalsComplete || r.PaymentAmountMinor != 10000 || r.WaitlistAmountMinor != 4000 || r.PaidApplications != 1 || r.Snapshot.Rows != 2 || r.Currency != "NGN" {
		t.Fatalf("bad report %+v", r)
	}
	if r.Snapshot.SHA256 != run(true).Snapshot.SHA256 {
		t.Fatal("unstable snapshot hash")
	}
	sql(`UPDATE public.student_billing SET total_paid=9999`)
	if drift := run(true); drift.SourceChecksPassed || drift.Reasons["billing_ledger_total_mismatch"] != 1 || drift.Snapshot.SHA256 == r.Snapshot.SHA256 {
		t.Fatal("mutable total drift omitted")
	}
	sql(`UPDATE public.student_billing SET total_paid=10000`)
	sql(`UPDATE public.student_billing SET total_due=5000`)
	if run(true).Reasons["billing_overpayment"] != 1 {
		t.Fatal("overpayment omitted")
	}
	sql(`UPDATE public.student_billing SET total_due=20000`)
	sql(`UPDATE public.waitlist_transactions SET reference='private-student-ref'`)
	if duplicate := run(true); duplicate.Reasons["ledger_reference_duplicate"] != 1 || duplicate.Reasons["paid_application_payment_unresolved"] != 1 {
		t.Fatal("cross-ledger reference duplication omitted")
	}
	sql(`UPDATE public.waitlist_transactions SET reference='private-waitlist-ref'`)
	sql(`UPDATE public.cohort_applications SET email='other@example.test'`)
	if run(true).Reasons["application_payment_party_mismatch"] != 1 {
		t.Fatal("party mismatch omitted")
	}
	sql(`UPDATE public.cohort_applications SET email='private-student@example.test'`)
	sql(`UPDATE public.cohort_applications SET reference='unmatched-private-ref'`)
	if run(true).Reasons["paid_application_payment_unresolved"] != 1 {
		t.Fatal("missing payment evidence omitted")
	}
	sql(`UPDATE public.cohort_applications SET reference='private-student-ref'`)
	sql(`UPDATE public.payment_history SET gateway='manual'`)
	if m := run(true); m.ManualPayments != 1 || m.Reasons["manual_payment_evidence_required"] != 1 {
		t.Fatal("manual evidence obligation omitted")
	}
	sql(`UPDATE public.payment_history SET gateway='paystack'`)
	sql(`UPDATE public.payment_history SET created_at=$1`, cutover.Add(time.Second).Format(time.RFC3339Nano))
	if run(true).Reasons["payment_timestamp_invalid"] != 1 {
		t.Fatal("future ledger timestamp accepted")
	}
	sql(`UPDATE public.payment_history SET created_at=$1`, at)
	if os.Getenv("KYBERN_V1_TEST_MIGRATIONS_DIR") == "" {
		sql(`UPDATE public.payment_history SET amount_paid='1.5'`)
		if bad := run(true); bad.TotalsComplete || bad.Reasons["payment_amount_invalid"] != 1 {
			t.Fatal("invalid raw amount accepted")
		}
		sql(`UPDATE public.payment_history SET amount_paid='10000'`)
		sql(`UPDATE public.waitlist_transactions SET waitlist_id=$1`, uuid.NewString())
		if run(true).Reasons["waitlist_payment_party_missing"] != 1 {
			t.Fatal("orphan payment omitted")
		}
		sql(`UPDATE public.waitlist_transactions SET waitlist_id=$1`, waitlist)
	}
	sql(`UPDATE public.schema_migrations SET dirty=true`)
	run(false)
	sql(`UPDATE public.schema_migrations SET dirty=false`)
	sql(`TRUNCATE public.payment_history`)
	sql(`INSERT INTO public.payment_history(id,student_id,amount_paid,gateway,reference_id,created_at) SELECT n,$1,1,'paystack','bounded-'||n::text,$2 FROM generate_series(1,10001) n`, student, at)
	run(false)
}
