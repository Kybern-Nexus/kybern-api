package billing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var ErrLegacyPaymentGraph = errors.New("invalid legacy payment persistence graph")
var ErrLegacyPaymentConflict = errors.New("legacy billing target conflicts with reviewed graph")
var ErrLegacyPaymentStore = errors.New("legacy billing persistence unavailable")

// LegacyPaymentGraph is a materialized, already reviewed candidate. This
// domain-owned adapter cannot approve a signature, resolve an Academy subject,
// generate IDs, infer fees, or decide a receipt's issuance policy.
type LegacyPaymentGraph struct {
	Payment     Payment
	Collections []LegacyPaymentCollection
}
type LegacyPaymentCollection struct {
	Transaction Transaction
	Allocation  Allocation
	Receipt     Receipt
}

func (LegacyPaymentGraph) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEGACY BILLING GRAPH]")
}

func legacyPaymentStoreError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.Code == "23505" || pg.Code == "23514" || pg.Code == "23503") {
		return ErrLegacyPaymentConflict
	}
	return ErrLegacyPaymentStore
}

func (g LegacyPaymentGraph) Validate() error {
	if g.Payment.Validate() != nil || len(g.Collections) > 20000 || g.Payment.Status == PaymentStatusCancelled {
		return ErrLegacyPaymentGraph
	}
	p, err := NewPayment(g.Payment.ID, g.Payment.PayerUserID, g.Payment.Purpose, g.Payment.SubjectID, g.Payment.AmountDue, g.Payment.CreatedAt)
	if err != nil {
		return ErrLegacyPaymentGraph
	}
	collections := orderedLegacyCollections(g.Collections)
	ids, numbers, refs, providerIDs := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	date := func(at time.Time) bool {
		return !at.IsZero() && at.Nanosecond()%1000 == 0 && at.UTC().Year() >= 1 && at.UTC().Year() <= 9999
	}
	for _, at := range []time.Time{g.Payment.CreatedAt, g.Payment.UpdatedAt, g.Payment.StatusChangedAt} {
		if !date(at) {
			return ErrLegacyPaymentGraph
		}
	}
	for _, c := range collections {
		t, a, r := c.Transaction, c.Allocation, c.Receipt
		if t.Validate() != nil || a.Validate() != nil || r.Validate() != nil || t.Status != TransactionStatusSucceeded || t.Channel != "legacy_import" || t.PaymentID != p.ID || a.PaymentID != p.ID || r.PaymentID != p.ID || a.TransactionID != t.ID || r.TransactionID != t.ID || !a.Amount.Equal(t.Amount) || !r.Amount.Equal(t.Amount) || t.CreatedAt.Before(p.CreatedAt) || r.IssuedAt.Before(t.UpdatedAt) {
			return ErrLegacyPaymentGraph
		}
		for _, id := range []string{string(t.ID), string(a.ID), string(r.ID)} {
			if ids[id] {
				return ErrLegacyPaymentGraph
			}
			ids[id] = true
		}
		ref := t.Provider.String() + ":" + t.ProviderReference
		pid := t.Provider.String() + ":" + t.ProviderTransactionID
		if numbers[r.Number] || refs[ref] || providerIDs[pid] {
			return ErrLegacyPaymentGraph
		}
		numbers[r.Number] = true
		refs[ref] = true
		providerIDs[pid] = true
		for _, at := range []time.Time{t.CreatedAt, t.UpdatedAt, t.StatusChangedAt, *t.SucceededAt, a.AllocatedAt, a.CreatedAt, r.IssuedAt, r.CreatedAt} {
			if !date(at) {
				return ErrLegacyPaymentGraph
			}
		}
		got, err := p.AllocateTransaction(a.ID, t, a.Amount, a.AllocatedAt)
		if err != nil || !legacyModelsEqual(got, a) {
			return ErrLegacyPaymentGraph
		}
	}
	if !legacyModelsEqual(p, g.Payment) {
		return ErrLegacyPaymentGraph
	}
	return nil
}

