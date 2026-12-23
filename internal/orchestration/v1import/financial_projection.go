package v1import

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strconv"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/google/uuid"
)

// A proposal, never write or replay authority. Subject IDs reserve the versioned
// application identity only; they do not prove Academy application persistence.
type FinancialPaymentProjection struct {
	SourceStudentID string
	Payment         billing.LegacyPaymentGraph
	Installments    *billing.LegacyInstallmentGraph
}

func (FinancialPaymentProjection) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED FINANCIAL PAYMENT PROJECTION]")
}

func financialEntityID(c Config, kind, table, source string) string {
	return uuid.NewSHA1(uuid.MustParse(c.Namespace), []byte("kybern-v1/academy-financial/"+kind+"/v1\x00"+c.SourceDatabase+"\x00"+table+"\x00"+source)).String()
}

func projectionDate(at time.Time) bool {
	return !at.IsZero() && at.Nanosecond()%1000 == 0 && at.UTC().Year() >= 1 && at.UTC().Year() <= 9999
}

// MaterializeFinancialPayments is pure. All source/domain reviews are repeated
// against the supplied source; the runtime caller must prove its fresh checksum.
// Preview reissue time is provisional. Actual apply must rebuild at its issuance
// time and record the actual graph under its own signed authority/journal.
func MaterializeFinancialPayments(v VerifiedFinancialWriteIntent, source billing.LegacyFinancialSource, at time.Time) ([]FinancialPaymentProjection, error) {
	c, p := v.config, v.plan.config
	fail := func() ([]FinancialPaymentProjection, error) { return nil, ErrConfig }
	if v.validate(time.Now()) != nil || !projectionDate(at) || at.After(time.Now()) || at.Before(c.ReviewedAt) || !at.Before(c.ExpiresAt) || (v.plan.payments.evidence.Version < 2 || v.plan.payments.evidence.Version > 4) {
		return fail()
	}
	evidence, tuition := v.plan.payments.evidence.Rows, v.plan.tuition.config.Students
	excluded, reviewed, err := financialReferenceSelection(source, v.plan.payments.referenceReview, v.plan.payments.evidence.Version >= 3)
	if err != nil {
		return nil, err
	}
	if _, err := billing.ValidateLegacyPaymentEvidenceWithReferenceReview(source, evidence, c.CutoverAt, excluded, reviewed); err != nil {
		return nil, err
	}
	if _, err := billing.ValidateLegacyInstallmentsWithReferenceReview(source, evidence, tuition, p.Obligations, p.Allocations, p.InstallmentDecisions, c.CutoverAt, excluded, reviewed); err != nil {
		return nil, err
	}
	if _, err := billing.ValidateLegacyReceipts(c.SourceDatabase, evidence, p.Allocations, p.ReceiptDecisions, c.CutoverAt, p.ReviewedAt); err != nil {
		return nil, err
	}
	byEvidence := map[string]billing.LegacyPaymentEvidence{}
	for _, e := range evidence {
		if e.FeeMinor == nil {
			return fail()
		}
		byEvidence[e.SourceTable+":"+e.SourceID] = e
	}
	byReceipt := map[string]billing.LegacyReceiptDecision{}
	for _, r := range p.ReceiptDecisions {
		byReceipt[r.SourceTable+":"+r.SourceID] = r
	}
	users := map[string]string{}
	for _, e := range v.enrollment.config.Students {
		users[e.SourceID] = e.UserID
	}
	obligations := map[string]billing.LegacyObligationProposal{}
	for _, o := range p.Obligations {
		obligations[o.SourceStudentID] = o
	}
	schedules := map[string]billing.LegacyInstallmentDecision{}
	for _, s := range p.InstallmentDecisions {
		schedules[s.SourceStudentID] = s
	}
	ledgers := map[string][]billing.LegacyPaymentEvidence{}
	for _, a := range p.Allocations {
		if a.Disposition == "allocate" {
			ledgers[a.SourceStudentID] = append(ledgers[a.SourceStudentID], byEvidence[a.SourceTable+":"+a.SourceID])
		}
	}
	decisions := append([]FinancialWriteDecision(nil), c.Students...)
	sort.Slice(decisions, func(i, j int) bool { return decisions[i].SourceStudentID < decisions[j].SourceStudentID })
	result := []FinancialPaymentProjection{}
	for _, d := range decisions {
		if d.Disposition == "hold" {
			continue
		}
		user, obligation := users[d.SourceStudentID], obligations[d.SourceStudentID]
		id := func(kind string) string { return financialEntityID(c.Config, kind, "students", d.SourceStudentID) }
		payment, err := billing.NewPayment(billing.PaymentID(id("payment")), billing.UserID(user), billing.PaymentPurposeAcademyEnrollment, billing.SubjectID(id("application")), billing.Money{MinorUnits: obligation.AmountDueMinor, Currency: obligation.Currency}, obligation.CreatedAt.UTC())
		if err != nil {
			return fail()
		}
		ledger := ledgers[d.SourceStudentID]
		sort.Slice(ledger, func(i, j int) bool {
			if ledger[i].SettledAt.Equal(ledger[j].SettledAt) {
				return financialEntityID(c.Config, "transaction", ledger[i].SourceTable, ledger[i].SourceID) < financialEntityID(c.Config, "transaction", ledger[j].SourceTable, ledger[j].SourceID)
			}
			return ledger[i].SettledAt.Before(ledger[j].SettledAt)
		})
		graph := billing.LegacyPaymentGraph{}
		for _, e := range ledger {
			cid := func(kind string) string { return financialEntityID(c.Config, kind, e.SourceTable, e.SourceID) }
			transaction, err := billing.NewTransaction(billing.TransactionID(cid("transaction")), payment, billing.PaymentProvider(e.Kind), e.Reference, billing.Money{MinorUnits: e.AmountMinor, Currency: e.Currency}, e.SettledAt.UTC())
			if err != nil {
				return fail()
			}
			providerID := e.ProviderTransactionID
			if e.Kind == "manual" {
				providerID = "legacy-import:" + cid("transaction")
			} // Local import identity, not a recovered provider ID.
			if transaction.Succeed(providerID, "legacy_import", transaction.Amount, billing.Money{MinorUnits: *e.FeeMinor, Currency: e.Currency}, e.SettledAt.UTC()) != nil {
				return fail()
			}
			allocation, err := payment.AllocateTransaction(billing.AllocationID(cid("allocation")), transaction, transaction.Amount, e.SettledAt.UTC())
			if err != nil {
				return fail()
			}
			r := byReceipt[e.SourceTable+":"+e.SourceID]
			issued := at.UTC()
			if r.Disposition == "historical" {
				issued = r.IssuedAt.UTC()
			}
			receipt, err := billing.NewReceipt(billing.ReceiptID(cid("receipt")), r.Number, transaction, issued)
			if err != nil {
				return fail()
			}
			graph.Collections = append(graph.Collections, billing.LegacyPaymentCollection{Transaction: transaction, Allocation: allocation, Receipt: receipt})
		}
		graph.Payment = payment
		if graph.Validate() != nil {
			return fail()
		}
		projected := FinancialPaymentProjection{SourceStudentID: d.SourceStudentID, Payment: graph}
		if schedule := schedules[d.SourceStudentID]; schedule.Disposition == "installments" {
			s := schedule.Plan
			copyTime := func(t *time.Time) *time.Time {
				if t == nil {
					return nil
				}
				v := t.UTC()
				return &v
			}
			updated := payment.UpdatedAt
			for _, r := range s.Installments {
				if r.OverdueAt != nil && r.OverdueAt.After(updated) {
					updated = r.OverdueAt.UTC()
				}
			}
			plan := billing.InstallmentPlan{ID: billing.InstallmentPlanID(id("installment-plan")), PaymentID: payment.ID, CohortStartsAt: s.CohortStartsAt.UTC(), InitialAmount: billing.Money{MinorUnits: s.InitialAmountMinor, Currency: payment.AmountDue.Currency}, Count: len(s.Installments), IntervalDays: s.IntervalDays, GraceDays: s.GraceDays, ActivatedAt: copyTime(s.ActivatedAt), CompletedAt: copyTime(s.CompletedAt), CreatedAt: payment.CreatedAt, UpdatedAt: updated, Status: billing.InstallmentPlanStatusPending}
			if plan.ActivatedAt != nil {
				plan.Status = billing.InstallmentPlanStatusActive
			}
			if plan.CompletedAt != nil {
				plan.Status = billing.InstallmentPlanStatusPaid
			}
			rows := make([]billing.Installment, 0, len(s.Installments))
			var cumulative int64
			for _, r := range s.Installments {
				cumulative += r.AmountDueMinor // Domain validation already bounds the sum.
				status := billing.InstallmentStatusScheduled
				if r.DueAt != nil {
					status = billing.InstallmentStatusDue
				}
				if r.OverdueAt != nil {
					status = billing.InstallmentStatusOverdue
				}
				if r.PaidAt != nil {
					status = billing.InstallmentStatusPaid
				}
				rows = append(rows, billing.Installment{ID: billing.InstallmentID(financialEntityID(c.Config, "installment", "students", d.SourceStudentID+"/"+strconv.Itoa(r.Sequence))), PlanID: plan.ID, Sequence: r.Sequence, AmountDue: billing.Money{MinorUnits: r.AmountDueMinor, Currency: payment.AmountDue.Currency}, CumulativeDueMinor: cumulative, DueAt: copyTime(r.DueAt), PaidAt: copyTime(r.PaidAt), OverdueAt: copyTime(r.OverdueAt), Status: status, CreatedAt: plan.CreatedAt, UpdatedAt: updated})
			}
			g := billing.LegacyInstallmentGraph{Payment: graph, Plan: plan, Installments: rows, SnapshotAt: c.CutoverAt.UTC()}
			if g.Validate() != nil {
				return fail()
			}
			projected.Installments = &g
		}
		result = append(result, projected)
	}
	if v.validate(time.Now()) != nil {
		return fail()
	}
	return result, nil
}

