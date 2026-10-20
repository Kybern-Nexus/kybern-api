package v1import

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/jackc/pgx/v5"
)

const FinancialSourceScope = "financial_source_reconciliation"

type FinancialSourceReport struct {
	Snapshot  Snapshot  `json:"snapshot"`
	CutoverAt time.Time `json:"cutover_at"`
	Status    string    `json:"status"`
	Currency  string    `json:"currency"`
	billing.LegacySourceReconciliation
	ProviderEvidenceVerified bool `json:"provider_evidence_verified"`
	ReviewedTuitionVerified  bool `json:"reviewed_tuition_verified"`
	TargetCompared           bool `json:"target_compared"`
	FinanciallyReconciled    bool `json:"financially_reconciled"`
	TargetWritten            bool `json:"target_written"`
	FullMigrationComplete    bool `json:"full_migration_complete"`
}

// ReconcileFinancialSource reads only the pinned V1 financial evidence. Its
// hashes bind raw source values but public output is restricted to aggregates.
func ReconcileFinancialSource(ctx context.Context, sourceURL string, cutover time.Time) (FinancialSourceReport, error) {
	return inspectFinancialSource(ctx, sourceURL, cutover, nil)
}

func inspectFinancialSource(ctx context.Context, sourceURL string, cutover time.Time, visit func(billing.LegacyFinancialSource)) (FinancialSourceReport, error) {
	if cutover.IsZero() || cutover.After(time.Now()) {
		return FinancialSourceReport{}, ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, tx, name, e := openSource(ctx, sourceURL)
	if e != nil {
		return FinancialSourceReport{}, e
	}
	defer conn.Close(context.Background())
	defer tx.Rollback(context.Background())
	return readFinancialSource(ctx, tx, name, cutover, visit)
}

// Share the pinned read-only snapshot with enrollment extraction during apply
// and target reconciliation.
func readFinancialSource(ctx context.Context, tx pgx.Tx, name string, cutover time.Time, visit func(billing.LegacyFinancialSource)) (FinancialSourceReport, error) {
	if _, e := tx.Exec(ctx, `SET LOCAL TIME ZONE 'UTC'; SET LOCAL statement_timeout='10s'`); e != nil {
		return FinancialSourceReport{}, ErrSource
	}
	source := billing.LegacyFinancialSource{}
	type fields map[string]*string
	value := func(f fields, k string) string { return stringValue(f[k]) }
	email := func(f fields) string {
		v, e := identity.NormalizeEmail(value(f, "email"))
		if e != nil {
			return ""
		}
		return v
	}
	queries := []struct {
		name, sql string
		visit     func(fields)
	}{
		{"students", `SELECT id::text,email FROM public.students`, func(f fields) {
			source.Students = append(source.Students, billing.LegacyFinancialStudent{ID: value(f, "id"), EmailKey: email(f)})
		}},
		{"student_billing", `SELECT student_id::text,total_due::text,total_paid::text,billing_status FROM public.student_billing`, func(f fields) {
			source.Bills = append(source.Bills, billing.LegacyFinancialBill{StudentID: value(f, "student_id"), TotalDue: value(f, "total_due"), TotalPaid: value(f, "total_paid"), Status: value(f, "billing_status")})
		}},
		{"payment_history", `SELECT id::text,student_id::text,amount_paid::text,gateway,reference_id,created_at FROM public.payment_history`, func(f fields) {
			source.Payments = append(source.Payments, billing.LegacyFinancialPayment{ID: value(f, "id"), PartyID: value(f, "student_id"), Amount: value(f, "amount_paid"), Gateway: value(f, "gateway"), Reference: value(f, "reference_id"), CreatedAt: value(f, "created_at")})
		}},
		{"waitlist", `SELECT id::text,email,total_amount_paid::text,deposit_paid::text FROM public.waitlist`, func(f fields) {
			source.Waitlist = append(source.Waitlist, billing.LegacyFinancialWaitlist{ID: value(f, "id"), EmailKey: email(f), TotalPaid: value(f, "total_amount_paid"), DepositPaid: value(f, "deposit_paid")})
		}},
		{"waitlist_transactions", `SELECT id::text,waitlist_id::text,amount::text,reference,created_at FROM public.waitlist_transactions`, func(f fields) {
			source.WaitlistPayments = append(source.WaitlistPayments, billing.LegacyFinancialPayment{ID: value(f, "id"), PartyID: value(f, "waitlist_id"), Amount: value(f, "amount"), Reference: value(f, "reference"), CreatedAt: value(f, "created_at")})
		}},
		{"cohort_applications", `SELECT id::text,email,reference,payment_status,created_at FROM public.cohort_applications`, func(f fields) {
			source.Applications = append(source.Applications, billing.LegacyFinancialApplication{ID: value(f, "id"), EmailKey: email(f), Reference: value(f, "reference"), Status: value(f, "payment_status"), CreatedAt: value(f, "created_at")})
		}},
	}
	var total int64
	for _, q := range queries {
		var count, largest, size int64
		if e := tx.QueryRow(ctx, `SELECT count(*),COALESCE(max(octet_length(row_to_json(s)::text)),0),COALESCE(sum(octet_length(row_to_json(s)::text)),0) FROM (`+q.sql+`) s`).Scan(&count, &largest, &size); e != nil || count > 10000 || largest > 1048576 || size > 67108864-total {
			return FinancialSourceReport{}, ErrSource
		}
		total += size
	}
	digest := sha256.New()
	digest.Write([]byte("kybern-v1/financial-source-snapshot/v1\n"))
	for _, q := range queries {
		rows, e := tx.Query(ctx, `SELECT row_to_json(s)::text FROM (`+q.sql+`) s ORDER BY row_to_json(s)::text COLLATE "C"`)
		if e != nil {
			return FinancialSourceReport{}, ErrSource
		}
		digest.Write([]byte(q.name + "\n"))
		for rows.Next() {
			var raw string
			if rows.Scan(&raw) != nil {
				rows.Close()
				return FinancialSourceReport{}, ErrSource
			}
			var f fields
			if json.Unmarshal([]byte(raw), &f) != nil {
				rows.Close()
				return FinancialSourceReport{}, ErrSource
			}
			digest.Write([]byte(raw))
			digest.Write([]byte("\n"))
			q.visit(f)
		}
		if rows.Err() != nil {
			rows.Close()
			return FinancialSourceReport{}, ErrSource
		}
		rows.Close()
	}
	pin := sourceManifest()
	checks := billing.ReconcileLegacyFinancialSource(source, cutover)
	r := FinancialSourceReport{Snapshot: Snapshot{Scope: FinancialSourceScope, SourceCommit: pin.Commit, MigrationTree: pin.MigrationTree, Database: name, Rows: int64(len(source.Payments) + len(source.WaitlistPayments)), SHA256: hex.EncodeToString(digest.Sum(nil))}, CutoverAt: cutover.UTC(), Status: "source_discrepancies", Currency: billing.CurrencyNGN.String(), LegacySourceReconciliation: checks}
	if checks.SourceChecksPassed {
		r.Status = "source_checks_passed_pending_external_reconciliation"
	}
	if visit != nil {
		visit(source)
	}
	return r, nil
}
