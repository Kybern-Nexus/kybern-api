package billing

import (
	"errors"
	"fmt"
	"io"
	"time"
)

var ErrLegacyPaymentEvidence = errors.New("legacy payment evidence does not match the reviewed source")

// LegacyPaymentEvidence is normalized evidence under a separately signed human
// review. This type does not claim that Billing fetched/authenticated a provider
// export or independently verified a manual receipt.
type LegacyPaymentEvidence struct {
	SourceTable           string    `json:"source_table"`
	SourceID              string    `json:"source_id"`
	Kind                  string    `json:"kind"`
	Reference             string    `json:"reference"`
	AmountMinor           int64     `json:"amount_minor"`
	Currency              Currency  `json:"currency"`
	PayerEmailKey         string    `json:"payer_email"`
	SettledAt             time.Time `json:"settled_at"`
	Status                string    `json:"status"`
	ProviderTransactionID string    `json:"provider_transaction_id,omitempty"`
	EvidenceRef           string    `json:"evidence_ref"`
	// Version-4 migration reviews bind the exact restricted source artifact and
	// record locator. They are reviewer attestations, not provider verification.
	EvidenceSHA256    string `json:"evidence_sha256,omitempty"`
	EvidenceRecordRef string `json:"evidence_record_ref,omitempty"`
	// Nil means unknown, not zero. Versioned migration reviews require explicit
	// evidence before a fee can be materialized into a native transaction.
	FeeMinor          *int64 `json:"fee_minor,omitempty"`
	FeeEvidenceRef    string `json:"fee_evidence_ref,omitempty"`
	FeeEvidenceSHA256 string `json:"fee_evidence_sha256,omitempty"`
	FeeRecordRef      string `json:"fee_record_ref,omitempty"`
}

func (LegacyPaymentEvidence) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED PAYMENT EVIDENCE]")
}

type LegacyPaymentEvidenceCounts struct{ PaystackPayments, ManualPayments, FeesReviewed, FeesUnknown int }

func ValidateLegacyPaymentEvidence(source LegacyFinancialSource, evidence []LegacyPaymentEvidence, cutover time.Time) (LegacyPaymentEvidenceCounts, error) {
	return ValidateLegacyPaymentEvidenceWithReferenceReview(source, evidence, cutover, nil, nil)
}

// ValidateLegacyPaymentEvidenceWithReferenceReview validates the selected
// economic payment rows after applying an already-verified reference review.
// excludedSourceRows identifies reviewed same-payment aliases and held rows;
// reviewedReferences contains exact repeated references dispositioned as
// distinct payments. Callers must derive both from a signed, source-bound review.
func ValidateLegacyPaymentEvidenceWithReferenceReview(source LegacyFinancialSource, evidence []LegacyPaymentEvidence, cutover time.Time, excludedSourceRows, reviewedReferences map[string]bool) (LegacyPaymentEvidenceCounts, error) {
	r := LegacyPaymentEvidenceCounts{}
	source = ExcludeLegacyFinancialPaymentRows(source, excludedSourceRows)
	checks := ReconcileLegacyFinancialSourceWithReviewedReferences(source, cutover, reviewedReferences)
	// Payment evidence cannot waive discrepancies or fabricate an installment.
	for reason := range checks.Reasons {
		if reason != "manual_payment_evidence_required" && reason != "installment_lock_evidence_required" {
			return r, ErrLegacyPaymentEvidence
		}
	}
	if len(evidence) == 0 || len(evidence) != len(source.Payments)+len(source.WaitlistPayments) {
		return r, ErrLegacyPaymentEvidence
	}
	type ledger struct {
		p     LegacyFinancialPayment
		email string
	}
	payments := map[string]ledger{}
	students, waitlist := map[string]string{}, map[string]string{}
	for _, s := range source.Students {
		students[s.ID] = s.EmailKey
	}
	for _, s := range source.Waitlist {
		waitlist[s.ID] = s.EmailKey
	}
	for _, p := range source.Payments {
		payments["payment_history:"+p.ID] = ledger{p, students[p.PartyID]}
	}
	for _, p := range source.WaitlistPayments {
		p.Gateway = "paystack"
		payments["waitlist_transactions:"+p.ID] = ledger{p, waitlist[p.PartyID]}
	}
	providerIDs := map[string]bool{}
	for _, e := range evidence {
		key := e.SourceTable + ":" + e.SourceID
		l, ok := payments[key]
		if !ok {
			return LegacyPaymentEvidenceCounts{}, ErrLegacyPaymentEvidence
		}
		delete(payments, key)
		amount, ok := legacyMinorAmount(l.p.Amount, true)
		money, err := NewMoney(e.AmountMinor, e.Currency)
		if !ok || err != nil || money.IsZero() || amount != e.AmountMinor || e.Currency != CurrencyNGN || e.Kind != l.p.Gateway || e.Reference != l.p.Reference || e.PayerEmailKey == "" || e.PayerEmailKey != l.email || e.SettledAt.IsZero() || e.SettledAt.After(cutover) || e.EvidenceRef == "" {
			return LegacyPaymentEvidenceCounts{}, ErrLegacyPaymentEvidence
		}
		if e.FeeMinor == nil {
			if e.FeeEvidenceRef != "" {
				return LegacyPaymentEvidenceCounts{}, ErrLegacyPaymentEvidence
			}
			r.FeesUnknown++
		} else {
			fee, err := NewMoney(*e.FeeMinor, e.Currency)
			if err != nil || fee.MinorUnits > e.AmountMinor || e.FeeEvidenceRef == "" {
				return LegacyPaymentEvidenceCounts{}, ErrLegacyPaymentEvidence
			}
			r.FeesReviewed++
		}
		switch e.Kind {
		case "paystack":
			if e.Status != "success" || validateExternalReference("provider_transaction_id", e.ProviderTransactionID) != nil || providerIDs[e.ProviderTransactionID] {
				return LegacyPaymentEvidenceCounts{}, ErrLegacyPaymentEvidence
			}
			providerIDs[e.ProviderTransactionID] = true
			r.PaystackPayments++
		case "manual":
			if e.Status != "approved" || e.ProviderTransactionID != "" {
				return LegacyPaymentEvidenceCounts{}, ErrLegacyPaymentEvidence
			}
			r.ManualPayments++
		default:
			return LegacyPaymentEvidenceCounts{}, ErrLegacyPaymentEvidence
		}
	}
	if len(payments) != 0 {
		return LegacyPaymentEvidenceCounts{}, ErrLegacyPaymentEvidence
	}
	return r, nil
}

// ExcludeLegacyFinancialPaymentRows returns a copy with explicitly held or
// same-payment alias rows removed from the economic projection. The original
// source snapshot remains untouched and is still fingerprinted in full.
func ExcludeLegacyFinancialPaymentRows(source LegacyFinancialSource, excluded map[string]bool) LegacyFinancialSource {
	if len(excluded) == 0 {
		return source
	}
	payments := make([]LegacyFinancialPayment, 0, len(source.Payments))
	for _, p := range source.Payments {
		if !excluded["payment_history:"+p.ID] {
			payments = append(payments, p)
		}
	}
	waitlistPayments := make([]LegacyFinancialPayment, 0, len(source.WaitlistPayments))
	for _, p := range source.WaitlistPayments {
		if !excluded["waitlist_transactions:"+p.ID] {
			waitlistPayments = append(waitlistPayments, p)
		}
	}
	source.Payments, source.WaitlistPayments = payments, waitlistPayments
	return source
}
