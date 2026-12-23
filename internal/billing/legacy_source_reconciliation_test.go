package billing

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func legacyFinancialFixture(cutover time.Time) LegacyFinancialSource {
	s, w := uuid.NewString(), uuid.NewString()
	at := cutover.Add(-time.Hour).Format(time.RFC3339Nano)
	return LegacyFinancialSource{
		Students:         []LegacyFinancialStudent{{ID: s, EmailKey: "student@example.test"}},
		Bills:            []LegacyFinancialBill{{StudentID: s, TotalDue: "200", TotalPaid: "100", Status: "good_standing"}},
		Payments:         []LegacyFinancialPayment{{ID: "1", PartyID: s, Amount: "100", Reference: "student-ref", Gateway: "paystack", CreatedAt: at}},
		Waitlist:         []LegacyFinancialWaitlist{{ID: w, EmailKey: "waitlist@example.test", TotalPaid: "40", DepositPaid: "true"}},
		WaitlistPayments: []LegacyFinancialPayment{{ID: uuid.NewString(), PartyID: w, Amount: "40", Reference: "waitlist-ref", CreatedAt: at}},
		Applications:     []LegacyFinancialApplication{{ID: uuid.NewString(), EmailKey: "student@example.test", Reference: "student-ref", Status: "Paid", CreatedAt: at}},
	}
}

func TestLegacyFinancialSourceReconciliation(t *testing.T) {
	cutover := time.Now().UTC().Add(-time.Hour)
	r := ReconcileLegacyFinancialSource(legacyFinancialFixture(cutover), cutover)
	if !r.SourceChecksPassed || !r.TotalsComplete || r.PaymentAmountMinor != 100 || r.WaitlistAmountMinor != 40 || r.PaidApplications != 1 || r.PendingApplications != 0 {
		t.Fatalf("bad result %+v", r)
	}
	pending := legacyFinancialFixture(cutover)
	pending.Applications[0].Status = "Pending"
	pending.Applications[0].Reference = "unpaid-application"
	if report := ReconcileLegacyFinancialSource(pending, cutover); !report.SourceChecksPassed || report.PaidApplications != 0 || report.PendingApplications != 1 {
		t.Fatalf("pending application status was not counted: %+v", report)
	}
	for name, test := range map[string]struct {
		change func(*LegacyFinancialSource)
		reason string
	}{
		"mutable total mismatch":     {func(s *LegacyFinancialSource) { s.Bills[0].TotalPaid = "99" }, "billing_ledger_total_mismatch"},
		"overpayment":                {func(s *LegacyFinancialSource) { s.Bills[0].TotalDue = "50" }, "billing_overpayment"},
		"paid status drift":          {func(s *LegacyFinancialSource) { s.Bills[0].Status = "paid_in_full" }, "billing_status_amount_mismatch"},
		"manual evidence":            {func(s *LegacyFinancialSource) { s.Payments[0].Gateway = "manual" }, "manual_payment_evidence_required"},
		"overdue installment":        {func(s *LegacyFinancialSource) { s.Bills[0].Status = "payment_locked" }, "installment_lock_evidence_required"},
		"orphan student ledger":      {func(s *LegacyFinancialSource) { s.Payments[0].PartyID = uuid.NewString() }, "payment_party_missing"},
		"missing bill":               {func(s *LegacyFinancialSource) { s.Bills = nil }, "student_billing_missing"},
		"waitlist mutable mismatch":  {func(s *LegacyFinancialSource) { s.Waitlist[0].TotalPaid = "39" }, "waitlist_ledger_total_mismatch"},
		"deposit boolean mismatch":   {func(s *LegacyFinancialSource) { s.Waitlist[0].DepositPaid = "false" }, "waitlist_deposit_amount_mismatch"},
		"cross-ledger reference":     {func(s *LegacyFinancialSource) { s.WaitlistPayments[0].Reference = s.Payments[0].Reference }, "ledger_reference_duplicate"},
		"paid application missing":   {func(s *LegacyFinancialSource) { s.Applications[0].Reference = "missing-ref" }, "paid_application_payment_unresolved"},
		"party substitution":         {func(s *LegacyFinancialSource) { s.Applications[0].EmailKey = "other@example.test" }, "application_payment_party_mismatch"},
		"pending with payment":       {func(s *LegacyFinancialSource) { s.Applications[0].Status = "Pending" }, "pending_application_has_payment"},
		"unknown application status": {func(s *LegacyFinancialSource) { s.Applications[0].Status = "Accepted" }, "application_payment_status_unknown"},
		"invalid timestamp": {func(s *LegacyFinancialSource) {
			s.Payments[0].CreatedAt = cutover.Add(time.Second).Format(time.RFC3339Nano)
		}, "payment_timestamp_invalid"},
		"duplicate payment": {func(s *LegacyFinancialSource) { s.Payments = append(s.Payments, s.Payments[0]) }, "payment_id_duplicate"},
		"email invalid":     {func(s *LegacyFinancialSource) { s.Students[0].EmailKey = "" }, "student_email_invalid"},
		"invalid reference": {func(s *LegacyFinancialSource) { s.Payments[0].Reference = "ref\nvalue" }, "payment_reference_invalid"},
		"nil student UUID":  {func(s *LegacyFinancialSource) { s.Students[0].ID = "00000000-0000-0000-0000-000000000000" }, "student_id_invalid"},
	} {
		t.Run(name, func(t *testing.T) {
			s := legacyFinancialFixture(cutover)
			test.change(&s)
			r := ReconcileLegacyFinancialSource(s, cutover)
			if r.SourceChecksPassed || r.Reasons[test.reason] == 0 {
				t.Fatalf("missing %s %+v", test.reason, r)
			}
		})
	}
	for _, amount := range []string{"-1", "0", "01", "1.5", " 10", "9223372036854775808", ""} {
		t.Run("amount="+amount, func(t *testing.T) {
			s := legacyFinancialFixture(cutover)
			s.Payments[0].Amount = amount
			r := ReconcileLegacyFinancialSource(s, cutover)
			if r.TotalsComplete || r.Reasons["payment_amount_invalid"] != 1 {
				t.Fatalf("invalid amount accepted %+v", r)
			}
		})
	}
	s := legacyFinancialFixture(cutover)
	s.Payments[0].Amount = strconv.FormatInt(math.MaxInt64, 10)
	s.Payments = append(s.Payments, LegacyFinancialPayment{ID: "2", PartyID: s.Students[0].ID, Amount: "1", Reference: "second-ref", Gateway: "paystack", CreatedAt: s.Payments[0].CreatedAt})
	if r := ReconcileLegacyFinancialSource(s, cutover); r.TotalsComplete || r.Reasons["ledger_total_overflow"] != 1 || r.PaymentAmountMinor < 0 {
		t.Fatalf("overflow accepted %+v", r)
	}
	if strings.Contains(fmt.Sprintf("%+v", s), "student@example.test") {
		t.Fatal("source formatting exposed private values")
	}
}

