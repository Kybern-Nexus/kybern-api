package billing

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"io"
	"time"
)

var ErrLegacyInstallmentGraph = errors.New("invalid legacy installment persistence graph")

// LegacyInstallmentGraph is a materialized historical snapshot, not import
// authority. The caller must bind original signed evidence/mappings/journal and
// any required Academy payment lock in the same transaction before exposure.
type LegacyInstallmentGraph struct {
	Payment      LegacyPaymentGraph
	Plan         InstallmentPlan
	Installments []Installment
	SnapshotAt   time.Time
}

func (LegacyInstallmentGraph) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEGACY INSTALLMENT GRAPH]")
}

func historicalInstallmentDate(at time.Time) bool {
	return !at.IsZero() && at.Nanosecond()%1000 == 0 && at.UTC().Year() >= 1 && at.UTC().Year() <= 9999
}

func (g LegacyInstallmentGraph) Validate() error {
	fail := func() error { return ErrLegacyInstallmentGraph }
	p, pay := g.Plan, g.Payment.Payment
	if g.Payment.Validate() != nil || p.Validate(pay) != nil || pay.Purpose != PaymentPurposeAcademyEnrollment ||
		p.ActivationEventID != nil || len(g.Installments) != p.Count || !historicalInstallmentDate(g.SnapshotAt) ||
		!historicalInstallmentDate(p.CohortStartsAt) || !historicalInstallmentDate(p.CreatedAt) ||
		!historicalInstallmentDate(p.UpdatedAt) || p.CreatedAt.Before(pay.CreatedAt) || p.UpdatedAt.Before(p.CreatedAt) || p.UpdatedAt.After(g.SnapshotAt) || pay.UpdatedAt.After(g.SnapshotAt) {
		return fail()
	}
	ledger := orderedLegacyCollections(g.Payment.Collections)
	for _, c := range ledger {
		if !c.Allocation.AllocatedAt.Equal(*c.Transaction.SucceededAt) {
			return fail()
		}
	}
	crossing := func(threshold int64) *time.Time {
		var sum int64
		for _, c := range ledger {
			sum += c.Allocation.Amount.MinorUnits
			if sum >= threshold {
				at := c.Allocation.AllocatedAt.UTC()
				return &at
			}
		}
		return nil
	}
	activated, completed := crossing(p.InitialAmount.MinorUnits), crossing(pay.AmountDue.MinorUnits)
	if !sameLegacyTime(activated, p.ActivatedAt) || !sameLegacyTime(completed, p.CompletedAt) {
		return fail()
	}
	status := InstallmentPlanStatusPending
	if activated != nil {
		status = InstallmentPlanStatusActive
	}
	if completed != nil {
		status = InstallmentPlanStatusPaid
	}
	if p.Status != status || activated != nil && (activated.Before(p.CreatedAt) || activated.After(p.UpdatedAt)) || completed != nil && completed.After(p.UpdatedAt) {
		return fail()
	}
	ids := map[InstallmentID]bool{}
	var cumulative int64
	for i, r := range g.Installments {
		if validateInstallmentID(r.ID) != nil || ids[r.ID] || r.PlanID != p.ID || r.Sequence != i+1 ||
			r.AmountDue.Currency != pay.AmountDue.Currency || r.AmountDue.MinorUnits <= 0 || r.AmountDue.MinorUnits > pay.AmountDue.MinorUnits-cumulative ||
			i == 0 && r.AmountDue.MinorUnits != p.InitialAmount.MinorUnits || !historicalInstallmentDate(r.CreatedAt) || !historicalInstallmentDate(r.UpdatedAt) ||
			r.CreatedAt.Before(p.CreatedAt) || r.UpdatedAt.Before(r.CreatedAt) || r.UpdatedAt.After(g.SnapshotAt) {
			return fail()
		}
		ids[r.ID] = true
		cumulative += r.AmountDue.MinorUnits
		if r.CumulativeDueMinor != cumulative {
			return fail()
		}
		for _, at := range []*time.Time{r.DueAt, r.PaidAt, r.OverdueAt} {
			if at != nil && (!historicalInstallmentDate(*at) || at.Before(r.CreatedAt)) {
				return fail()
			}
		}
		if activated == nil {
			if r.Status != InstallmentStatusScheduled || r.DueAt != nil || r.PaidAt != nil || r.OverdueAt != nil {
				return fail()
			}
			continue
		}
		due := *activated
		if i > 0 {
			anchor := p.CohortStartsAt.UTC()
			if activated.After(anchor) {
				anchor = *activated
			}
			due = anchor.AddDate(0, 0, p.IntervalDays*i)
		}
		paid := crossing(cumulative)
		if !sameLegacyTime(r.DueAt, &due) || !sameLegacyTime(r.PaidAt, paid) || paid != nil && paid.After(r.UpdatedAt) {
			return fail()
		}
		boundary := due.AddDate(0, 0, p.GraceDays)
		if r.OverdueAt != nil {
			if !r.OverdueAt.After(boundary) || r.OverdueAt.After(r.UpdatedAt) || paid != nil && r.OverdueAt.After(*paid) {
				return fail()
			}
		} else if paid == nil && boundary.Before(g.SnapshotAt) {
			return fail()
		}
		want := InstallmentStatusDue
		if r.OverdueAt != nil {
			want = InstallmentStatusOverdue
		}
		if paid != nil {
			want = InstallmentStatusPaid
		}
		if r.Status != want {
			return fail()
		}
	}
	if cumulative != pay.AmountDue.MinorUnits {
		return fail()
	}
	return nil
}

