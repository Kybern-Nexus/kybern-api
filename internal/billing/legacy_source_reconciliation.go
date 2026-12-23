package billing

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"time"
)

// LegacyFinancialSource contains restricted source evidence. EmailKey is
// normalized by Identity at the orchestration boundary; it is never reported.
type LegacyFinancialSource struct {
	Students         []LegacyFinancialStudent
	Bills            []LegacyFinancialBill
	Payments         []LegacyFinancialPayment
	Waitlist         []LegacyFinancialWaitlist
	WaitlistPayments []LegacyFinancialPayment
	Applications     []LegacyFinancialApplication
}

func (LegacyFinancialSource) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEGACY FINANCIAL SOURCE]")
}

type LegacyFinancialStudent struct{ ID, EmailKey string }
type LegacyFinancialBill struct{ StudentID, TotalDue, TotalPaid, Status string }
type LegacyFinancialPayment struct{ ID, PartyID, Amount, Reference, Gateway, CreatedAt string }
type LegacyFinancialWaitlist struct{ ID, EmailKey, TotalPaid, DepositPaid string }
type LegacyFinancialApplication struct{ ID, EmailKey, Reference, Status, CreatedAt string }

// Totals are observed ledger amounts in kobo, kept separate across the ledgers.
// SourceChecksPassed is internal consistency, never provider or V2 reconciliation.
type LegacySourceReconciliation struct {
	Students            int              `json:"students"`
	Bills               int              `json:"billing_records"`
	Payments            int              `json:"payment_history_rows"`
	Waitlist            int              `json:"waitlist_rows"`
	WaitlistPayments    int              `json:"waitlist_transaction_rows"`
	Applications        int              `json:"applications"`
	PaidApplications    int              `json:"paid_applications"`
	PendingApplications int              `json:"pending_applications"`
	PartialApplications int              `json:"partial_applications"`
	PaymentAmountMinor  int64            `json:"payment_amount_minor"`
	WaitlistAmountMinor int64            `json:"waitlist_amount_minor"`
	ManualPayments      int              `json:"manual_payment_rows"`
	ScholarshipCredits  int              `json:"scholarship_credit_rows"`
	Reasons             map[string]int64 `json:"reasons"`
	TotalsComplete      bool             `json:"totals_complete"`
	SourceChecksPassed  bool             `json:"source_checks_passed"`
}

func ReconcileLegacyFinancialSource(source LegacyFinancialSource, cutover time.Time) LegacySourceReconciliation {
	return ReconcileLegacyFinancialSourceWithReviewedReferences(source, cutover, nil)
}

