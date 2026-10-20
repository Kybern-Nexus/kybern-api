package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/google/uuid"
)

// Called by the shared real Identity/catalogue import fixture; synthetic target
// rows or hand-created destination mappings are deliberately not used.
func testFinancialPlanCLI(t *testing.T, c FinancialTuitionReview, created time.Time, binary string, env []string, sp, tp *database.Pool, apply ...string) {
	t.Helper()
	ctx := t.Context()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	env = append([]string{}, env...)
	sourceURL := ""
	for i, v := range env {
		if strings.HasPrefix(v, "KYBERN_IMPORT_REVIEW_KEY=") {
			env[i] = "KYBERN_IMPORT_REVIEW_KEY=" + base64.StdEncoding.EncodeToString(pub)
		}
		if strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") {
			sourceURL = strings.TrimPrefix(v, "KYBERN_V1_DATABASE_URL=")
		}
	}
	evidence := FinancialEvidenceDocument{Version: 1, Scope: "normalized_legacy_payment_evidence", Rows: []billing.LegacyPaymentEvidence{{SourceTable: "payment_history", SourceID: "1", Kind: "paystack", Reference: "private-payment-ref", AmountMinor: 10000, Currency: billing.CurrencyNGN, PayerEmailKey: "private-student@example.test", SettledAt: created, Status: "success", ProviderTransactionID: "private-provider-1", EvidenceRef: "finance/provider-1"}}}
	plan := FinancialPlanReview{Config: c.Config, ReviewedAt: time.Now().Add(-time.Millisecond), Obligations: []billing.LegacyObligationProposal{{SourceStudentID: c.Students[0].SourceID, AmountDueMinor: 20000, Currency: billing.CurrencyNGN, CreatedAt: created, EvidenceRef: "finance/obligation"}}, Allocations: []billing.LegacyAllocationProposal{{SourceTable: "payment_history", SourceID: "1", Disposition: "allocate", SourceStudentID: c.Students[0].SourceID, EvidenceRef: "finance/allocation"}}}
	plan.Scope = FinancialPlanScope
	dir := t.TempDir()
	paths := []string{}
	for _, name := range []string{"plan.json", "plan.sig", "payment.json", "payment.sig", "evidence.json", "tuition.json", "tuition.sig"} {
		paths = append(paths, filepath.Join(dir, name))
	}
	writeFile := func(path string, data []byte) {
		t.Helper()
		if e := os.WriteFile(path, data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	sha := func(raw []byte) string { d := sha256.Sum256(raw); return hex.EncodeToString(d[:]) }
	write := func() {
		t.Helper()
		eraw, _ := json.Marshal(evidence)
		p := FinancialEvidenceReview{Config: c.Config, ReviewedAt: c.ReviewedAt, EvidenceSHA256: sha(eraw)}
		p.Scope = FinancialEvidenceScope
		p.Version = evidence.Version
		if evidence.Version >= 3 {
			rawReference, err := base64.StdEncoding.DecodeString(evidence.ReferenceReview)
			if err != nil {
				t.Fatal(err)
			}
			p.ReferenceReviewSHA256 = sha(rawReference)
		}
		praw, _ := json.Marshal(p)
		traw, _ := json.Marshal(c)
		plan.PaymentReviewSHA256 = sha(praw)
		plan.TuitionReviewSHA256 = sha(traw)
		raw, _ := json.Marshal(plan)
		for i, data := range [][]byte{raw, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))), praw, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, praw))), eraw, traw, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, traw)))} {
			writeFile(paths[i], data)
		}
	}
	fingerprint := func() string {
		t.Helper()
		var a, b string
		if e := sp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(s)::text v FROM public.students s UNION ALL SELECT row_to_json(b)::text FROM public.student_billing b UNION ALL SELECT row_to_json(p)::text FROM public.payment_history p UNION ALL SELECT row_to_json(w)::text FROM public.waitlist w UNION ALL SELECT row_to_json(t)::text FROM public.waitlist_transactions t) s`).Scan(&a); e != nil {
			t.Fatal(e)
		}
		if e := tp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(u)::text v FROM auth.users u UNION ALL SELECT row_to_json(p)::text FROM auth.role_permissions p UNION ALL SELECT row_to_json(c)::text FROM academy.courses c UNION ALL SELECT row_to_json(e)::text FROM academy.enrollments e UNION ALL SELECT row_to_json(p)::text FROM billing.payments p UNION ALL SELECT row_to_json(t)::text FROM billing.transactions t UNION ALL SELECT row_to_json(r)::text FROM billing.receipts r UNION ALL SELECT row_to_json(p)::text FROM billing.installment_plans p UNION ALL SELECT row_to_json(i)::text FROM billing.installments i UNION ALL SELECT row_to_json(l)::text FROM academy.enrollment_payment_locks l UNION ALL SELECT row_to_json(o)::text FROM shared.outbox_events o) s`).Scan(&b); e != nil {
			t.Fatal(e)
		}
		return a + b
	}
	run := func(success bool) FinancialPlanReport {
		t.Helper()
		before := fingerprint()
		args := append([]string{"validate-financial-plan"}, paths...)
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Env = env
		var out, diag bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diag
		e := cmd.Run()
		if (e == nil) != success {
			t.Fatalf("success=%t error=%v output=%s diag=%s", success, e, &out, &diag)
		}
		if before != fingerprint() {
			t.Fatal("plan changed database")
		}
		for _, private := range []string{c.ActorID, c.Students[0].SourceID, c.Students[0].UserID, c.Students[0].CourseID, "private-payment-ref", "private-student@example.test", "private-provider-1", "finance/obligation", "finance/historical-schedule", "finance/lock", "KYBERN-HISTORICAL-001", "finance/historical-receipt", "export-row/17", "fee-row/17", "waitlist-row/9", "waitlist-fee-row/9", sha([]byte("restricted-provider-export")), sha([]byte("restricted-provider-fee-record")), sha([]byte("restricted-waitlist-provider-export")), sha([]byte("restricted-waitlist-fee-record")), billing.LegacyReissueReceiptNumber(c.SourceDatabase, evidence.Rows[0])} {
			if strings.Contains(out.String()+diag.String(), private) {
				t.Fatal("private plan leaked")
			}
		}
		var r FinancialPlanReport
		if out.Len() > 0 {
			if e := json.Unmarshal(out.Bytes(), &r); e != nil {
				t.Fatal(e)
			}
			if r.ExternalAuthenticityVerified || r.InstallmentsVerified || r.ReceiptsVerified || r.TargetCompared || r.FinanciallyReconciled || r.TargetWritten || r.FullMigrationComplete {
				t.Fatal("false readiness claim")
			}
		}
		if success && !r.PlanValidated {
			t.Fatal("missing validation flag")
		}
		return r
	}
	write()
	r := run(true)
	if r.Obligations != 1 || r.AllocatedPayments != 1 || r.HeldStudents != 1 || r.Partial != 1 {
		t.Fatalf("bad counts %+v", r)
	}
	run(true)
	saved := plan.Obligations[0]
	plan.Obligations[0].AmountDueMinor++
	write()
	run(false)
	plan.Obligations[0] = saved
	plan.Obligations[0].CreatedAt = created.Add(time.Second)
	write()
	run(false)
	plan.Obligations[0] = saved
	alloc := plan.Allocations[0]
	plan.Allocations[0].SourceStudentID = c.Students[1].SourceID
	write()
	run(false)
	plan.Allocations[0] = alloc
	cutoff := plan.CutoverAt
	plan.CutoverAt = plan.CutoverAt.Add(-time.Second)
	write()
	run(false)
	plan.CutoverAt = cutoff
	write()
	raw, _ := os.ReadFile(paths[2])
	writeFile(paths[2], append(raw, byte(' ')))
	run(false)
	write()
	if _, e := tp.Exec(ctx, `DELETE FROM auth.role_permissions WHERE permission_id=(SELECT id FROM auth.permissions WHERE permission_key='billing.payment.record')`); e != nil {
		t.Fatal(e)
	}
	run(false)
	if _, e := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='billing.payment.record' ON CONFLICT DO NOTHING`); e != nil {
		t.Fatal(e)
	}
	// Version 2 requires explicit re-signing and does not upgrade v1 approvals.
	plan.Version = 2
	secondDue := created.AddDate(0, 0, 30)
	plan.InstallmentDecisions = []billing.LegacyInstallmentDecision{{SourceStudentID: c.Students[0].SourceID, Disposition: "installments", EvidenceRef: "finance/historical-schedule", Plan: &billing.LegacyInstallmentSchedule{InitialAmountMinor: 10000, IntervalDays: 30, GraceDays: 3, CohortStartsAt: created, ActivatedAt: &created, Installments: []billing.LegacyInstallmentRow{{Sequence: 1, AmountDueMinor: 10000, DueAt: &created, PaidAt: &created}, {Sequence: 2, AmountDueMinor: 10000, DueAt: &secondDue}}}}}
	write()
	if r := run(true); !r.InstallmentReviewValidated || r.ActiveInstallmentPlans != 1 || r.InstallmentPlans != 1 {
		t.Fatalf("missing schedule counts %+v", r)
	}
	run(true)
	plan.InstallmentDecisions[0].Plan.InitialAmountMinor = 15000
	// Version 3 explicitly reviews historical receipts versus new reissues.
	plan.Version = 3
	plan.InstallmentDecisions[0].Plan.InitialAmountMinor = 10000
	plan.ReceiptDecisions = []billing.LegacyReceiptDecision{{SourceTable: "payment_history", SourceID: "1", Disposition: "historical", Number: "KYBERN-HISTORICAL-001", AmountMinor: 10000, Currency: billing.CurrencyNGN, IssuedAt: &created, EvidenceRef: "finance/historical-receipt"}}
	write()
	if r := run(true); !r.ReceiptReviewValidated || r.HistoricalReceipts != 1 {
		t.Fatalf("missing receipt review %+v", r)
	}
	testFinancialWriteIntentCLI(t, c, plan, binary, env, paths, priv, sp, tp)
	run(true)
	// Fee evidence changes exact prerequisite bytes: renew the review, plan and
	// independently signed intent, never mutate an existing approval in place.
	evidence.Version = 2
	fee := int64(150)
	evidence.Rows[0].FeeMinor, evidence.Rows[0].FeeEvidenceRef = &fee, "finance/provider-fee"
	if len(apply) > 0 && apply[0] == "full" {
		if _, err := sp.Exec(ctx, `UPDATE public.payment_history SET amount_paid=20000 WHERE id::text='1'`); err != nil {
			t.Fatal(err)
		}
		if _, err := sp.Exec(ctx, `UPDATE public.student_billing SET total_paid=20000,billing_status='paid_in_full' WHERE student_id=$1`, c.Students[0].SourceID); err != nil {
			t.Fatal(err)
		}
		evidence.Rows[0].AmountMinor = 20000
		plan.ReceiptDecisions[0].AmountMinor = 20000
		plan.InstallmentDecisions[0] = billing.LegacyInstallmentDecision{SourceStudentID: c.Students[0].SourceID, Disposition: "full_payment", EvidenceRef: "finance/full-payment"}
		fs, err := ReconcileFinancialSource(ctx, sourceURL, c.CutoverAt)
		if err != nil {
			t.Fatal(err)
		}
		c.SourceRows, c.SourceSHA256 = fs.Snapshot.Rows, fs.Snapshot.SHA256
		plan.SourceRows, plan.SourceSHA256 = c.SourceRows, c.SourceSHA256
		es, err := InspectAcademyEnrollments(ctx, sourceURL, c.CutoverAt)
		if err != nil {
			t.Fatal(err)
		}
		c.EnrollmentSourceRows, c.EnrollmentSourceSHA256 = es.Snapshot.Rows, es.Snapshot.SHA256
	}
	if len(apply) > 0 && apply[0] == "reissue" {
		plan.ReceiptDecisions[0].Disposition = "reissue"
		plan.ReceiptDecisions[0].Number = billing.LegacyReissueReceiptNumber(c.SourceDatabase, evidence.Rows[0])
		plan.ReceiptDecisions[0].IssuedAt = nil
	}
	write()
	run(true)
	testFinancialWriteIntentCLI(t, c, plan, binary, env, paths, priv, sp, tp, apply...)
	if len(apply) > 0 {
		return
	}
	// Version 4 consumes only the rows selected by the signed duplicate-review
	// chain and rechecks that chain from the compiled plan CLI.
	oldEvidence, oldPlanVersion := evidence, plan.Version
	refConfig := c.Config
	refConfig.Version, refConfig.Scope = 1, Scope
	reference := FinancialReferenceReview{Config: refConfig, ReviewedAt: c.ReviewedAt.Add(-time.Second)}
	reference.Scope = FinancialReferenceScope
	referenceRaw, _ := json.Marshal(reference)
	evidence.Version = 3
	evidence.ReferenceReview = base64.StdEncoding.EncodeToString(referenceRaw)
	evidence.ReferenceSignature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, referenceRaw))
	plan.Version = 4
	write()
	if r := run(true); !r.ReceiptReviewValidated || r.HistoricalReceipts != 1 {
		t.Fatalf("signed version-4 financial plan rejected: %+v", r)
	}
	testFinancialWriteIntentCLI(t, c, plan, binary, env, paths, priv, sp, tp)
	evidence, plan.Version = oldEvidence, oldPlanVersion
	write()
	run(true)
	plan.ReceiptDecisions[0].AmountMinor++
	write()
	run(false)
	plan.ReceiptDecisions[0].AmountMinor = 10000
	plan.ReceiptDecisions[0].IssuedAt = &plan.ReviewedAt
	write()
	run(false) // historical receipt cannot be after cutover
	plan.ReceiptDecisions[0].Disposition = "reissue"
	plan.ReceiptDecisions[0].Number = billing.LegacyReissueReceiptNumber(c.SourceDatabase, evidence.Rows[0])
	plan.ReceiptDecisions[0].IssuedAt = nil
	write()
	if r := run(true); r.ProposedReissues != 1 {
		t.Fatal("reissue not distinguished")
	}
	plan.ReceiptDecisions[0].IssuedAt = &created
	write()
	run(false) // new receipt cannot pretend to be historical
	plan.ReceiptDecisions[0] = billing.LegacyReceiptDecision{SourceTable: "payment_history", SourceID: "1", Disposition: "hold", HoldReason: "receipt_evidence_missing", EvidenceRef: "finance/held-receipt"}
	write()
	if r := run(true); r.HeldReceipts != 1 || !r.ReceiptReviewValidated || r.ReceiptsVerified {
		t.Fatal("receipt hold lost")
	}
	// An existing target number must be reconciled, never silently reused.
	pid, tid := uuid.NewString(), uuid.NewString()
	if _, err := tp.Exec(ctx, `INSERT INTO billing.payments(id,payer_user_id,purpose,subject_id,amount_due_minor,currency,status_changed_at,created_at,updated_at) VALUES($1,$2,'academy_enrollment',$3,10000,'NGN',$4,$4,$4)`, pid, c.Students[0].UserID, uuid.NewString(), created); err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Exec(ctx, `INSERT INTO billing.transactions(id,payment_id,provider,provider_reference,provider_transaction_id,channel,amount_minor,currency,status,status_changed_at,succeeded_at,created_at,updated_at) VALUES($1,$2,'manual','fixture-receipt-collision','fixture-manual','legacy_import',10000,'NGN','succeeded',$3,$3,$3,$3)`, tid, pid, created); err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Exec(ctx, `INSERT INTO billing.receipts(number,payment_id,transaction_id,amount_minor,currency,issued_at,created_at) VALUES('KYBERN-HISTORICAL-001',$1,$2,10000,'NGN',$3,$3)`, pid, tid, created); err != nil {
		t.Fatal(err)
	}
	plan.ReceiptDecisions[0] = billing.LegacyReceiptDecision{SourceTable: "payment_history", SourceID: "1", Disposition: "historical", Number: "KYBERN-HISTORICAL-001", AmountMinor: 10000, Currency: billing.CurrencyNGN, IssuedAt: &created, EvidenceRef: "finance/historical-receipt"}
	write()
	run(false)
	plan.Version = 2
	plan.ReceiptDecisions = nil
	plan.InstallmentDecisions[0].Plan.InitialAmountMinor = 15000
	plan.InstallmentDecisions[0].Plan.ActivatedAt = nil
	plan.InstallmentDecisions[0].Plan.Installments = []billing.LegacyInstallmentRow{{Sequence: 1, AmountDueMinor: 15000}, {Sequence: 2, AmountDueMinor: 5000}}
	write()
	if r := run(true); r.PendingInstallmentPlans != 1 {
		t.Fatal("partial initial contribution should stay pending")
	}
	plan.InstallmentDecisions[0].Plan.InitialAmountMinor = 10000
	plan.InstallmentDecisions[0].Plan.ActivatedAt = &created
	plan.InstallmentDecisions[0].Plan.Installments = []billing.LegacyInstallmentRow{{Sequence: 1, AmountDueMinor: 10000, DueAt: &created, PaidAt: &created}, {Sequence: 2, AmountDueMinor: 10000, DueAt: &secondDue}}
	plan.InstallmentDecisions[0].Plan.Installments[1].DueAt = &created
	write()
	run(false)
	plan.InstallmentDecisions[0].Plan.Installments[1].DueAt = &secondDue
	plan.InstallmentDecisions[0].Plan.ActivatedAt = nil
	write()
	run(false)
	plan.InstallmentDecisions[0].Disposition = "hold"
	plan.InstallmentDecisions[0].HoldReason = "schedule_evidence_missing"
	plan.InstallmentDecisions[0].Plan = nil
	write()
	if r := run(true); !r.InstallmentReviewValidated || r.HeldInstallmentDecisions != 1 || r.InstallmentsVerified {
		t.Fatal("hold lost")
	}
	// Historical lock evidence is bound to a concrete uncovered overdue row.
	old := c.CutoverAt.AddDate(0, 0, -60)
	oldDue := old.AddDate(0, 0, 30)
	overdue := oldDue.AddDate(0, 0, 4)
	if _, e := sp.Exec(ctx, `UPDATE public.payment_history SET created_at=$1`, old.Format(time.RFC3339Nano)); e != nil {
		t.Fatal(e)
	}
	if _, e := sp.Exec(ctx, `UPDATE public.student_billing SET billing_status='payment_locked' WHERE student_id=$1`, c.Students[0].SourceID); e != nil {
		t.Fatal(e)
	}
	evidence.Rows[0].SettledAt = old
	plan.Obligations[0].CreatedAt = old
	refreshScheduleSource := func() {
		t.Helper()
		s, err := ReconcileFinancialSource(ctx, sourceURL, c.CutoverAt)
		if err != nil {
			t.Fatal(err)
		}
		c.SourceRows, c.SourceSHA256 = s.Snapshot.Rows, s.Snapshot.SHA256
		plan.SourceRows, plan.SourceSHA256 = c.SourceRows, c.SourceSHA256
		en, err := InspectAcademyEnrollments(ctx, sourceURL, c.CutoverAt)
		if err != nil {
			t.Fatal(err)
		}
		c.EnrollmentSourceRows, c.EnrollmentSourceSHA256 = en.Snapshot.Rows, en.Snapshot.SHA256
	}
	refreshScheduleSource()
	plan.InstallmentDecisions[0] = billing.LegacyInstallmentDecision{SourceStudentID: c.Students[0].SourceID, Disposition: "installments", EvidenceRef: "finance/historical-schedule", Plan: &billing.LegacyInstallmentSchedule{InitialAmountMinor: 10000, IntervalDays: 30, GraceDays: 3, CohortStartsAt: old, ActivatedAt: &old, Installments: []billing.LegacyInstallmentRow{{Sequence: 1, AmountDueMinor: 10000, DueAt: &old, PaidAt: &old}, {Sequence: 2, AmountDueMinor: 10000, DueAt: &oldDue, OverdueAt: &overdue}}, Lock: &billing.LegacyInstallmentLock{Sequence: 2, LockedAt: overdue, EvidenceRef: "finance/lock"}}}
	write()
	if r := run(true); r.PaymentLocks != 1 || r.OverdueInstallments != 1 {
		t.Fatalf("missing lock %+v", r)
	}
	plan.InstallmentDecisions[0].Plan.Lock.Sequence = 1
	write()
	run(false)
	plan.InstallmentDecisions[0].Plan.Lock.Sequence = 2
	plan.InstallmentDecisions[0].Plan.Lock.LockedAt = c.CutoverAt.Add(time.Second)
	write()
	run(false)
	// Restore the v1 allocation scenarios; no installment approval leaks.
	if _, e := sp.Exec(ctx, `UPDATE public.payment_history SET created_at=$1`, created.Format(time.RFC3339Nano)); e != nil {
		t.Fatal(e)
	}
	if _, e := sp.Exec(ctx, `UPDATE public.student_billing SET billing_status='good_standing' WHERE student_id=$1`, c.Students[0].SourceID); e != nil {
		t.Fatal(e)
	}
	evidence.Rows[0].SettledAt = created
	plan.Obligations[0] = saved
	plan.Version = 1
	plan.InstallmentDecisions = nil
	refreshScheduleSource()
	wait, waitpay := uuid.NewString(), uuid.NewString()
	if _, e := sp.Exec(ctx, `INSERT INTO public.waitlist(id,name,email,whatsapp_number,joined_at,total_amount_paid,deposit_paid) VALUES($1,'Private waitlist','private-student@example.test','private-phone',$2,4000,true)`, wait, created.Format(time.RFC3339Nano)); e != nil {
		t.Fatal(e)
	}
	if _, e := sp.Exec(ctx, `INSERT INTO public.waitlist_transactions(id,waitlist_id,amount,reference,created_at) VALUES($1,$2,4000,'private-deposit-ref',$3)`, waitpay, wait, created.Format(time.RFC3339Nano)); e != nil {
		t.Fatal(e)
	}
	refresh := func() {
		t.Helper()
		s, e := ReconcileFinancialSource(ctx, sourceURL, c.CutoverAt)
		if e != nil {
			t.Fatal(e)
		}
		c.SourceRows = s.Snapshot.Rows
		c.SourceSHA256 = s.Snapshot.SHA256
		plan.SourceRows = c.SourceRows
		plan.SourceSHA256 = c.SourceSHA256
	}
	refresh()
	waitlistFee := int64(60)
	evidence.Rows = append(evidence.Rows, billing.LegacyPaymentEvidence{SourceTable: "waitlist_transactions", SourceID: waitpay, Kind: "paystack", Reference: "private-deposit-ref", AmountMinor: 4000, Currency: billing.CurrencyNGN, PayerEmailKey: "private-student@example.test", SettledAt: created, Status: "success", ProviderTransactionID: "private-provider-2", EvidenceRef: "finance/deposit", FeeMinor: &waitlistFee, FeeEvidenceRef: "finance/waitlist-fee"})
	plan.Allocations = append(plan.Allocations, billing.LegacyAllocationProposal{SourceTable: "waitlist_transactions", SourceID: waitpay, Disposition: "hold", HoldReason: "destination_unresolved", EvidenceRef: "finance/held"})
	write()
	if r := run(true); r.HeldPayments != 1 {
		t.Fatal("unallocated deposit omitted")
	}
	plan.Version = 3
	plan.InstallmentDecisions = []billing.LegacyInstallmentDecision{{SourceStudentID: c.Students[0].SourceID, Disposition: "hold", HoldReason: "schedule_evidence_missing", EvidenceRef: "finance/held-schedule"}}
	plan.ReceiptDecisions = []billing.LegacyReceiptDecision{{SourceTable: "payment_history", SourceID: "1", Disposition: "reissue", Number: billing.LegacyReissueReceiptNumber(c.SourceDatabase, evidence.Rows[0]), AmountMinor: 10000, Currency: billing.CurrencyNGN, EvidenceRef: "finance/reissue"}, {SourceTable: "waitlist_transactions", SourceID: waitpay, Disposition: "hold", HoldReason: "payment_allocation_held", EvidenceRef: "finance/held-deposit"}}
	write()
	if r := run(true); r.HeldReceipts != 1 || r.ProposedReissues != 1 || r.ReceiptsVerified {
		t.Fatal("held deposit receipt coverage lost")
	}
	plan.ReceiptDecisions[1] = billing.LegacyReceiptDecision{SourceTable: "waitlist_transactions", SourceID: waitpay, Disposition: "reissue", Number: billing.LegacyReissueReceiptNumber(c.SourceDatabase, evidence.Rows[1]), AmountMinor: 4000, Currency: billing.CurrencyNGN, EvidenceRef: "finance/reissue"}
	write()
	run(false)
	plan.Version = 1
	plan.InstallmentDecisions = nil
	plan.ReceiptDecisions = nil
	plan.Allocations[1].Disposition = "allocate"
	plan.Allocations[1].HoldReason = ""
	plan.Allocations[1].SourceStudentID = c.Students[0].SourceID
	write()
	if r := run(true); r.AllocatedPayments != 2 || r.HeldPayments != 0 {
		t.Fatal("explicit deposit allocation omitted")
	}
	// Finally, a real same-payment alias must be absent from the signed evidence,
	// allocations and receipts while the canonical payment still traverses the
	// complete read-only plan and write-intent projection path.
	// V1 enforces uniqueness within each ledger. Its supported duplicate case
	// spans waitlist and student histories after a payer transitions to a course.
	aliasPayment := uuid.NewString()
	if _, e := sp.Exec(ctx, `INSERT INTO public.waitlist_transactions(id,waitlist_id,amount,reference,created_at) VALUES($1,$2,10000,'private-payment-ref',$3)`, aliasPayment, wait, created.Format(time.RFC3339Nano)); e != nil {
		t.Fatal(e)
	}
	refresh()
	enrollmentState, err := InspectAcademyEnrollments(ctx, sourceURL, c.CutoverAt)
	if err != nil {
		t.Fatal(err)
	}
	c.EnrollmentSourceRows, c.EnrollmentSourceSHA256 = enrollmentState.Snapshot.Rows, enrollmentState.Snapshot.SHA256
	referenceConfig := c.Config
	referenceConfig.Version, referenceConfig.Scope = 1, Scope
	referenceAt := time.Now().UTC().Add(-3 * time.Second)
	c.ReviewedAt = time.Now().UTC().Add(-2 * time.Second)
	plan.ReviewedAt = time.Now().UTC().Add(-time.Second)
	refHash := sha256.Sum256([]byte("private-payment-ref"))
	canonical := FinancialReferenceSourceRow{SourceTable: "payment_history", SourceID: "1", EvidenceRef: "finance/duplicate-review"}
	alias := FinancialReferenceSourceRow{SourceTable: "waitlist_transactions", SourceID: aliasPayment, EvidenceRef: "finance/duplicate-review"}
	aliasReference := FinancialReferenceReview{Config: referenceConfig, ReviewedAt: referenceAt, Groups: []FinancialReferenceGroupDecision{{
		ReferenceSHA256: hex.EncodeToString(refHash[:]), Disposition: "same_payment", Canonical: &canonical,
		Members: []FinancialReferenceSourceRow{canonical, alias}, EvidenceRef: "finance/duplicate-review",
	}}}
	aliasReference.Scope = FinancialReferenceScope
	aliasReferenceRaw, _ := json.Marshal(aliasReference)
	evidence.Version = 4
	evidence.Rows[0].EvidenceRef = "finance/duplicate-review"
	evidence.Rows[0].EvidenceSHA256 = sha([]byte("restricted-provider-export"))
	evidence.Rows[0].EvidenceRecordRef = "export-row/17"
	evidence.Rows[0].FeeEvidenceSHA256 = sha([]byte("restricted-provider-fee-record"))
	evidence.Rows[0].FeeRecordRef = "fee-row/17"
	evidence.Rows[1].EvidenceSHA256 = sha([]byte("restricted-waitlist-provider-export"))
	evidence.Rows[1].EvidenceRecordRef = "waitlist-row/9"
	// One provider original can carry both payment and fee records.
	evidence.Rows[1].FeeEvidenceSHA256 = evidence.Rows[1].EvidenceSHA256
	evidence.Rows[1].FeeRecordRef = "waitlist-fee-row/9"
	evidence.ReferenceReview = base64.StdEncoding.EncodeToString(aliasReferenceRaw)
	evidence.ReferenceSignature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, aliasReferenceRaw))
	plan.Version = 5
	secondDueAlias := created.AddDate(0, 0, 30)
	plan.InstallmentDecisions = []billing.LegacyInstallmentDecision{{SourceStudentID: c.Students[0].SourceID, Disposition: "installments", EvidenceRef: "finance/schedule", Plan: &billing.LegacyInstallmentSchedule{
		InitialAmountMinor: 10000, IntervalDays: 30, GraceDays: 3, CohortStartsAt: created, ActivatedAt: &created,
		Installments: []billing.LegacyInstallmentRow{{Sequence: 1, AmountDueMinor: 10000, DueAt: &created, PaidAt: &created}, {Sequence: 2, AmountDueMinor: 10000, DueAt: &secondDueAlias}},
	}}}
	plan.ReceiptDecisions = []billing.LegacyReceiptDecision{
		{SourceTable: "payment_history", SourceID: "1", Disposition: "reissue", Number: billing.LegacyReissueReceiptNumber(c.SourceDatabase, evidence.Rows[0]), AmountMinor: 10000, Currency: billing.CurrencyNGN, EvidenceRef: "finance/receipt"},
		{SourceTable: "waitlist_transactions", SourceID: waitpay, Disposition: "reissue", Number: billing.LegacyReissueReceiptNumber(c.SourceDatabase, evidence.Rows[1]), AmountMinor: 4000, Currency: billing.CurrencyNGN, EvidenceRef: "finance/waitlist-receipt"},
	}
	write()
	var targetURL string
	for _, value := range env {
		if strings.HasPrefix(value, "KYBERN_V1_DATABASE_URL=") {
			sourceURL = strings.TrimPrefix(value, "KYBERN_V1_DATABASE_URL=")
		}
		if strings.HasPrefix(value, "KYBERN_IMPORT_DATABASE_URL=") {
			targetURL = strings.TrimPrefix(value, "KYBERN_IMPORT_DATABASE_URL=")
		}
	}
	referenceVerified, err := VerifyFinancialReferenceReview(aliasReferenceRaw, ed25519.Sign(priv, aliasReferenceRaw), priv.Public().(ed25519.PublicKey), time.Now())
	if err != nil {
		t.Fatal("alias review signature rejected:", err)
	}
	if _, err := ValidateFinancialReferenceReview(ctx, referenceVerified, sourceURL, targetURL); err != nil {
		t.Fatal("alias review source preflight rejected:", err)
	}
	paymentRaw, _ := os.ReadFile(paths[2])
	paymentSignatureText, _ := os.ReadFile(paths[3])
	evidenceRaw, _ := os.ReadFile(paths[4])
	paymentSignature, _ := base64.StdEncoding.DecodeString(string(paymentSignatureText))
	verifiedEvidence, err := VerifyFinancialEvidenceReview(paymentRaw, paymentSignature, priv.Public().(ed25519.PublicKey), evidenceRaw, time.Now())
	if err != nil {
		t.Fatal("alias payment evidence signature rejected:", err)
	}
	artifactReport, err := ValidateFinancialEvidenceReview(ctx, verifiedEvidence, sourceURL, targetURL)
	if err != nil {
		t.Fatal("alias payment evidence preflight rejected:", err)
	}
	if !artifactReport.SelectedEvidenceArtifactsBound || artifactReport.SourceEvidenceBindings != 2 || artifactReport.FeeEvidenceBindings != 2 || artifactReport.ExternalAuthenticityVerified {
		t.Fatalf("artifact binding report is incomplete or overclaims authenticity: %+v", artifactReport)
	}
	testFinancialArtifactIntegrityCLI(t, binary, env, paths, fingerprint, sp, tp, c.Students[0].SourceID)
	tuitionRaw, _ := os.ReadFile(paths[5])
	tuitionSignatureText, _ := os.ReadFile(paths[6])
	tuitionSignature, _ := base64.StdEncoding.DecodeString(string(tuitionSignatureText))
	verifiedTuition, err := VerifyFinancialTuitionReview(tuitionRaw, tuitionSignature, priv.Public().(ed25519.PublicKey), time.Now())
	if err != nil {
		t.Fatal("alias tuition review signature rejected:", err)
	}
	if _, err := ValidateFinancialTuitionReviewWithReferenceReview(ctx, verifiedTuition, referenceVerified, sourceURL, targetURL); err != nil {
		t.Fatal("alias tuition preflight rejected:", err)
	}
	if r := run(true); r.AliasRowsExcluded != 1 || r.SamePaymentGroups != 1 || r.AllocatedPayments != 2 {
		t.Fatalf("canonical alias did not remain excluded through plan validation: %+v", r)
	}
	testFinancialWriteIntentCLI(t, c, plan, binary, env, paths, priv, sp, tp)
	if _, e := sp.Exec(ctx, `UPDATE public.waitlist_transactions SET amount=11000`); e != nil {
		t.Fatal(e)
	}
	if _, e := sp.Exec(ctx, `UPDATE public.waitlist SET total_amount_paid=11000`); e != nil {
		t.Fatal(e)
	}
	evidence.Rows[1].AmountMinor = 11000
	refresh()
	write()
	run(false)
}
