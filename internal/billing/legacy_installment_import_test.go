package billing

import (
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"testing"
	"time"
)

func legacyInstallmentFixture(t *testing.T, amounts []int64) LegacyInstallmentGraph {
	t.Helper()
	pay := legacyPaymentGraphFixture(t, amounts)
	at := pay.Payment.CreatedAt
	terms := InstallmentPlanTerms{InitialAmount: Money{MinorUnits: 80, Currency: CurrencyNGN}, Count: 3, IntervalDays: 30, GraceDays: 3, CohortStartsAt: at.Add(time.Hour)}
	plan, rows, err := NewInstallmentPlan(InstallmentPlanID(uuid.NewString()), pay.Payment, terms, []InstallmentID{InstallmentID(uuid.NewString()), InstallmentID(uuid.NewString()), InstallmentID(uuid.NewString())}, at)
	if err != nil {
		t.Fatal(err)
	}
	// Explicit uneven historical schedule, never silently re-split by live terms.
	values := []int64{80, 50, 70}
	var cumulative int64
	crossing := func(n int64) *time.Time {
		var total int64
		for _, c := range orderedLegacyCollections(pay.Collections) {
			total += c.Allocation.Amount.MinorUnits
			if total >= n {
				v := c.Allocation.AllocatedAt
				return &v
			}
		}
		return nil
	}
	plan.ActivatedAt = crossing(80)
	plan.CompletedAt = crossing(200)
	plan.UpdatedAt = pay.Payment.UpdatedAt
	if plan.ActivatedAt != nil {
		plan.Status = InstallmentPlanStatusActive
	}
	if plan.CompletedAt != nil {
		plan.Status = InstallmentPlanStatusPaid
	}
	for i := range rows {
		r := &rows[i]
		r.AmountDue.MinorUnits = values[i]
		cumulative += values[i]
		r.CumulativeDueMinor = cumulative
		r.UpdatedAt = plan.UpdatedAt
		if plan.ActivatedAt != nil {
			due := *plan.ActivatedAt
			if i > 0 {
				due = terms.CohortStartsAt.AddDate(0, 0, 30*i)
			}
			r.DueAt = &due
			r.PaidAt = crossing(cumulative)
			r.Status = InstallmentStatusDue
			if r.PaidAt != nil {
				r.Status = InstallmentStatusPaid
			}
		}
	}
	return LegacyInstallmentGraph{Payment: pay, Plan: plan, Installments: rows, SnapshotAt: time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)}
}

func TestLegacyInstallmentGraph(t *testing.T) {
	for _, amounts := range [][]int64{nil, {50}, {100}, {100, 100}} {
		g := legacyInstallmentFixture(t, amounts)
		if err := g.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	g := legacyInstallmentFixture(t, []int64{100, 100})
	raw, _ := json.Marshal(g)
	for name, change := range map[string]func(*LegacyInstallmentGraph){
		"fake activation event": func(g *LegacyInstallmentGraph) { s := uuid.NewString(); g.Plan.ActivationEventID = &s },
		"activation instant":    func(g *LegacyInstallmentGraph) { v := g.Plan.ActivatedAt.Add(time.Second); g.Plan.ActivatedAt = &v },
		"missing row":           func(g *LegacyInstallmentGraph) { g.Installments = g.Installments[:2] },
		"duplicate id":          func(g *LegacyInstallmentGraph) { g.Installments[1].ID = g.Installments[0].ID },
		"amount":                func(g *LegacyInstallmentGraph) { g.Installments[1].AmountDue.MinorUnits++ },
		"sequence":              func(g *LegacyInstallmentGraph) { g.Installments[1].Sequence = 3 },
		"ownership":             func(g *LegacyInstallmentGraph) { g.Installments[1].PlanID = InstallmentPlanID(uuid.NewString()) },
		"cumulative":            func(g *LegacyInstallmentGraph) { g.Installments[1].CumulativeDueMinor++ },
		"currency":              func(g *LegacyInstallmentGraph) { g.Installments[0].AmountDue.Currency = "USD" },
		"due date": func(g *LegacyInstallmentGraph) {
			v := g.Installments[1].DueAt.Add(time.Hour)
			g.Installments[1].DueAt = &v
		},
		"state":            func(g *LegacyInstallmentGraph) { g.Plan.Status = InstallmentPlanStatusActive },
		"precision":        func(g *LegacyInstallmentGraph) { g.SnapshotAt = g.SnapshotAt.Add(time.Nanosecond) },
		"future lifecycle": func(g *LegacyInstallmentGraph) { g.SnapshotAt = g.Plan.CreatedAt },
	} {
		t.Run(name, func(t *testing.T) {
			var bad LegacyInstallmentGraph
			_ = json.Unmarshal(raw, &bad)
			change(&bad)
			if bad.Validate() == nil {
				t.Fatal("invalid graph accepted")
			}
		})
	}
	if fmt.Sprintf("%+v", g) != "[REDACTED LEGACY INSTALLMENT GRAPH]" {
		t.Fatal("graph leaks")
	}
	a, _ := g.digest()
	g.Plan.CreatedAt = g.Plan.CreatedAt.In(time.FixedZone("offset", 3600))
	b, _ := g.digest()
	if a != b {
		t.Fatal("same instant digest drift")
	}
	g.Payment.Payment.PayerUserID = UserID(uuid.NewString())
	changed, _ := g.digest()
	if changed == b {
		t.Fatal("payment content absent from provenance")
	}
}

func TestLegacyInstallmentOverdueEvidence(t *testing.T) {
	g := legacyInstallmentFixture(t, []int64{100})
	overdue := g.Installments[1].DueAt.AddDate(0, 0, g.Plan.GraceDays).Add(time.Second)
	g.Installments[1].Status = InstallmentStatusOverdue
	g.Installments[1].OverdueAt = &overdue
	g.Installments[1].UpdatedAt = overdue
	g.Plan.UpdatedAt = overdue
	g.SnapshotAt = overdue
	if err := g.Validate(); err != nil {
		t.Fatal("reviewed overdue schedule rejected", err)
	}
	boundary := overdue.Add(-time.Second)
	g.Installments[1].OverdueAt = &boundary
	if g.Validate() == nil {
		t.Fatal("non-strict grace boundary accepted")
	}
	g.Installments[1].OverdueAt = nil
	g.Installments[1].Status = InstallmentStatusDue
	if g.Validate() == nil {
		t.Fatal("missing overdue evidence accepted")
	}
}