func orderedLegacyCollections(input []LegacyPaymentCollection) []LegacyPaymentCollection {
	output := append([]LegacyPaymentCollection(nil), input...)
	sort.Slice(output, func(i, j int) bool {
		a, b := output[i], output[j]
		if a.Allocation.AllocatedAt.Equal(b.Allocation.AllocatedAt) {
			return a.Transaction.ID < b.Transaction.ID
		}
		return a.Allocation.AllocatedAt.Before(b.Allocation.AllocatedAt)
	})
	return output
}

// JSON gives value comparisons without Go time.Location/monotonic metadata.
// Normalize zones, but reject lossy precision rather than silently truncate it.
func legacyModelsEqual(a, b any) bool {
	canonical := func(v any) ([]byte, error) {
		ptr := func(at *time.Time) *time.Time {
			if at == nil {
				return nil
			}
			utc := at.UTC()
			return &utc
		}
		switch x := v.(type) {
		case Payment:
			x.CreatedAt = x.CreatedAt.UTC()
			x.UpdatedAt = x.UpdatedAt.UTC()
			x.StatusChangedAt = x.StatusChangedAt.UTC()
			x.PaidAt = ptr(x.PaidAt)
			x.CancelledAt = ptr(x.CancelledAt)
			v = x
		case Transaction:
			x.CreatedAt = x.CreatedAt.UTC()
			x.UpdatedAt = x.UpdatedAt.UTC()
			x.StatusChangedAt = x.StatusChangedAt.UTC()
			x.SucceededAt = ptr(x.SucceededAt)
			x.FailedAt = ptr(x.FailedAt)
			v = x
		case Allocation:
			x.CreatedAt = x.CreatedAt.UTC()
			x.AllocatedAt = x.AllocatedAt.UTC()
			v = x
		case Receipt:
			x.CreatedAt = x.CreatedAt.UTC()
			x.IssuedAt = x.IssuedAt.UTC()
			v = x
		}
		return json.Marshal(v)
	}
	x, xe := canonical(a)
	y, ye := canonical(b)
	return xe == nil && ye == nil && bytes.Equal(x, y)
}

// LockLegacyPayments coordinates insertion/inspection with live collections.
// The caller owns a bounded transaction and must call this before inspection.
func LockLegacyPayments(ctx context.Context, tx database.Transaction) error {
	if tx == nil {
		return ErrLegacyPaymentGraph
	}
	_, err := tx.Exec(ctx, `SET LOCAL lock_timeout='5s'; LOCK TABLE billing.payments,billing.transactions,billing.allocations,billing.receipts IN SHARE ROW EXCLUSIVE MODE`)
	return legacyPaymentStoreError(ctx, err)
}

// ImportLegacyPayment is INSERT-only and silent. The caller owns authorization,
// reviewed Academy linkage, mappings, immutable provenance/journal and COMMIT.
// A later installment/Academy/provenance failure must roll this transaction back.
// It never adopts an existing row, issues notifications or commits independently.
func ImportLegacyPayment(ctx context.Context, tx database.Transaction, g LegacyPaymentGraph) error {
	if tx == nil || g.Validate() != nil {
		return ErrLegacyPaymentGraph
	}
	p, _ := NewPayment(g.Payment.ID, g.Payment.PayerUserID, g.Payment.Purpose, g.Payment.SubjectID, g.Payment.AmountDue, g.Payment.CreatedAt)
	if _, err := insertPayment(ctx, tx, p); err != nil {
		return legacyPaymentStoreError(ctx, err)
	}
	for _, c := range orderedLegacyCollections(g.Collections) {
		if _, err := insertTransaction(ctx, tx, c.Transaction); err != nil {
			return legacyPaymentStoreError(ctx, err)
		}
		if err := insertAllocation(ctx, tx, c.Allocation); err != nil {
			return legacyPaymentStoreError(ctx, err)
		}
		if err := insertReceipt(ctx, tx, c.Receipt); err != nil {
			return legacyPaymentStoreError(ctx, err)
		}
		if _, err := p.AllocateTransaction(c.Allocation.ID, c.Transaction, c.Allocation.Amount, c.Allocation.AllocatedAt); err != nil {
			return ErrLegacyPaymentGraph
		}
		if err := persistAllocatedPayment(ctx, tx, p); err != nil {
			return legacyPaymentStoreError(ctx, err)
		}
	}
	return nil
}