type FinancialProjectionReport struct {
	FinancialWriteIntentReport
	PaymentGraphs       int  `json:"payment_graphs"`
	InstallmentGraphs   int  `json:"installment_graphs"`
	Collections         int  `json:"collections"`
	ProjectionValidated bool `json:"projection_validated"`
}

func PreviewFinancialProjection(ctx context.Context, v VerifiedFinancialWriteIntent, sourceURL, targetURL string) (FinancialProjectionReport, error) {
	r := FinancialProjectionReport{FinancialWriteIntentReport: FinancialWriteIntentReport{Status: "blocked"}}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	base, err := ValidateFinancialWriteIntent(ctx, v, sourceURL, targetURL)
	r.FinancialWriteIntentReport = base
	if err != nil {
		return r, err
	}
	r.Status = "blocked"
	var source billing.LegacyFinancialSource
	s, err := inspectFinancialSource(ctx, sourceURL, v.config.CutoverAt, func(input billing.LegacyFinancialSource) { source = input })
	if err != nil {
		return r, err
	}
	if !s.Snapshot.matchesPin(v.config) || s.Snapshot.Database != v.config.SourceDatabase || s.Snapshot.Rows != v.config.SourceRows || s.Snapshot.SHA256 != v.config.SourceSHA256 {
		return r, ErrSource
	}
	graphs, err := MaterializeFinancialPayments(v, source, time.Now().UTC().Truncate(time.Microsecond))
	if err != nil {
		return r, err
	}
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	for _, g := range graphs {
		r.PaymentGraphs++
		r.Collections += len(g.Payment.Collections)
		if g.Installments != nil {
			r.InstallmentGraphs++
		}
	}
	r.ProjectionValidated = true
	r.Status = "financial_projection_validated_read_only"
	return r, nil
}