// The digest is structural provenance, not signature or replay authorization.
func (g LegacyInstallmentGraph) InitialDigest() ([32]byte, error) {
	if g.Validate() != nil {
		return [32]byte{}, ErrLegacyInstallmentGraph
	}
	return g.digest()
}

func (g LegacyInstallmentGraph) digest() ([32]byte, error) {
	// Dates are normalized on a copy; callers retain their original snapshots.
	utc := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		v := t.UTC()
		return &v
	}
	g.SnapshotAt = g.SnapshotAt.UTC()
	g.Plan.CohortStartsAt = g.Plan.CohortStartsAt.UTC()
	g.Plan.CreatedAt = g.Plan.CreatedAt.UTC()
	g.Plan.UpdatedAt = g.Plan.UpdatedAt.UTC()
	g.Plan.ActivatedAt = utc(g.Plan.ActivatedAt)
	g.Plan.CompletedAt = utc(g.Plan.CompletedAt)
	g.Installments = append([]Installment(nil), g.Installments...)
	for i := range g.Installments {
		r := &g.Installments[i]
		r.CreatedAt = r.CreatedAt.UTC()
		r.UpdatedAt = r.UpdatedAt.UTC()
		r.DueAt = utc(r.DueAt)
		r.PaidAt = utc(r.PaidAt)
		r.OverdueAt = utc(r.OverdueAt)
	}
	// Bind the complete original financial graph as well as the schedule.
	payment, err := legacyModelJSON(g.Payment.Payment)
	if err != nil {
		return [32]byte{}, ErrLegacyInstallmentGraph
	}
	collections := make([][]json.RawMessage, 0, len(g.Payment.Collections))
	for _, c := range orderedLegacyCollections(g.Payment.Collections) {
		row := make([]json.RawMessage, 0, 3)
		for _, model := range []any{c.Transaction, c.Allocation, c.Receipt} {
			b, e := legacyModelJSON(model)
			if e != nil {
				return [32]byte{}, ErrLegacyInstallmentGraph
			}
			row = append(row, b)
		}
		collections = append(collections, row)
	}
	raw, err := json.Marshal(struct {
		Format      string
		Payment     json.RawMessage
		Collections [][]json.RawMessage
		Plan        InstallmentPlan
		Rows        []Installment
		SnapshotAt  time.Time
	}{"billing-installment-v1", payment, collections, g.Plan, g.Installments, g.SnapshotAt})
	if err != nil {
		return [32]byte{}, ErrLegacyInstallmentGraph
	}
	return sha256.Sum256(raw), nil
}