// InspectLegacyPaymentGraph is exact content comparison, NOT replay authority.
// The caller must first prove its own immutable import provenance; matching
// arbitrary live rows cannot be adopted. Additional collections cause mismatch.
func InspectLegacyPaymentGraph(ctx context.Context, tx database.Transaction, g LegacyPaymentGraph) (present, matches bool, err error) {
	if tx == nil || g.Validate() != nil {
		return false, false, ErrLegacyPaymentGraph
	}
	p, err := scanPayment(tx.QueryRow(ctx, `SELECT `+paymentProjection+` FROM billing.payments WHERE id=$1::uuid OR (purpose=$2 AND subject_id=$3::uuid) ORDER BY id LIMIT 1`, g.Payment.ID, g.Payment.Purpose, g.Payment.SubjectID))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, legacyPaymentStoreError(ctx, err)
	}
	if !legacyModelsEqual(p, g.Payment) {
		return true, false, nil
	}
	var nt, na, nr int
	if err = tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM billing.transactions WHERE payment_id=$1::uuid),(SELECT count(*) FROM billing.allocations WHERE payment_id=$1::uuid),(SELECT count(*) FROM billing.receipts WHERE payment_id=$1::uuid)`, p.ID).Scan(&nt, &na, &nr); err != nil {
		return true, false, legacyPaymentStoreError(ctx, err)
	}
	if nt != len(g.Collections) || na != nt || nr != nt {
		return true, false, nil
	}
	for _, c := range g.Collections {
		t, e := scanTransaction(tx.QueryRow(ctx, `SELECT id::text,payment_id::text,provider,provider_reference,provider_transaction_id,channel,amount_minor,fee_minor,currency,status,status_changed_at,succeeded_at,failed_at,failure_code,created_at,updated_at FROM billing.transactions WHERE id=$1::uuid`, c.Transaction.ID))
		if errors.Is(e, pgx.ErrNoRows) {
			return true, false, nil
		}
		if e != nil {
			return true, false, legacyPaymentStoreError(ctx, e)
		}
		if !legacyModelsEqual(t, c.Transaction) {
			return true, false, nil
		}
		var a Allocation
		e = tx.QueryRow(ctx, `SELECT id::text,payment_id::text,transaction_id::text,amount_minor,currency,allocated_at,created_at FROM billing.allocations WHERE id=$1::uuid`, c.Allocation.ID).Scan(&a.ID, &a.PaymentID, &a.TransactionID, &a.Amount.MinorUnits, &a.Amount.Currency, &a.AllocatedAt, &a.CreatedAt)
		if errors.Is(e, pgx.ErrNoRows) {
			return true, false, nil
		}
		if e != nil {
			return true, false, legacyPaymentStoreError(ctx, e)
		}
		if !legacyModelsEqual(a, c.Allocation) {
			return true, false, nil
		}
		var r Receipt
		e = tx.QueryRow(ctx, `SELECT id::text,number,payment_id::text,transaction_id::text,amount_minor,currency,issued_at,created_at FROM billing.receipts WHERE id=$1::uuid`, c.Receipt.ID).Scan(&r.ID, &r.Number, &r.PaymentID, &r.TransactionID, &r.Amount.MinorUnits, &r.Amount.Currency, &r.IssuedAt, &r.CreatedAt)
		if errors.Is(e, pgx.ErrNoRows) {
			return true, false, nil
		}
		if e != nil {
			return true, false, legacyPaymentStoreError(ctx, e)
		}
		if !legacyModelsEqual(r, c.Receipt) {
			return true, false, nil
		}
	}
	return true, true, nil
}
