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
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

func TestFinancialEvidenceReviewCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	c, d := financialReviewFixture()
	c.SourceDatabase = source.Name()
	c.TargetDatabase = target.Name()
	c.SourceRows = 3
	at := c.CutoverAt.Add(-time.Hour).Format(time.RFC3339Nano)
	student, waitlist, application, waitpay := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	sq := func(q string, args ...any) {
		t.Helper()
		if _, e := sp.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	tq := func(q string, args ...any) {
		t.Helper()
		if _, e := tp.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	sq(`TRUNCATE public.students,public.student_billing,public.payment_history,public.waitlist,public.waitlist_transactions,public.cohort_applications,public.cohorts CASCADE`)
	sq(`INSERT INTO public.cohorts(id,name,status,created_at) VALUES(1,'Private cohort','active',$1)`, at)
	sq(`INSERT INTO public.students(id,username,first_name,last_name,email,password_hash,cohort_id,created_at,status,is_manually_locked) VALUES($1,'private-student','Private','Student','private-student@example.test','private-secret',1,$2,'active',false)`, student, at)
	sq(`INSERT INTO public.student_billing(student_id,total_due,total_paid,billing_status) VALUES($1,30000,15000,'good_standing')`, student)
	sq(`INSERT INTO public.payment_history(id,student_id,amount_paid,gateway,reference_id,created_at) VALUES(1,$1,10000,'paystack','private-student-ref',$2),(2,$1,5000,'manual','private-manual-ref',$2)`, student, at)
	sq(`INSERT INTO public.waitlist(id,name,email,whatsapp_number,joined_at,total_amount_paid,deposit_paid) VALUES($1,'Private waitlist','private-waitlist@example.test','private-phone',$2,4000,true)`, waitlist, at)
	sq(`INSERT INTO public.waitlist_transactions(id,waitlist_id,amount,reference,created_at) VALUES($1,$2,4000,'private-waitlist-ref',$3)`, waitpay, waitlist, at)
	sq(`INSERT INTO public.cohort_applications(id,first_name,last_name,email,phone,role,goal,reference,payment_status,created_at) VALUES($1,'Private','Applicant','Private-Student@Example.test','private-phone','student','Private goal','private-student-ref','Paid',$2)`, application, at)
	seedActor(t, tp, c.ActorID)
	tq(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='identity.legacy_import.apply' ON CONFLICT DO NOTHING`)
	grant := func() {
		tq(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='billing.payment.record' ON CONFLICT DO NOTHING`)
	}
	d.Rows = []billing.LegacyPaymentEvidence{
		{SourceTable: "payment_history", SourceID: "1", Kind: "paystack", Reference: "private-student-ref", AmountMinor: 10000, Currency: billing.CurrencyNGN, PayerEmailKey: "Private-Student@Example.test", SettledAt: c.CutoverAt.Add(-time.Hour), Status: "success", ProviderTransactionID: "private-provider-1", EvidenceRef: "finance/private-export"},
		{SourceTable: "payment_history", SourceID: "2", Kind: "manual", Reference: "private-manual-ref", AmountMinor: 5000, Currency: billing.CurrencyNGN, PayerEmailKey: "private-student@example.test", SettledAt: c.CutoverAt.Add(-time.Hour), Status: "approved", EvidenceRef: "finance/private-receipt"},
		{SourceTable: "waitlist_transactions", SourceID: waitpay, Kind: "paystack", Reference: "private-waitlist-ref", AmountMinor: 4000, Currency: billing.CurrencyNGN, PayerEmailKey: "private-waitlist@example.test", SettledAt: c.CutoverAt.Add(-time.Hour), Status: "success", ProviderTransactionID: "private-provider-2", EvidenceRef: "finance/private-export"},
	}
	refresh := func() {
		t.Helper()
		s, e := ReconcileFinancialSource(ctx, source.URL(), c.CutoverAt)
		if e != nil {
			t.Fatal(e)
		}
		c.SourceSHA256 = s.Snapshot.SHA256
	}
	refresh()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	review, sig, evidence := filepath.Join(dir, "review.json"), filepath.Join(dir, "review.sig"), filepath.Join(dir, "evidence.json")
	if out, e := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); e != nil {
		t.Fatalf("build %v %s", e, out)
	}
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "KYBERN_IMPORT_") && !strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") {
			env = append(env, v)
		}
	}
	env = append(env, "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(pub), "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL="+target.URL()+"&default_transaction_read_only=on")
	write := func() {
		t.Helper()
		data, _ := json.Marshal(d)
		digest := sha256.Sum256(data)
		c.EvidenceSHA256 = hex.EncodeToString(digest[:])
		raw, _ := json.Marshal(c)
		for path, data := range map[string][]byte{review: raw, sig: []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))), evidence: data} {
			if e := os.WriteFile(path, data, 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	fingerprint := func() string {
		t.Helper()
		var a, b string
		if e := sp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(s)::text v FROM public.students s UNION ALL SELECT row_to_json(b)::text FROM public.student_billing b UNION ALL SELECT row_to_json(p)::text FROM public.payment_history p UNION ALL SELECT row_to_json(w)::text FROM public.waitlist w UNION ALL SELECT row_to_json(t)::text FROM public.waitlist_transactions t UNION ALL SELECT row_to_json(a)::text FROM public.cohort_applications a) s`).Scan(&a); e != nil {
			t.Fatal(e)
		}
		if e := tp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(u)::text v FROM auth.users u UNION ALL SELECT row_to_json(r)::text FROM auth.role_assignments r UNION ALL SELECT row_to_json(p)::text FROM auth.role_permissions p UNION ALL SELECT row_to_json(o)::text FROM shared.outbox_events o UNION ALL SELECT row_to_json(p)::text FROM billing.payments p) s`).Scan(&b); e != nil {
			t.Fatal(e)
		}
		return a + b
	}
	run := func(success bool) FinancialEvidenceReport {
		t.Helper()
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, "validate-financial-evidence", review, sig, evidence)
		cmd.Env = env
		var out, diagnostics bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diagnostics
		e := cmd.Run()
		if (e == nil) != success {
			t.Fatalf("expected success=%t error=%v out=%s diagnostic=%s", success, e, &out, &diagnostics)
		}
		if fingerprint() != before {
			t.Fatal("read-only preflight changed database")
		}
		for _, private := range []string{student, waitlist, application, waitpay, c.ActorID, "private-student@example.test", "private-student-ref", "private-manual-ref", "private-waitlist-ref", "private-provider-1", "finance/private-export", "finance/private-fee-audit", "finance/private-dedup-review", "private-secret"} {
			if strings.Contains(out.String()+diagnostics.String(), private) {
				t.Fatal("private financial evidence leaked")
			}
		}
		var r FinancialEvidenceReport
		if out.Len() > 0 {
			if e := json.Unmarshal(out.Bytes(), &r); e != nil {
				t.Fatal(e)
			}
			if r.ExternalAuthenticityVerified || r.ReviewedTuitionVerified || r.TargetCompared || r.FinanciallyReconciled || r.TargetWritten || r.FullMigrationComplete {
				t.Fatal("false completion claim")
			}
		}
		if success && !r.PaymentEvidenceValidated {
			t.Fatal("missing evidence validation")
		}
		return r
	}
	write()
	run(false)
	grant()
	r := run(true)
	if r.PaystackPayments != 2 || r.ManualPayments != 1 || r.InstallmentEvidenceRequired != 0 {
		t.Fatalf("counts=%+v", r)
	}
	if r.FeeEvidenceValidated || r.PaymentFeesReviewed != 0 || r.PaymentFeesUnknown != 3 {
		t.Fatal("v1 guessed zero fees")
	}
	run(true)
	c.Version, d.Version = 2, 2
	for i, fee := range []int64{150, 0, 60} {
		d.Rows[i].FeeMinor, d.Rows[i].FeeEvidenceRef = &fee, "finance/private-fee-audit"
	}
	write()
	if r := run(true); !r.FeeEvidenceValidated || r.PaymentFeesReviewed != 3 || r.PaymentFeesUnknown != 0 {
		t.Fatal("missing fee review counts")
	}
	run(true)
	for name, change := range map[string]func(){
		"missing fee":       func() { d.Rows[0].FeeMinor = nil },
		"missing fee audit": func() { d.Rows[1].FeeEvidenceRef = "" },
		"negative fee":      func() { n := int64(-1); d.Rows[0].FeeMinor = &n },
		"fee above gross":   func() { n := int64(10001); d.Rows[0].FeeMinor = &n },
	} {
		t.Run(name, func(t *testing.T) {
			saved := append([]billing.LegacyPaymentEvidence(nil), d.Rows...)
			change()
			write()
			run(false)
			d.Rows = saved
		})
	}
	write()
	feeRaw, _ := os.ReadFile(evidence)
	if err := os.WriteFile(evidence, []byte(strings.Replace(string(feeRaw), `"fee_minor":150`, `"fee_minor":151`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	run(false) // No new signed review: altered fee bytes must not be accepted.
	write()
	for name, change := range map[string]func(){
		"amount": func() { d.Rows[0].AmountMinor++ }, "payer": func() { d.Rows[0].PayerEmailKey = "other@example.test" }, "currency": func() { d.Rows[0].Currency = "USD" }, "failed provider": func() { d.Rows[0].Status = "failed" }, "provider reuse": func() { d.Rows[2].ProviderTransactionID = d.Rows[0].ProviderTransactionID }, "manual unapproved": func() { d.Rows[1].Status = "pending" }, "future evidence": func() { d.Rows[0].SettledAt = c.CutoverAt.Add(time.Second) }, "duplicate source": func() { d.Rows[2] = d.Rows[0] }, "missing evidence": func() { d.Rows = d.Rows[:2] },
	} {
		t.Run(name, func(t *testing.T) {
			saved := append([]billing.LegacyPaymentEvidence{}, d.Rows...)
			change()
			write()
			run(false)
			d.Rows = saved
		})
	}
	write()
	data, _ := os.ReadFile(evidence)
	if e := os.WriteFile(evidence, append(data, byte(' ')), 0600); e != nil {
		t.Fatal(e)
	}
	run(false)
	write()
	sq(`UPDATE public.student_billing SET total_paid=14999`)
	run(false)
	refresh()
	write()
	run(false)
	sq(`UPDATE public.student_billing SET total_paid=15000,billing_status='payment_locked'`)
	refresh()
	write()
	if r := run(true); r.InstallmentEvidenceRequired != 1 {
		t.Fatal("installment requirement omitted")
	}
	// Version 3 binds the signed duplicate-reference review to the exact
	// evidence bytes. This fixture contains a same-payment alias; only the
	// canonical row remains in normalized payment evidence.
	sq(`UPDATE public.payment_history SET amount_paid=10000,gateway='paystack',reference_id='private-student-ref' WHERE id='2'`)
	sq(`UPDATE public.student_billing SET total_paid=10000,billing_status='good_standing' WHERE student_id=$1`, student)
	refresh()
	d.Rows = []billing.LegacyPaymentEvidence{d.Rows[0], d.Rows[2]}
	base := c.Config
	base.Version, base.Scope = 1, Scope
	referenceDigest := sha256.Sum256([]byte("private-student-ref"))
	canonical := FinancialReferenceSourceRow{SourceTable: "payment_history", SourceID: "1", EvidenceRef: "finance/private-dedup-review"}
	alias := FinancialReferenceSourceRow{SourceTable: "payment_history", SourceID: "2", EvidenceRef: "finance/private-dedup-review"}
	reference := FinancialReferenceReview{Config: base, ReviewedAt: time.Now().UTC().Add(-5 * time.Minute), Groups: []FinancialReferenceGroupDecision{{
		ReferenceSHA256: hex.EncodeToString(referenceDigest[:]), Disposition: "same_payment", Canonical: &canonical,
		Members: []FinancialReferenceSourceRow{canonical, alias}, EvidenceRef: "finance/private-dedup-review",
	}}}
	reference.Scope = FinancialReferenceScope
	referenceRaw, _ := json.Marshal(reference)
	referenceSignature := ed25519.Sign(priv, referenceRaw)
	reviewDigest := sha256.Sum256(referenceRaw)
	d.Version, d.ReferenceReview = 3, base64.StdEncoding.EncodeToString(referenceRaw)
	d.ReferenceSignature = base64.StdEncoding.EncodeToString(referenceSignature)
	d.Rows[0].EvidenceRef = "finance/private-dedup-review"
	c.Version, c.ReviewedAt = 3, time.Now().UTC().Add(-time.Second)
	c.ReferenceReviewSHA256 = hex.EncodeToString(reviewDigest[:])
	write()
	if r := run(true); !r.FeeEvidenceValidated || r.PaymentFeesReviewed != 2 || r.AliasRowsExcluded != 1 || r.SamePaymentGroups != 1 || r.PaystackPayments != 2 || r.ManualPayments != 0 {
		t.Fatalf("signed reference review did not exclude exactly the alias: %+v", r)
	}
	tq(`DELETE FROM auth.role_permissions WHERE permission_id=(SELECT id FROM auth.permissions WHERE permission_key='billing.payment.record')`)
	run(false)
	grant()
	tq(`UPDATE auth.users SET status='suspended' WHERE id=$1::uuid`, c.ActorID)
	run(false)
}
