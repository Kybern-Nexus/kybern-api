package billing

import (
	"errors"
	"fmt"
	"io"
	"time"
)

var ErrLegacyTuitionReview = errors.New("legacy tuition does not match the reviewed financial source")

// LegacyTuitionDecision distinguishes original obligations from current prices.
// CatalogueAmountMinor is compared to Academy separately by orchestration.
type LegacyTuitionDecision struct {
	SourceID                   string   `json:"source_id"`
	Disposition                string   `json:"disposition"`
	HoldReason                 string   `json:"hold_reason,omitempty"`
	UserID                     string   `json:"user_id,omitempty"`
	CourseID                   string   `json:"course_id,omitempty"`
	TuitionAmountMinor         *int64   `json:"tuition_amount_minor,omitempty"`
	CatalogueAmountMinor       *int64   `json:"catalogue_amount_minor,omitempty"`
	Currency                   Currency `json:"currency,omitempty"`
	PriceBasis                 string   `json:"price_basis,omitempty"`
	EvidenceRef                string   `json:"evidence_ref"`
	HistoricalPriceEvidenceRef string   `json:"historical_price_evidence_ref,omitempty"`
}

func (LegacyTuitionDecision) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED TUITION REVIEW]")
}

type LegacyTuitionCounts struct{ Candidates, Held, HistoricalPrices, OutstandingBalances int }

// ValidateLegacyTuition validates only reviewed historical pricing. It does not
// authenticate payments or decide installments, allocations or activation.
func ValidateLegacyTuition(source LegacyFinancialSource, decisions []LegacyTuitionDecision, cutover time.Time) (LegacyTuitionCounts, error) {
	return ValidateLegacyTuitionWithReferenceReview(source, decisions, cutover, nil, nil)
}

func ValidateLegacyTuitionWithReferenceReview(source LegacyFinancialSource, decisions []LegacyTuitionDecision, cutover time.Time, excludedSourceRows, reviewedReferences map[string]bool) (LegacyTuitionCounts, error) {
	result := LegacyTuitionCounts{}
	source = ExcludeLegacyFinancialPaymentRows(source, excludedSourceRows)
	for reason := range ReconcileLegacyFinancialSourceWithReviewedReferences(source, cutover, reviewedReferences).Reasons {
		if reason != "manual_payment_evidence_required" && reason != "installment_lock_evidence_required" {
			return result, ErrLegacyTuitionReview
		}
	}
	if len(decisions) == 0 || len(decisions) != len(source.Students) {
		return result, ErrLegacyTuitionReview
	}
	bills := map[string]LegacyFinancialBill{}
	for _, b := range source.Bills {
		bills[b.StudentID] = b
	}
	seen := map[string]bool{}
	for _, d := range decisions {
		b, ok := bills[d.SourceID]
		if !ok || seen[d.SourceID] || d.EvidenceRef == "" {
			return LegacyTuitionCounts{}, ErrLegacyTuitionReview
		}
		seen[d.SourceID] = true
		if d.Disposition == "hold" {
			if d.TuitionAmountMinor != nil || d.CatalogueAmountMinor != nil || d.Currency != "" || d.PriceBasis != "" || d.HistoricalPriceEvidenceRef != "" || d.UserID != "" || d.CourseID != "" {
				return LegacyTuitionCounts{}, ErrLegacyTuitionReview
			}
			switch d.HoldReason {
			case "historical_price_unresolved", "mapping_unresolved", "source_state_unresolved":
			default:
				return LegacyTuitionCounts{}, ErrLegacyTuitionReview
			}
			result.Held++
			continue
		}
		due, valid := legacyMinorAmount(b.TotalDue, true)
		paid, paidValid := legacyMinorAmount(b.TotalPaid, false)
		if d.Disposition != "candidate" || d.HoldReason != "" || d.TuitionAmountMinor == nil || d.CatalogueAmountMinor == nil || !valid || !paidValid || *d.TuitionAmountMinor != due || *d.CatalogueAmountMinor < 0 || d.Currency != CurrencyNGN || d.UserID == "" || d.CourseID == "" {
			return LegacyTuitionCounts{}, ErrLegacyTuitionReview
		}
		switch d.PriceBasis {
		case "catalogue":
			if due != *d.CatalogueAmountMinor || d.HistoricalPriceEvidenceRef != "" {
				return LegacyTuitionCounts{}, ErrLegacyTuitionReview
			}
		case "historical":
			if due == *d.CatalogueAmountMinor || d.HistoricalPriceEvidenceRef == "" {
				return LegacyTuitionCounts{}, ErrLegacyTuitionReview
			}
			result.HistoricalPrices++
		default:
			return LegacyTuitionCounts{}, ErrLegacyTuitionReview
		}
		result.Candidates++
		if paid < due {
			result.OutstandingBalances++
		}
	}
	return result, nil
}