// ReconcileLegacyFinancialSourceWithReviewedReferences permits a repeated
// ledger reference only when its exact value was covered by a verified signed
// finance review. It does not resolve a paid application that remains ambiguous.
func ReconcileLegacyFinancialSourceWithReviewedReferences(source LegacyFinancialSource, cutover time.Time, reviewedReferences map[string]bool) LegacySourceReconciliation {
	r := LegacySourceReconciliation{Students: len(source.Students), Bills: len(source.Bills), Payments: len(source.Payments), Waitlist: len(source.Waitlist), WaitlistPayments: len(source.WaitlistPayments), Applications: len(source.Applications), Reasons: map[string]int64{}, TotalsComplete: true}
	if cutover.IsZero() {
		r.Reasons["cutover_invalid"]++
		r.TotalsComplete = false
		return r
	}
	students, waitlist := map[string]string{}, map[string]string{}
	addParty := func(id, email, kind string, parties map[string]string) {
		if !validLegacyFinancialUUID(id) {
			r.Reasons[kind+"_id_invalid"]++
		}
		if _, ok := parties[id]; ok {
			r.Reasons[kind+"_id_duplicate"]++
		}
		parties[id] = email
		if email == "" {
			r.Reasons[kind+"_email_invalid"]++
		}
	}
	for _, s := range source.Students {
		addParty(s.ID, s.EmailKey, "student", students)
	}
	for _, s := range source.Waitlist {
		addParty(s.ID, s.EmailKey, "waitlist", waitlist)
	}
	type ledgerEvidence struct {
		email string
		valid bool
	}
	references := map[string]ledgerEvidence{}
	duplicates := map[string]bool{}
	studentSums, waitlistSums := map[string]int64{}, map[string]int64{}
	readPayments := func(rows []LegacyFinancialPayment, parties map[string]string, sums map[string]int64, kind string, total *int64) {
		ids := map[string]bool{}
		for _, p := range rows {
			valid := true
			idValid := validLegacyFinancialUUID(p.ID)
			if kind == "payment" {
				n, e := strconv.ParseInt(p.ID, 10, 64)
				idValid = e == nil && n > 0 && strconv.FormatInt(n, 10) == p.ID
			}
			if !idValid {
				r.Reasons[kind+"_id_invalid"]++
				valid = false
			}
			if ids[p.ID] {
				r.Reasons[kind+"_id_duplicate"]++
				valid = false
			}
			ids[p.ID] = true
			email, exists := parties[p.PartyID]
			if !exists {
				r.Reasons[kind+"_party_missing"]++
				valid = false
			}
			if email == "" {
				valid = false
			}
			amount, ok := legacyMinorAmount(p.Amount, true)
			if !ok {
				r.Reasons[kind+"_amount_invalid"]++
				r.TotalsComplete = false
				valid = false
			} else if !addLegacyAmount(total, amount) {
				r.Reasons["ledger_total_overflow"]++
				r.TotalsComplete = false
				valid = false
			} else {
				sum := sums[p.PartyID]
				if !addLegacyAmount(&sum, amount) {
					r.Reasons["party_total_overflow"]++
					r.TotalsComplete = false
					valid = false
				} else {
					sums[p.PartyID] = sum
				}
			}
			if !legacyFinancialTimestamp(p.CreatedAt, cutover) {
				r.Reasons[kind+"_timestamp_invalid"]++
				valid = false
			}
			gateway := p.Gateway
			if kind == "waitlist_payment" {
				gateway = "paystack"
			}
			switch gateway {
			case "paystack":
			case "manual":
				r.ManualPayments++
				r.Reasons["manual_payment_evidence_required"]++
			case "SYSTEM_SCHOLARSHIP":
				// V1 stores scholarship credits in the payment ledger. Preserve
				// its observed totals, but don't use a credit as settlement proof.
				r.ScholarshipCredits++
				r.Reasons["scholarship_accounting_review_required"]++
				valid = false
			default:
				r.Reasons["payment_gateway_unknown"]++
				valid = false
			}
			if validateExternalReference("reference", p.Reference) != nil {
				r.Reasons[kind+"_reference_invalid"]++
				valid = false
			}
			if _, exists := references[p.Reference]; exists {
				if !reviewedReferences[p.Reference] {
					r.Reasons["ledger_reference_duplicate"]++
				}
				duplicates[p.Reference] = true
			}
			references[p.Reference] = ledgerEvidence{email: email, valid: valid}
		}
	}
	readPayments(source.Payments, students, studentSums, "payment", &r.PaymentAmountMinor)
	readPayments(source.WaitlistPayments, waitlist, waitlistSums, "waitlist_payment", &r.WaitlistAmountMinor)
	bills := map[string]bool{}
	for _, b := range source.Bills {
		if bills[b.StudentID] {
			r.Reasons["billing_student_duplicate"]++
		}
		bills[b.StudentID] = true
		if _, ok := students[b.StudentID]; !ok {
			r.Reasons["billing_student_missing"]++
		}
		due, dueOK := legacyMinorAmount(b.TotalDue, true)
		paid, paidOK := legacyMinorAmount(b.TotalPaid, false)
		if !dueOK || !paidOK {
			r.Reasons["billing_amount_invalid"]++
			continue
		}
		if paid != studentSums[b.StudentID] {
			r.Reasons["billing_ledger_total_mismatch"]++
		}
		if paid > due || studentSums[b.StudentID] > due {
			r.Reasons["billing_overpayment"]++
		}
		switch b.Status {
		case "paid_in_full":
			if paid != due {
				r.Reasons["billing_status_amount_mismatch"]++
			}
		case "good_standing", "payment_locked":
			if paid >= due {
				r.Reasons["billing_status_amount_mismatch"]++
			}
		default:
			r.Reasons["billing_status_unknown"]++
		}
		if b.Status == "payment_locked" {
			r.Reasons["installment_lock_evidence_required"]++
		}
	}
	for id := range students {
		if !bills[id] {
			r.Reasons["student_billing_missing"]++
		}
	}
	for _, w := range source.Waitlist {
		paid, ok := legacyMinorAmount(w.TotalPaid, false)
		if !ok {
			r.Reasons["waitlist_amount_invalid"]++
			continue
		}
		if paid != waitlistSums[w.ID] {
			r.Reasons["waitlist_ledger_total_mismatch"]++
		}
		switch w.DepositPaid {
		case "true":
			if paid == 0 {
				r.Reasons["waitlist_deposit_amount_mismatch"]++
			}
		case "false":
			if paid != 0 {
				r.Reasons["waitlist_deposit_amount_mismatch"]++
			}
		default:
			r.Reasons["waitlist_deposit_flag_invalid"]++
		}
	}
	appIDs, appRefs := map[string]bool{}, map[string]bool{}
	for _, a := range source.Applications {
		if !validLegacyFinancialUUID(a.ID) {
			r.Reasons["application_id_invalid"]++
		}
		if appIDs[a.ID] {
			r.Reasons["application_id_duplicate"]++
		}
		appIDs[a.ID] = true
		if a.EmailKey == "" {
			r.Reasons["application_email_invalid"]++
		}
		if !legacyFinancialTimestamp(a.CreatedAt, cutover) {
			r.Reasons["application_timestamp_invalid"]++
		}
		if validateExternalReference("reference", a.Reference) != nil {
			r.Reasons["application_reference_invalid"]++
		}
		if appRefs[a.Reference] {
			r.Reasons["application_reference_duplicate"]++
		}
		appRefs[a.Reference] = true
		e, exists := references[a.Reference]
		switch a.Status {
		case "Paid":
			r.PaidApplications++
			if !exists || !e.valid || duplicates[a.Reference] {
				r.Reasons["paid_application_payment_unresolved"]++
			} else if e.email != a.EmailKey {
				r.Reasons["application_payment_party_mismatch"]++
			}
		case "Pending":
			r.PendingApplications++
			if exists {
				r.Reasons["pending_application_has_payment"]++
			}
		case "Partial":
			r.PartialApplications++
			r.Reasons["partial_application_review_required"]++
		default:
			r.Reasons["application_payment_status_unknown"]++
		}
	}
	r.SourceChecksPassed = len(r.Reasons) == 0
	return r
}

func legacyMinorAmount(raw string, positive bool) (int64, bool) {
	n, e := strconv.ParseInt(raw, 10, 64)
	if e != nil || strconv.FormatInt(n, 10) != raw || n < 0 || positive && n == 0 {
		return 0, false
	}
	_, e = NewMoney(n, CurrencyNGN)
	return n, e == nil
}
func addLegacyAmount(total *int64, n int64) bool {
	if n < 0 || *total > math.MaxInt64-n {
		return false
	}
	*total += n
	return true
}
func legacyFinancialTimestamp(raw string, cutover time.Time) bool {
	at, e := time.Parse(time.RFC3339Nano, raw)
	return e == nil && !at.IsZero() && !at.After(cutover)
}

func validLegacyFinancialUUID(value string) bool {
	return validateUUID("source_id", value) == nil && value != "00000000-0000-0000-0000-000000000000"
}