func TestLegacyScholarshipAndPartialRemainHeld(t *testing.T) {
	cutoff := time.Now().UTC()
	source := legacyFinancialFixture(cutoff)
	source.Payments[0].Gateway = "SYSTEM_SCHOLARSHIP"
	partial := source.Applications[0]
	partial.ID, partial.Reference, partial.Status = uuid.NewString(), "partial-app-ref", "Partial"
	source.Applications = append(source.Applications, partial)
	r := ReconcileLegacyFinancialSource(source, cutoff)
	if r.SourceChecksPassed || !r.TotalsComplete || r.PaymentAmountMinor != 100 ||
		r.ScholarshipCredits != 1 || r.ManualPayments != 0 ||
		r.PartialApplications != 1 || r.PendingApplications != 0 ||
		r.Reasons["scholarship_accounting_review_required"] != 1 ||
		r.Reasons["partial_application_review_required"] != 1 ||
		r.Reasons["paid_application_payment_unresolved"] != 1 ||
		r.Reasons["payment_gateway_unknown"] != 0 || r.Reasons["application_payment_status_unknown"] != 0 {
		t.Fatalf("recognized legacy labels altered settlement or readiness: %+v", r)
	}
}

func TestLegacyFinancialSourceAcceptsReviewedRepeatedReferencesWithoutResolvingApplications(t *testing.T) {
	cutover := time.Now().UTC().Add(-time.Hour)
	source := legacyFinancialFixture(cutover)
	source.Applications = nil
	source.WaitlistPayments[0].Reference = source.Payments[0].Reference
	if report := ReconcileLegacyFinancialSource(source, cutover); report.SourceChecksPassed || report.Reasons["ledger_reference_duplicate"] != 1 {
		t.Fatal("unsigned repeated reference did not remain blocked", report)
	}
	reviewed := map[string]bool{source.Payments[0].Reference: true}
	if report := ReconcileLegacyFinancialSourceWithReviewedReferences(source, cutover, reviewed); !report.SourceChecksPassed {
		t.Fatal("reviewed duplicate remained blocked", report)
	}
	source.Applications = []LegacyFinancialApplication{{EmailKey: "student@example.test", Reference: source.Payments[0].Reference, Status: "Paid", CreatedAt: source.Payments[0].CreatedAt}}
	if report := ReconcileLegacyFinancialSourceWithReviewedReferences(source, cutover, reviewed); report.SourceChecksPassed || report.Reasons["paid_application_payment_unresolved"] == 0 {
		t.Fatal("reference review incorrectly resolved an ambiguous application", report)
	}
}
