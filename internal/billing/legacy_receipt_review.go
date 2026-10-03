package billing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

var ErrLegacyReceiptReview = errors.New("legacy receipt proposal does not match the reviewed payment plan")

type LegacyReceiptDecision struct {
	SourceTable string     `json:"source_table"`
	SourceID    string     `json:"source_id"`
	Disposition string     `json:"disposition"`
	Number      string     `json:"number,omitempty"`
	AmountMinor int64      `json:"amount_minor,omitempty"`
	Currency    Currency   `json:"currency,omitempty"`
	IssuedAt    *time.Time `json:"issued_at,omitempty"`
	HoldReason  string     `json:"hold_reason,omitempty"`
	EvidenceRef string     `json:"evidence_ref"`
}
type LegacyReceiptCounts struct{ Historical, Reissues, Held int }

// LegacyReissueReceiptNumber is stable across runs and namespaces. It is a
// proposed new Kybern number, never presented as a recovered V1 receipt number.
func LegacyReissueReceiptNumber(sourceDatabase string, e LegacyPaymentEvidence) string {
	h := sha256.Sum256([]byte(sourceDatabase + "\x00" + e.SourceTable + "\x00" + e.SourceID + "\x00" + e.Reference))
	return "MIG-" + strings.ToUpper(hex.EncodeToString(h[:28]))
}

func ValidateLegacyReceipts(sourceDatabase string, payments []LegacyPaymentEvidence, allocations []LegacyAllocationProposal, decisions []LegacyReceiptDecision, cutoff, reviewedAt time.Time) (LegacyReceiptCounts, error) {
	fail := func() (LegacyReceiptCounts, error) { return LegacyReceiptCounts{}, ErrLegacyReceiptReview }
	if sourceDatabase == "" || cutoff.IsZero() || !reviewedAt.After(cutoff) || len(payments) == 0 || len(payments) != len(allocations) || len(payments) != len(decisions) {
		return fail()
	}
	byKey := map[string]LegacyPaymentEvidence{}
	for _, p := range payments {
		key := p.SourceTable + ":" + p.SourceID
		if _, exists := byKey[key]; exists || p.SourceID == "" || p.AmountMinor <= 0 || p.Currency != CurrencyNGN || p.SettledAt.IsZero() || p.SettledAt.After(cutoff) {
			return fail()
		}
		byKey[key] = p
	}
	allocation := map[string]string{}
	for _, a := range allocations {
		key := a.SourceTable + ":" + a.SourceID
		if _, ok := byKey[key]; !ok || allocation[key] != "" || a.Disposition != "hold" && a.Disposition != "allocate" {
			return fail()
		}
		allocation[key] = a.Disposition
	}
	numbers := map[string]bool{}
	r := LegacyReceiptCounts{}
	for _, d := range decisions {
		key := d.SourceTable + ":" + d.SourceID
		p, ok := byKey[key]
		if !ok || d.EvidenceRef == "" {
			return fail()
		}
		delete(byKey, key)
		if d.Disposition == "hold" {
			if d.Number != "" || d.AmountMinor != 0 || d.Currency != "" || d.IssuedAt != nil {
				return fail()
			}
			if allocation[key] == "hold" {
				if d.HoldReason != "payment_allocation_held" {
					return fail()
				}
			} else {
				switch d.HoldReason {
				case "receipt_evidence_missing", "receipt_reissue_review_required":
				default:
					return fail()
				}
			}
			r.Held++
			continue
		}
		if allocation[key] != "allocate" || d.HoldReason != "" || validateReceiptNumber(d.Number) != nil || numbers[d.Number] || d.AmountMinor != p.AmountMinor || d.Currency != p.Currency {
			return fail()
		}
		numbers[d.Number] = true
		switch d.Disposition {
		case "historical":
			if d.IssuedAt == nil || d.IssuedAt.IsZero() || d.IssuedAt.Before(p.SettledAt) || d.IssuedAt.After(cutoff) || strings.HasPrefix(d.Number, "MIG-") {
				return fail()
			}
			r.Historical++
		case "reissue":
			// A new receipt is issued at actual future import time. A review may
			// authorize reissue, but may not fabricate its issuance timestamp.
			if d.IssuedAt != nil || d.Number != LegacyReissueReceiptNumber(sourceDatabase, p) {
				return fail()
			}
			r.Reissues++
		default:
			return fail()
		}
	}
	if len(byKey) != 0 {
		return fail()
	}
	return r, nil
}

// Collision checking is Billing-owned and read-only. Existing receipts require
// later adapter provenance/replay reconciliation, not assumed equivalence here.
func InspectLegacyReceiptNumbers(ctx context.Context, tx database.DBTX, decisions []LegacyReceiptDecision) error {
	numbers := []string{}
	for _, d := range decisions {
		if d.Disposition != "hold" {
			numbers = append(numbers, d.Number)
		}
	}
	if len(numbers) == 0 {
		return nil
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM billing.receipts WHERE number=ANY($1::text[]))`, numbers).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrLegacyReceiptReview
	}
	return nil
}
