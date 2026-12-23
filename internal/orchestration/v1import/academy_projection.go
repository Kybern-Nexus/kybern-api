package v1import

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/legacyenrollment"
)

// Native proposals only: never persistence, replay authority or access grants.
type AcademyEnrollmentProjection struct {
	SourceStudentID string
	Financial       FinancialPaymentProjection
	Enrollment      academy.LegacyEnrollmentGraph
	Installments    *academy.LegacyInstallmentEnrollmentGraph
}

func (AcademyEnrollmentProjection) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED ACADEMY ENROLLMENT PROJECTION]")
}

// MaterializeAcademyEnrollments binds renewed lifecycle evidence to Billing's
// exact full/initial threshold. It consumes no caller-supplied native graphs.
func MaterializeAcademyEnrollments(v VerifiedFinancialWriteIntent, source billing.LegacyFinancialSource, at time.Time) ([]AcademyEnrollmentProjection, error) {
	if v.enrollment.config.Version != 2 {
		return nil, ErrConfig
	}
	payments, err := MaterializeFinancialPayments(v, source, at)
	if err != nil {
		return nil, err
	}
	decisions := map[string]AcademyEnrollmentDecision{}
	for _, d := range v.enrollment.config.Students {
		decisions[d.SourceID] = d
	}
	schedules := map[string]billing.LegacyInstallmentDecision{}
	for _, s := range v.plan.config.InstallmentDecisions {
		schedules[s.SourceStudentID] = s
	}
	result := []AcademyEnrollmentProjection{}
	for _, financial := range payments {
		d := decisions[financial.SourceStudentID]
		l := d.Lifecycle
		if d.Disposition != "candidate" || validateAcademyLifecycle(d, v.config.CutoverAt) != nil {
			return nil, ErrConfig
		}
		id := func(kind string) string { return financialEntityID(v.config.Config, kind, "students", d.SourceID) }
		ptr := func(at time.Time) *time.Time { utc := at.UTC(); return &utc }
		plan := academy.PaymentPlanFull
		if financial.Installments != nil {
			plan = academy.PaymentPlanInstallments
		}
		app := academy.Application{ID: academy.ApplicationID(id("application")), CohortID: academy.CohortID(d.CohortID), CourseID: academy.CourseID(d.CourseID), ApplicantUserID: academy.UserID(d.UserID), PaymentPlan: plan, Status: academy.ApplicationStatusSeatConfirmed, StartedAt: l.ApplicationStartedAt.UTC(), CreatedAt: l.ApplicationStartedAt.UTC(), SubmittedAt: ptr(l.ApplicationSubmittedAt), PaymentConfirmedAt: ptr(l.PaymentConfirmedAt), UpdatedAt: l.PaymentConfirmedAt.UTC()}
		p := l.Profile
		profile, err := academy.NewApplicationProfile(academy.ApplicationProfileID(id("application-profile")), app, academy.ApplicationProfileInput{FirstName: p.FirstName, LastName: p.LastName, Phone: p.Phone, CurrentRole: p.CurrentRole, LearningGoal: p.LearningGoal, ExperienceLevel: p.ExperienceLevel, HasLaptop: p.HasLaptop}, l.ApplicationSubmittedAt.UTC())
		if err != nil {
			return nil, ErrConfig
		}
		if profile.HasLaptop != nil {
			value := *profile.HasLaptop
			profile.HasLaptop = &value // Do not alias mutable reviewed input.
		}
		e := academy.Enrollment{ID: academy.EnrollmentID(id("enrollment")), ApplicationID: app.ID, CohortID: app.CohortID, CourseID: app.CourseID, UserID: app.ApplicantUserID, Status: d.Status, CreatedAt: l.EnrollmentCreatedAt.UTC(), ActivatedAt: ptr(l.ActivatedAt), UpdatedAt: l.ActivatedAt.UTC(), StatusChangedAt: l.ActivatedAt.UTC()}
		if d.Status == academy.EnrollmentStatusSuspended {
			e.SuspendedAt, e.SuspensionReason = ptr(*l.SuspendedAt), l.ReasonCode
			e.UpdatedAt, e.StatusChangedAt = l.SuspendedAt.UTC(), l.SuspendedAt.UTC()
		} else if d.Status == academy.EnrollmentStatusDisqualified {
			e.DisqualifiedAt, e.DisqualificationReason = ptr(*l.DisqualifiedAt), l.ReasonCode
			e.UpdatedAt, e.StatusChangedAt = l.DisqualifiedAt.UTC(), l.DisqualifiedAt.UTC()
		}
		g := academy.LegacyEnrollmentGraph{Application: app, Profile: profile, Enrollment: e}
		projected := AcademyEnrollmentProjection{SourceStudentID: d.SourceID, Financial: financial}
		if financial.Installments == nil {
			if legacyenrollment.ValidateFullPayment(g, financial.Payment) != nil {
				return nil, ErrConfig
			}
		} else {
			installments := academy.LegacyInstallmentEnrollmentGraph{Enrollment: g}
			if lock := schedules[d.SourceID].Plan.Lock; lock != nil {
				var installmentID string
				for _, row := range financial.Installments.Installments {
					if row.Sequence == lock.Sequence {
						installmentID = string(row.ID)
					}
				}
				lockID := academy.EnrollmentPaymentLockID(id("payment-lock"))
				g.Enrollment.PaymentLockID = &lockID
				if lock.LockedAt.After(g.Enrollment.UpdatedAt) {
					g.Enrollment.UpdatedAt = lock.LockedAt.UTC()
				}
				installments.Enrollment = g
				installments.Lock = &academy.LegacyCurrentPaymentLock{ID: lockID, EnrollmentID: g.Enrollment.ID, InstallmentID: installmentID, LockedAt: lock.LockedAt.UTC()}
			}
			if legacyenrollment.ValidateInstallmentEnrollment(installments, *financial.Installments) != nil {
				return nil, ErrConfig
			}
			projected.Installments = &installments
		}
		projected.Enrollment = g
		result = append(result, projected)
	}
	if v.validate(time.Now()) != nil {
		return nil, ErrConfig
	}
	return result, nil
}

type AcademyProjectionReport struct {
	FinancialWriteIntentReport
	EnrollmentGraphs            int  `json:"enrollment_graphs"`
	FullPaymentGraphs           int  `json:"full_payment_graphs"`
	InstallmentEnrollmentGraphs int  `json:"installment_enrollment_graphs"`
	CurrentPaymentLocks         int  `json:"current_payment_locks"`
	AcademyProjectionValidated  bool `json:"academy_projection_validated"`
}

func PreviewAcademyProjection(ctx context.Context, v VerifiedFinancialWriteIntent, sourceURL, targetURL string) (AcademyProjectionReport, error) {
	r := AcademyProjectionReport{FinancialWriteIntentReport: FinancialWriteIntentReport{Status: "blocked"}}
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
	graphs, err := MaterializeAcademyEnrollments(v, source, time.Now().UTC().Truncate(time.Microsecond))
	if err != nil {
		return r, err
	}
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	for _, g := range graphs {
		r.EnrollmentGraphs++
		if g.Installments == nil {
			r.FullPaymentGraphs++
		} else {
			r.InstallmentEnrollmentGraphs++
			if g.Installments.Lock != nil {
				r.CurrentPaymentLocks++
			}
		}
	}
	r.AcademyProjectionValidated = true
	r.Status = "academy_projection_validated_read_only"
	return r, nil
}
