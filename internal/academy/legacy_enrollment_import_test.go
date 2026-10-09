package academy

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func legacyEnrollmentFixture(t *testing.T) LegacyEnrollmentGraph {
	t.Helper()
	a := newTestApplication(t)
	requireNoError(t, a.ConfirmSeat(a.UpdatedAt.Add(time.Hour)))
	p, err := NewApplicationProfile(workflowProfileID, a, ApplicationProfileInput{FirstName: "Ada", LastName: "Okafor"}, a.CreatedAt)
	requireNoError(t, err)
	e, err := NewEnrollment(testEnrollmentID, a, a.UpdatedAt)
	requireNoError(t, err)
	requireNoError(t, e.Activate(e.UpdatedAt))
	return LegacyEnrollmentGraph{Application: a, Profile: p, Enrollment: e}
}

func TestLegacyEnrollmentGraphValidation(t *testing.T) {
	g := legacyEnrollmentFixture(t)
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	// Missing historical form responses stay missing, never invented.
	if g.Profile.HasLaptop != nil || g.Profile.LearningGoal != "" {
		t.Fatal("invented form values")
	}
	for name, mutate := range map[string]func(*LegacyEnrollmentGraph){
		"wrong profile": func(g *LegacyEnrollmentGraph) { g.Profile.ApplicationID = workflowApplicationID },
		"wrong learner": func(g *LegacyEnrollmentGraph) { g.Enrollment.UserID = workflowOtherUserID },
		"wrong course":  func(g *LegacyEnrollmentGraph) { g.Enrollment.CourseID = testOtherCourseID },
		"wrong cohort":  func(g *LegacyEnrollmentGraph) { g.Enrollment.CohortID = testOtherCohortID },
		"unconfirmed": func(g *LegacyEnrollmentGraph) {
			g.Application.Status = ApplicationStatusPaymentPending
			g.Application.PaymentConfirmedAt = nil
		},
		"installments deferred": func(g *LegacyEnrollmentGraph) { g.Application.PaymentPlan = PaymentPlanInstallments },
		"lock deferred": func(g *LegacyEnrollmentGraph) {
			id := EnrollmentPaymentLockID(workflowOtherUserID)
			g.Enrollment.PaymentLockID = &id
		},
		"early enrollment": func(g *LegacyEnrollmentGraph) { g.Enrollment.CreatedAt = g.Application.CreatedAt },
		"early profile":    func(g *LegacyEnrollmentGraph) { g.Profile.CreatedAt = g.Application.CreatedAt.Add(-time.Hour) },
		"precision":        func(g *LegacyEnrollmentGraph) { g.Profile.UpdatedAt = g.Profile.UpdatedAt.Add(time.Nanosecond) },
		"unrepresentable":  func(g *LegacyEnrollmentGraph) { g.Profile.UpdatedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC) },
	} {
		t.Run(name, func(t *testing.T) {
			g := legacyEnrollmentFixture(t)
			mutate(&g)
			if g.Validate() == nil {
				t.Fatal("invalid graph accepted")
			}
		})
	}
	for _, status := range []EnrollmentStatus{EnrollmentStatusSuspended, EnrollmentStatusCompleted, EnrollmentStatusCancelled, EnrollmentStatusDisqualified} {
		t.Run(string(status), func(t *testing.T) {
			g := legacyEnrollmentFixture(t)
			at := g.Enrollment.UpdatedAt.Add(time.Hour)
			var err error
			switch status {
			case EnrollmentStatusSuspended:
				err = g.Enrollment.Suspend("Reviewed historical restriction", at)
			case EnrollmentStatusCompleted:
				err = g.Enrollment.Complete(at)
			case EnrollmentStatusCancelled:
				err = g.Enrollment.Cancel("Reviewed cancellation", at)
			case EnrollmentStatusDisqualified:
				err = g.Enrollment.Disqualify("Reviewed disqualification", at)
			}
			requireNoError(t, err)
			requireNoError(t, g.Validate())
		})
	}
}

func TestLegacyEnrollmentComparisonAndPrivacy(t *testing.T) {
	g := legacyEnrollmentFixture(t)
	a := g.Application
	a.CreatedAt = a.CreatedAt.In(time.FixedZone("offset", 3600))
	if !legacyEnrollmentModelsEqual(a, g.Application) {
		t.Fatal("equivalent instant differs")
	}
	p := g.Profile
	p.FirstName = "Different"
	if legacyEnrollmentModelsEqual(p, g.Profile) {
		t.Fatal("changed form adopted")
	}
	for _, verb := range []string{"%v", "%+v", "%#v"} {
		out := fmt.Sprintf(verb, g)
		if strings.Contains(out, "Ada") || out != "[REDACTED LEGACY ACADEMY ENROLLMENT GRAPH]" {
			t.Fatal("graph not redacted")
		}
	}
}

func TestLegacyEnrollmentSettlementValidation(t *testing.T) {
	g := legacyEnrollmentFixture(t)
	p := LegacyEnrollmentSettlement{PaymentID: string(workflowOtherUserID), PayerUserID: g.Application.ApplicantUserID, AmountMinor: 200, Currency: "NGN", PaidAt: *g.Application.PaymentConfirmedAt, InitialDigest: [32]byte{1}}
	requireNoError(t, p.Validate(g))
	if fmt.Sprintf("%+v", p) != "[REDACTED LEGACY ENROLLMENT SETTLEMENT]" {
		t.Fatal("settlement not redacted")
	}
	for name, mutate := range map[string]func(*LegacyEnrollmentSettlement){
		"payment id": func(p *LegacyEnrollmentSettlement) { p.PaymentID = "not-a-uuid" },
		"payer":      func(p *LegacyEnrollmentSettlement) { p.PayerUserID = workflowOtherUserID },
		"amount":     func(p *LegacyEnrollmentSettlement) { p.AmountMinor = 0 },
		"currency":   func(p *LegacyEnrollmentSettlement) { p.Currency = "USD" },
		"instant":    func(p *LegacyEnrollmentSettlement) { p.PaidAt = p.PaidAt.Add(time.Minute) },
		"digest":     func(p *LegacyEnrollmentSettlement) { p.InitialDigest = [32]byte{} },
	} {
		t.Run(name, func(t *testing.T) {
			invalid := p
			mutate(&invalid)
			if invalid.Validate(g) == nil {
				t.Fatal("invalid settlement accepted")
			}
		})
	}
}
