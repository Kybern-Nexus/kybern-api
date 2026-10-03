package billing

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func legacyPaymentGraphFixture(t *testing.T, amounts []int64) LegacyPaymentGraph {
	t.Helper()
	at := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Microsecond)
	p, err := NewPayment(PaymentID(uuid.NewString()), UserID(uuid.NewString()), PaymentPurposeAcademyEnrollment, SubjectID(uuid.NewString()), Money{MinorUnits: 200, Currency: CurrencyNGN}, at)
	if err != nil {
		t.Fatal(err)
	}
	g := LegacyPaymentGraph{}
	for i, amount := range amounts {
		settled := at.Add(time.Duration(i+1) * time.Minute)
		provider := PaymentProviderPaystack
		if i%2 == 1 {
			provider = PaymentProviderManual
		}
		tr, err := NewTransaction(TransactionID(uuid.NewString()), p, provider, "LEGACY-"+uuid.NewString(), Money{MinorUnits: amount, Currency: CurrencyNGN}, settled)
		if err != nil {
			t.Fatal(err)
		}
		if err := tr.Succeed("LEGACY-"+uuid.NewString(), "legacy_import", tr.Amount, Money{Currency: CurrencyNGN}, settled); err != nil {
			t.Fatal(err)
		}
		a, err := p.AllocateTransaction(AllocationID(uuid.NewString()), tr, tr.Amount, settled)
		if err != nil {
			t.Fatal(err)
		}
		r, err := NewReceipt(ReceiptID(uuid.NewString()), "MIG-"+strings.ToUpper(uuid.NewString()), tr, settled)
		if err != nil {
			t.Fatal(err)
		}
		g.Collections = append(g.Collections, LegacyPaymentCollection{Transaction: tr, Allocation: a, Receipt: r})
	}
	g.Payment = p
	return g
}

func TestLegacyPaymentGraph(t *testing.T) {
	for _, amounts := range [][]int64{nil, {100}, {100, 100}, {50, 50, 100}} {
		g := legacyPaymentGraphFixture(t, amounts)
		if err := g.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	g := legacyPaymentGraphFixture(t, []int64{100, 100})
	if strings.Contains(fmt.Sprintf("%+v", g), string(g.Payment.PayerUserID)) {
		t.Fatal("graph formatting leaks payer")
	}
	base, _ := json.Marshal(g)
	for name, change := range map[string]func(*LegacyPaymentGraph){
		"missing ledger":            func(g *LegacyPaymentGraph) { g.Collections = nil },
		"wrong total":               func(g *LegacyPaymentGraph) { g.Payment.AllocatedAmount.MinorUnits-- },
		"missing receipt":           func(g *LegacyPaymentGraph) { g.Collections[0].Receipt = Receipt{} },
		"wrong payer subject":       func(g *LegacyPaymentGraph) { g.Collections[0].Transaction.PaymentID = PaymentID(uuid.NewString()) },
		"wrong allocation":          func(g *LegacyPaymentGraph) { g.Collections[0].Allocation.Amount.MinorUnits-- },
		"wrong receipt amount":      func(g *LegacyPaymentGraph) { g.Collections[0].Receipt.Amount.MinorUnits-- },
		"wrong receipt transaction": func(g *LegacyPaymentGraph) { g.Collections[0].Receipt.TransactionID = TransactionID(uuid.NewString()) },
		"early receipt": func(g *LegacyPaymentGraph) {
			at := g.Payment.CreatedAt
			g.Collections[0].Receipt.IssuedAt = at
			g.Collections[0].Receipt.CreatedAt = at
		},
		"nonlegacy channel": func(g *LegacyPaymentGraph) { g.Collections[0].Transaction.Channel = "card" },
		"duplicate number":  func(g *LegacyPaymentGraph) { g.Collections[1].Receipt.Number = g.Collections[0].Receipt.Number },
		"duplicate ID":      func(g *LegacyPaymentGraph) { g.Collections[1].Allocation.ID = g.Collections[0].Allocation.ID },
		"submicrosecond date": func(g *LegacyPaymentGraph) {
			g.Collections[0].Receipt.CreatedAt = g.Collections[0].Receipt.CreatedAt.Add(time.Nanosecond)
			g.Collections[0].Receipt.IssuedAt = g.Collections[0].Receipt.CreatedAt
		},
		"unrepresentable date": func(g *LegacyPaymentGraph) {
			at := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
			g.Collections[0].Receipt.CreatedAt = at
			g.Collections[0].Receipt.IssuedAt = at
		},
	} {
		t.Run(name, func(t *testing.T) {
			var bad LegacyPaymentGraph
			_ = json.Unmarshal(base, &bad)
			change(&bad)
			if bad.Validate() != ErrLegacyPaymentGraph {
				t.Fatal("bad graph accepted")
			}
		})
	}
	g.Collections[0], g.Collections[1] = g.Collections[1], g.Collections[0]
	if g.Validate() != nil {
		t.Fatal("source ordering used instead of allocation chronology")
	}
	p := g.Payment
	p.AmountDue.MinorUnits = 9007199254740992
	q := p
	q.AmountDue.MinorUnits++
	if legacyModelsEqual(p, q) {
		t.Fatal("integer comparison lost precision above 2^53")
	}
	q = p
	q.CreatedAt = p.CreatedAt.In(time.FixedZone("offset", 3600))
	if !legacyModelsEqual(p, q) {
		t.Fatal("equivalent time zones compare differently")
	}
}
