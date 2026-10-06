package v1import

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/google/uuid"
)

func financialProjectionFixture(t *testing.T, mode string) (VerifiedFinancialWriteIntent, billing.LegacyFinancialSource, time.Time) {
	return financialProjectionFixtureWithEnrollment(t, mode, nil)
}

func financialProjectionFixtureWithEnrollment(t *testing.T, mode string, change func(*AcademyEnrollmentDecision)) (VerifiedFinancialWriteIntent, billing.LegacyFinancialSource, time.Time) {
	v, s, at, _ := financialProjectionSignedFixture(t, mode, change)
	return v, s, at
}

func financialProjectionSignedFixture(t *testing.T, mode string, change func(*AcademyEnrollmentDecision)) (VerifiedFinancialWriteIntent, billing.LegacyFinancialSource, time.Time, ed25519.PrivateKey) {
	t.Helper()
	c, e, p, pub, priv := writeIntentFixture(t)
	c.CutoverAt = c.CutoverAt.UTC().Truncate(time.Microsecond)
	ec, pc, pay, tu := e.config, p.config, p.payments.config, p.tuition.config
	for _, config := range []*Config{&ec.Config, &pc.Config, &pay.Config, &tu.Config} {
		config.CutoverAt = c.CutoverAt
	}
	doc := p.payments.evidence
	doc.Version = 2
	at := c.CutoverAt.Add(-time.Minute)
	if mode == "overdue" {
		at = c.CutoverAt.AddDate(0, 0, -60)
	}
	doc.Rows[0].SettledAt = at
	fee := int64(7)
	doc.Rows[0].FeeMinor, doc.Rows[0].FeeEvidenceRef = &fee, "finance/fee"
	pc.Obligations[0].CreatedAt = at.Add(-time.Hour)
	s := pc.InstallmentDecisions[0].Plan
	s.CohortStartsAt = at
	s.ActivatedAt = &at
	s.Installments[0].DueAt = &at
	s.Installments[0].PaidAt = &at
	due := at.AddDate(0, 0, 30)
	s.Installments[1].DueAt = &due
	pc.ReceiptDecisions[0].IssuedAt = &at
	if mode == "reissue" {
		pc.ReceiptDecisions[0].Disposition = "reissue"
		pc.ReceiptDecisions[0].IssuedAt = nil
		pc.ReceiptDecisions[0].Number = billing.LegacyReissueReceiptNumber(c.SourceDatabase, doc.Rows[0])
	}
	if mode == "manual" {
		doc.Rows[0].Kind = "manual"
		doc.Rows[0].Status = "approved"
		doc.Rows[0].ProviderTransactionID = ""
	}
	status := "good_standing"
	if mode == "overdue" {
		overdue := due.AddDate(0, 0, 4)
		s.Installments[1].OverdueAt = &overdue
		s.Lock = &billing.LegacyInstallmentLock{Sequence: 2, LockedAt: overdue, EvidenceRef: "finance/lock"}
		status = "payment_locked"
	}
	if mode == "full" {
		status = "paid_in_full"
		due := int64(100)
		tu.Students[0].TuitionAmountMinor = &due
		tu.Students[0].CatalogueAmountMinor = &due
		pc.Obligations[0].AmountDueMinor = 100
		pc.InstallmentDecisions[0].Disposition = "full_payment"
		pc.InstallmentDecisions[0].Plan = nil
	}
	if mode == "ties" {
		c.SourceRows, pc.SourceRows, pay.SourceRows, tu.SourceRows = 2, 2, 2, 2
		doc.Rows[0].AmountMinor = 40
		second := doc.Rows[0]
		second.SourceID = "2"
		second.Reference = "private-second-ref"
		second.ProviderTransactionID = "provider-2"
		second.AmountMinor = 60
		doc.Rows = append(doc.Rows, second)
		pc.ReceiptDecisions[0].AmountMinor = 40
		r := pc.ReceiptDecisions[0]
		r.SourceID = "2"
		r.Number = "KYN-TEST-002"
		r.AmountMinor = 60
		pc.ReceiptDecisions = append(pc.ReceiptDecisions, r)
		a := pc.Allocations[0]
		a.SourceID = "2"
		pc.Allocations = append(pc.Allocations, a)
	}
	source := billing.LegacyFinancialSource{Students: []billing.LegacyFinancialStudent{{ID: c.Students[0].SourceStudentID, EmailKey: doc.Rows[0].PayerEmailKey}}, Bills: []billing.LegacyFinancialBill{{StudentID: c.Students[0].SourceStudentID, TotalDue: fmt.Sprint(pc.Obligations[0].AmountDueMinor), TotalPaid: "100", Status: status}}, Payments: []billing.LegacyFinancialPayment{{ID: "1", PartyID: c.Students[0].SourceStudentID, Amount: "100", Reference: doc.Rows[0].Reference, Gateway: doc.Rows[0].Kind, CreatedAt: at.Format(time.RFC3339Nano)}}}
	if mode == "ties" {
		source.Payments[0].Amount = "40"
		second := source.Payments[0]
		second.ID = "2"
		second.Amount = "60"
		second.Reference = "private-second-ref"
		source.Payments = append(source.Payments, second)
	}
	sha := func(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
	eraw, _ := json.Marshal(doc)
	pay.Version = 2
	pay.EvidenceSHA256 = sha(eraw)
	raw, _ := json.Marshal(pay)
	vpay, err := VerifyFinancialEvidenceReview(raw, ed25519.Sign(priv, raw), pub, eraw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(tu)
	vtu, err := VerifyFinancialTuitionReview(raw, ed25519.Sign(priv, raw), pub, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pc.PaymentReviewSHA256, pc.TuitionReviewSHA256 = vpay.reviewSHA256, vtu.reviewSHA256
	raw, _ = json.Marshal(pc)
	vplan, err := VerifyFinancialPlanReview(raw, ed25519.Sign(priv, raw), pub, vpay, vtu, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ec.Version = 2
	ec.Students[0].CohortID = uuid.NewString()
	ec.Students[0].Lifecycle = reviewedLifecycle(at)
	if change != nil {
		change(&ec.Students[0])
	}
	raw, _ = json.Marshal(ec)
	venroll, err := VerifyAcademyEnrollmentReview(raw, ed25519.Sign(priv, raw), pub, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c.EnrollmentReviewSHA256, c.FinancialPlanSHA256 = venroll.reviewSHA256, vplan.reviewSHA256
	c.Students[0].ProposalSHA256, err = FinancialWriteProposalDigest(c.EnrollmentReviewSHA256, c.FinancialPlanSHA256, c.Students[0].SourceStudentID)
	if err != nil {
		t.Fatal(err)
	}
	if mode == "held" {
		c.Students[0].Disposition = "hold"
		c.Students[0].ProposalSHA256 = ""
		c.Students[0].HoldReason = "write_review_pending"
	}
	raw, _ = json.Marshal(c)
	v, err := VerifyFinancialWriteIntent(raw, ed25519.Sign(priv, raw), pub, venroll, vplan, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return v, source, time.Now().UTC().Truncate(time.Microsecond), priv
}

func TestFinancialProjection(t *testing.T) {
	for _, mode := range []string{"partial", "full", "manual", "overdue", "reissue", "ties"} {
		t.Run(mode, func(t *testing.T) {
			v, source, at := financialProjectionFixture(t, mode)
			graphs, err := MaterializeFinancialPayments(v, source, at)
			if err != nil || len(graphs) != 1 {
				t.Fatal("projection failed", err)
			}
			g := graphs[0]
			if g.Payment.Validate() != nil || g.Payment.Payment.AllocatedAmount.MinorUnits != 100 || g.Payment.Collections[0].Transaction.Fee.MinorUnits != 7 {
				t.Fatal("gross/fee projection changed")
			}
			if mode == "full" {
				if g.Installments != nil || g.Payment.Payment.Status != billing.PaymentStatusPaid {
					t.Fatal("full payment projection changed")
				}
			} else if g.Installments == nil || g.Installments.Validate() != nil || g.Installments.Installments[1].AmountDue.MinorUnits != 19920 || g.Installments.Plan.ActivationEventID != nil {
				t.Fatal("schedule split or fake event")
			}
			if mode == "manual" && !strings.HasPrefix(g.Payment.Collections[0].Transaction.ProviderTransactionID, "legacy-import:") {
				t.Fatal("manual ID represented as recovered provider identity")
			}
			if mode == "overdue" && g.Installments.Installments[1].OverdueAt == nil {
				t.Fatal("overdue evidence lost")
			}
			if mode == "reissue" && !g.Payment.Collections[0].Receipt.IssuedAt.Equal(at) {
				t.Fatal("reissue backdated")
			}
			again, err := MaterializeFinancialPayments(v, source, at)
			if err != nil {
				t.Fatal(err)
			}
			a, _ := json.Marshal(graphs)
			b, _ := json.Marshal(again)
			if string(a) != string(b) {
				t.Fatal("projection not deterministic")
			}
			if strings.Contains(fmt.Sprintf("%+v", g), g.SourceStudentID) {
				t.Fatal("projection leaks")
			}
			if financialEntityID(v.config.Config, "payment", "students", g.SourceStudentID) == financialEntityID(v.config.Config, "application", "students", g.SourceStudentID) {
				t.Fatal("entity ID collision")
			}
			changed := v.config.Config
			changed.RunID = uuid.NewString()
			if financialEntityID(changed, "payment", "students", g.SourceStudentID) != string(g.Payment.Payment.ID) {
				t.Fatal("run ID used as row identity")
			}
			changed.Namespace = uuid.NewString()
			if financialEntityID(changed, "payment", "students", g.SourceStudentID) == string(g.Payment.Payment.ID) {
				t.Fatal("namespace absent from row identity")
			}
			if mode == "reissue" {
				later := time.Now().UTC().Truncate(time.Microsecond)
				fresh, err := MaterializeFinancialPayments(v, source, later)
				if err != nil || fresh[0].Payment.Collections[0].Receipt.ID != g.Payment.Collections[0].Receipt.ID || !fresh[0].Payment.Collections[0].Receipt.IssuedAt.Equal(later) {
					t.Fatal("new issuance reused old graph time", err)
				}
			}
			if mode == "ties" {
				if len(g.Payment.Collections) != 2 || g.Payment.Collections[0].Transaction.ID >= g.Payment.Collections[1].Transaction.ID {
					t.Fatal("equal-time ledger tie break changed")
				}
				v.plan.payments.evidence.Rows[0], v.plan.payments.evidence.Rows[1] = v.plan.payments.evidence.Rows[1], v.plan.payments.evidence.Rows[0]
				v.plan.config.Allocations[0], v.plan.config.Allocations[1] = v.plan.config.Allocations[1], v.plan.config.Allocations[0]
				shuffled, err := MaterializeFinancialPayments(v, source, at)
				if err != nil {
					t.Fatal(err)
				}
				reordered, _ := json.Marshal(shuffled)
				if string(reordered) != string(a) {
					t.Fatal("source row ordering changed native graph")
				}
			}
		})
	}
	v, source, at := financialProjectionFixture(t, "partial")
	if _, err := MaterializeFinancialPayments(v, source, at.Add(time.Nanosecond)); err != ErrConfig {
		t.Fatal("precision loss accepted")
	}
	if _, err := MaterializeFinancialPayments(v, source, time.Now().Add(time.Hour)); err != ErrConfig {
		t.Fatal("future issuance time accepted")
	}
	v.plan.payments.evidence.Version = 1
	if _, err := MaterializeFinancialPayments(v, source, at); err != ErrConfig {
		t.Fatal("old unknown-fee evidence materialized")
	}
	if _, err := MaterializeFinancialPayments(VerifiedFinancialWriteIntent{}, source, at); err != ErrConfig {
		t.Fatal("unsigned projection accepted")
	}
	v, source, at = financialProjectionFixture(t, "partial")
	source.Payments[0].Amount = "99"
	if _, err := MaterializeFinancialPayments(v, source, at); err == nil {
		t.Fatal("source drift accepted")
	}
	v, source, at = financialProjectionFixture(t, "held")
	if graphs, err := MaterializeFinancialPayments(v, source, at); err != nil || len(graphs) != 0 {
		t.Fatal("held student materialized", err)
	}
}
