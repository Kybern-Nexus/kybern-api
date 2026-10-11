package academy

import (
	"fmt"
	"testing"
	"time"
)

func TestLegacyApplicationGraphValidation(t *testing.T) {
	a := newTestApplication(t)
	a.Status = ApplicationStatusDraft
	a.SubmittedAt = nil
	p, e := NewApplicationProfile(workflowProfileID, a, ApplicationProfileInput{FirstName: "Private", LastName: "Applicant"}, a.CreatedAt)
	requireNoError(t, e)
	g := LegacyApplicationGraph{Application: a, Profile: p}
	requireNoError(t, g.Validate())
	for _, mutate := range []func(*LegacyApplicationGraph){
		func(g *LegacyApplicationGraph) { g.Application.Status = ApplicationStatusPaymentPending },
		func(g *LegacyApplicationGraph) { g.Profile.ApplicationID = workflowApplicationID },
		func(g *LegacyApplicationGraph) { g.Profile.CreatedAt = g.Application.CreatedAt.Add(-time.Hour) },
		func(g *LegacyApplicationGraph) { g.Profile.UpdatedAt = g.Profile.UpdatedAt.Add(time.Nanosecond) },
		func(g *LegacyApplicationGraph) { g.Application.PaymentConfirmedAt = &g.Application.UpdatedAt },
	} {
		v := g
		mutate(&v)
		if v.Validate() == nil {
			t.Fatal("invalid unpaid graph accepted")
		}
	}
	if out := fmt.Sprintf("%+v", g); out != "[REDACTED LEGACY APPLICATION GRAPH]" {
		t.Fatal("private graph logged")
	}
}
