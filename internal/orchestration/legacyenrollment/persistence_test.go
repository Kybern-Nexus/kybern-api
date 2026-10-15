package legacyenrollment

import (
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/google/uuid"
)

func require(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Native-domain fixtures, not V1 source transformation or signed apply evidence.
func catalogueFixture(t *testing.T) academy.LegacyCatalogueGraph {
	t.Helper()
	at := time.Now().UTC().Add(-60 * 24 * time.Hour).Truncate(time.Microsecond)
	h, err := academy.NewCohort(academy.NewCohortParams{ID: academy.CohortID(uuid.NewString()), Code: "legacy-cohort", Name: "Legacy cohort", Capacity: 40, CreatedAt: at, ApplicationsOpenAt: at.Add(time.Hour), ApplicationsCloseAt: at.Add(7 * 24 * time.Hour), StartsAt: at.Add(14 * 24 * time.Hour), EndsAt: at.Add(100 * 24 * time.Hour)})
	require(t, err)
	cid := academy.CourseID(uuid.NewString())
	instructor := academy.UserID(uuid.NewString())
	reviewer := academy.UserID(uuid.NewString())
	a, err := academy.NewCourseInstructorAssignment(academy.CourseInstructorAssignmentID(uuid.NewString()), cid, instructor, academy.CourseInstructorRoleLead, reviewer, at)
	require(t, err)
	c, err := academy.NewCourse(academy.NewCourseParams{ID: cid, CohortID: h.ID, LeadInstructor: a, Code: "devops", Name: "DevOps", TuitionAmountMinor: 200, CreatedAt: at})
	require(t, err)
	v, err := academy.NewCurriculumVersion(academy.CurriculumVersionID(uuid.NewString()), c, a, 1, at)
	require(t, err)
	wid := academy.CurriculumWeekID(uuid.NewString())
	m, err := academy.NewCurriculumMaterial(academy.CurriculumMaterialID(uuid.NewString()), wid, 1, academy.CurriculumMaterialDraft{Kind: academy.CurriculumMaterialKindLink, Title: "Reference", URL: "https://example.com/reference"}, at)
	require(t, err)
	w, err := academy.NewCurriculumWeek(wid, v.ID, 1, "Foundations", "", []academy.CurriculumMaterial{m}, at)
	require(t, err)
	content, err := academy.NewCurriculumContent(v.ID, []academy.CurriculumWeek{w}, at)
	require(t, err)
	require(t, v.Submit(a, at.Add(time.Minute)))
	r, err := v.Approve(academy.CurriculumReviewID(uuid.NewString()), reviewer, at.Add(2*time.Minute))
	require(t, err)
	// Catalogue graph assignments are explicit NEW approval-time decisions.
	a.AssignedAt = r.DecidedAt
	require(t, c.Publish(v, at.Add(3*time.Minute)))
	return academy.LegacyCatalogueGraph{Cohort: h, Course: c, Assignments: []academy.CourseInstructorAssignment{a}, Version: v, Review: r, Content: content}
}

func relationshipFixture(t *testing.T, catalogue academy.LegacyCatalogueGraph) (identity.LegacyPrincipal, academy.LegacyEnrollmentGraph, billing.LegacyPaymentGraph) {
	t.Helper()
	at := catalogue.Cohort.ApplicationsOpenAt
	u, err := identity.NewUser(identity.UserID(uuid.NewString()), uuid.NewString()+"@example.com", at)
	require(t, err)
	h := catalogue.Cohort
	require(t, h.OpenApplications(at))
	// Reconstruct the course's historical admissions state at application time;
	// importing the catalogue itself must not open new live admissions.
	courseAtApplication := catalogue.Course
	courseAtApplication.ApplicationsOpen = true
	a, err := academy.NewApplication(academy.ApplicationID(uuid.NewString()), h, courseAtApplication, academy.UserID(u.ID), at)
	require(t, err)
	p, err := academy.NewApplicationProfile(academy.ApplicationProfileID(uuid.NewString()), a, academy.ApplicationProfileInput{FirstName: "Ada", LastName: "Okafor"}, at)
	require(t, err)
	paid := at.Add(time.Hour)
	require(t, a.ConfirmSeat(paid))
	e, err := academy.NewEnrollment(academy.EnrollmentID(uuid.NewString()), a, paid)
	require(t, err)
	require(t, e.Activate(paid))
	pay, err := billing.NewPayment(billing.PaymentID(uuid.NewString()), billing.UserID(u.ID), billing.PaymentPurposeAcademyEnrollment, billing.SubjectID(a.ID), billing.Money{MinorUnits: 200, Currency: billing.CurrencyNGN}, at)
	require(t, err)
	tr, err := billing.NewTransaction(billing.TransactionID(uuid.NewString()), pay, billing.PaymentProviderPaystack, "LEGACY-"+uuid.NewString(), pay.AmountDue, at)
	require(t, err)
	require(t, tr.Succeed("LEGACY-"+uuid.NewString(), "legacy_import", tr.Amount, billing.Money{Currency: billing.CurrencyNGN}, paid))
	alloc, err := pay.AllocateTransaction(billing.AllocationID(uuid.NewString()), tr, tr.Amount, paid)
	require(t, err)
	receipt, err := billing.NewReceipt(billing.ReceiptID(uuid.NewString()), "MIG-"+strings.ToUpper(uuid.NewString()), tr, paid)
	require(t, err)
	return identity.LegacyPrincipal{User: u}, academy.LegacyEnrollmentGraph{Application: a, Profile: p, Enrollment: e}, billing.LegacyPaymentGraph{Payment: pay, Collections: []billing.LegacyPaymentCollection{{Transaction: tr, Allocation: alloc, Receipt: receipt}}}
}

func TestFullPaymentRelationshipValidation(t *testing.T) {
	c := catalogueFixture(t)
	_, a, b := relationshipFixture(t, c)
	require(t, ValidateFullPayment(a, b))
	for name, mutate := range map[string]func(*academy.LegacyEnrollmentGraph, *billing.LegacyPaymentGraph){
		"payer": func(a *academy.LegacyEnrollmentGraph, b *billing.LegacyPaymentGraph) {
			b.Payment.PayerUserID = billing.UserID(uuid.NewString())
		},
		"subject": func(a *academy.LegacyEnrollmentGraph, b *billing.LegacyPaymentGraph) {
			b.Payment.SubjectID = billing.SubjectID(uuid.NewString())
		},
		"confirmation instant": func(a *academy.LegacyEnrollmentGraph, b *billing.LegacyPaymentGraph) {
			at := a.Application.UpdatedAt.Add(-time.Minute)
			a.Application.PaymentConfirmedAt = &at
		},
		"no payment": func(a *academy.LegacyEnrollmentGraph, b *billing.LegacyPaymentGraph) { b.Collections = nil },
		"installments": func(a *academy.LegacyEnrollmentGraph, b *billing.LegacyPaymentGraph) {
			a.Application.PaymentPlan = academy.PaymentPlanInstallments
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, a, b := relationshipFixture(t, c)
			mutate(&a, &b)
			if ValidateFullPayment(a, b) == nil {
				t.Fatal("invalid relationship accepted")
			}
		})
	}
}

func TestSettlementDigest(t *testing.T) {
	_, a, b := relationshipFixture(t, catalogueFixture(t))
	original, err := Settlement(a, b)
	require(t, err)
	offset := time.FixedZone("same instant", 3600)
	a.Application.CreatedAt = a.Application.CreatedAt.In(offset)
	b.Collections[0].Transaction.CreatedAt = b.Collections[0].Transaction.CreatedAt.In(offset)
	equivalent, err := Settlement(a, b)
	require(t, err)
	if original.InitialDigest != equivalent.InitialDigest {
		t.Fatal("equivalent instants changed digest")
	}
	if b.Collections[0].Transaction.CreatedAt.Location() != offset {
		t.Fatal("caller graph mutated")
	}
	a.Profile.FirstName = "Changed"
	changed, err := Settlement(a, b)
	require(t, err)
	if original.InitialDigest == changed.InitialDigest {
		t.Fatal("changed graph retained digest")
	}
}