func LockLegacyInstallments(ctx context.Context, tx database.Transaction) error {
	if tx == nil {
		return ErrLegacyInstallmentGraph
	}
	if err := LockLegacyPayments(ctx, tx); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `LOCK TABLE billing.installment_plans,billing.installments,billing.legacy_installment_receipts IN SHARE ROW EXCLUSIVE MODE`)
	return legacyPaymentStoreError(ctx, err)
}

// ImportLegacyInstallments inserts payment, schedule and receipt together.
// Caller owns bounded locks, authority, other domains, journal and COMMIT.
func ImportLegacyInstallments(ctx context.Context, tx database.Transaction, g LegacyInstallmentGraph) error {
	if tx == nil || g.Validate() != nil {
		return ErrLegacyInstallmentGraph
	}
	digest, err := g.digest()
	if err != nil {
		return err
	}
	if err = ImportLegacyPayment(ctx, tx, g.Payment); err != nil {
		return err
	}
	if err = insertInstallmentPlan(ctx, tx, g.Plan, g.Installments); err != nil {
		return legacyPaymentStoreError(ctx, err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO billing.legacy_installment_receipts(plan_id,payment_id,initial_activated_at,snapshot_at,initial_digest) VALUES($1::uuid,$2::uuid,$3,$4,$5)`, g.Plan.ID, g.Plan.PaymentID, g.Plan.ActivatedAt, g.SnapshotAt, digest[:])
	return legacyPaymentStoreError(ctx, err)
}

func InspectLegacyInstallments(ctx context.Context, tx database.Transaction, g LegacyInstallmentGraph) (present, matches bool, err error) {
	if tx == nil || g.Validate() != nil {
		return false, false, ErrLegacyInstallmentGraph
	}
	bp, bm, err := InspectLegacyPaymentGraph(ctx, tx, g.Payment)
	if err != nil || !bp {
		return bp, false, err
	}
	p, err := scanInstallmentPlan(tx.QueryRow(ctx, `SELECT id::text,payment_id::text,cohort_starts_at,initial_amount_minor,installment_count,interval_days,grace_days,status,activation_event_id::text,activated_at,completed_at,created_at,updated_at FROM billing.installment_plans WHERE payment_id=$1::uuid`, g.Plan.PaymentID), g.Payment.Payment.AmountDue.Currency)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, false, nil
	}
	if err != nil {
		return true, false, legacyPaymentStoreError(ctx, err)
	}
	// Canonical digest compares all plan/row fields and proof, not authority.
	rows, err := tx.Query(ctx, `SELECT id::text,plan_id::text,sequence,amount_due_minor,cumulative_due_minor,due_at,status,paid_at,overdue_at,created_at,updated_at FROM billing.installments WHERE plan_id=$1::uuid ORDER BY sequence`, p.ID)
	if err != nil {
		return true, false, legacyPaymentStoreError(ctx, err)
	}
	rs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Installment, error) {
		return scanInstallment(r, g.Payment.Payment.AmountDue.Currency)
	})
	if err != nil {
		return true, false, legacyPaymentStoreError(ctx, err)
	}
	expected, err := g.digest()
	if err != nil {
		return true, false, err
	}
	actual := g
	actual.Plan = p
	actual.Installments = rs
	digest, err := actual.digest()
	if err != nil {
		return true, false, err
	}
	var proof bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM billing.legacy_installment_receipts WHERE plan_id=$1::uuid AND payment_id=$2::uuid AND initial_activated_at IS NOT DISTINCT FROM $3::timestamptz AND snapshot_at=$4 AND initial_digest=$5)`, g.Plan.ID, g.Plan.PaymentID, g.Plan.ActivatedAt, g.SnapshotAt, expected[:]).Scan(&proof)
	return true, bm && proof && digest == expected, legacyPaymentStoreError(ctx, err)
}
