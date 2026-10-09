package v1import

import (
	"fmt"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
)

// Explicitly reviewed evidence, not inferred from student creation/cohort state.
// Payment confirmation must later equal Billing's full/initial threshold instant.
type AcademyEnrollmentLifecycle struct {
	ApplicationStartedAt   time.Time                 `json:"application_started_at"`
	ApplicationSubmittedAt time.Time                 `json:"application_submitted_at"`
	PaymentConfirmedAt     time.Time                 `json:"payment_confirmed_at"`
	EnrollmentCreatedAt    time.Time                 `json:"enrollment_created_at"`
	ActivatedAt            time.Time                 `json:"activated_at"`
	SuspendedAt            *time.Time                `json:"suspended_at,omitempty"`
	DisqualifiedAt         *time.Time                `json:"disqualified_at,omitempty"`
	ReasonCode             string                    `json:"reason_code,omitempty"`
	EvidenceRef            string                    `json:"evidence_ref"`
	Profile                *AcademyHistoricalProfile `json:"profile"`
}

// Unknown historical fields remain empty/nil, never invented to satisfy the
// modern live form. The signed review audits this retrospective profile basis.
type AcademyHistoricalProfile struct {
	FirstName       string `json:"first_name,omitempty"`
	LastName        string `json:"last_name,omitempty"`
	Phone           string `json:"phone,omitempty"`
	CurrentRole     string `json:"current_role,omitempty"`
	LearningGoal    string `json:"learning_goal,omitempty"`
	ExperienceLevel string `json:"experience_level,omitempty"`
	HasLaptop       *bool  `json:"has_laptop,omitempty"`
	EvidenceRef     string `json:"evidence_ref"`
}

func (AcademyEnrollmentLifecycle) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED ACADEMY LIFECYCLE]")
}
func (AcademyHistoricalProfile) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED HISTORICAL PROFILE]")
}

func validateAcademyLifecycle(d AcademyEnrollmentDecision, cutoff time.Time) error {
	l := d.Lifecycle
	if l == nil || l.Profile == nil || !validRosterEvidence(l.EvidenceRef) || !validRosterEvidence(l.Profile.EvidenceRef) {
		return ErrConfig
	}
	for _, at := range []time.Time{l.ApplicationStartedAt, l.ApplicationSubmittedAt, l.PaymentConfirmedAt, l.EnrollmentCreatedAt, l.ActivatedAt} {
		if !projectionDate(at) || at.After(cutoff) {
			return ErrConfig
		}
	}
	for _, at := range []*time.Time{l.SuspendedAt, l.DisqualifiedAt} {
		if at != nil && (!projectionDate(*at) || at.After(cutoff)) {
			return ErrConfig
		}
	}
	// This temporary full-payment shape checks Academy-only native chronology.
	// It is never returned/persisted and proves neither payment nor import authority.
	app := academy.Application{ID: academy.ApplicationID(d.SourceID), CohortID: academy.CohortID(d.CohortID), CourseID: academy.CourseID(d.CourseID), ApplicantUserID: academy.UserID(d.UserID), PaymentPlan: academy.PaymentPlanFull, Status: academy.ApplicationStatusSeatConfirmed, StartedAt: l.ApplicationStartedAt, SubmittedAt: &l.ApplicationSubmittedAt, PaymentConfirmedAt: &l.PaymentConfirmedAt, CreatedAt: l.ApplicationStartedAt, UpdatedAt: l.PaymentConfirmedAt}
	p := l.Profile
	profile, err := academy.NewApplicationProfile(academy.ApplicationProfileID(d.SourceID), app, academy.ApplicationProfileInput{FirstName: p.FirstName, LastName: p.LastName, Phone: p.Phone, CurrentRole: p.CurrentRole, LearningGoal: p.LearningGoal, ExperienceLevel: p.ExperienceLevel, HasLaptop: p.HasLaptop}, l.ApplicationSubmittedAt)
	if err != nil {
		return ErrConfig
	}
	e := academy.Enrollment{ID: academy.EnrollmentID(d.SourceID), ApplicationID: app.ID, CohortID: app.CohortID, CourseID: app.CourseID, UserID: app.ApplicantUserID, Status: d.Status, CreatedAt: l.EnrollmentCreatedAt, ActivatedAt: &l.ActivatedAt, StatusChangedAt: l.ActivatedAt, UpdatedAt: l.ActivatedAt}
	switch d.Status {
	case academy.EnrollmentStatusActive:
		if l.SuspendedAt != nil || l.DisqualifiedAt != nil || l.ReasonCode != "" {
			return ErrConfig
		}
	case academy.EnrollmentStatusSuspended:
		if l.SuspendedAt == nil || l.DisqualifiedAt != nil || l.ReasonCode != "historical_administrative_suspension" {
			return ErrConfig
		}
		e.SuspendedAt = l.SuspendedAt
		e.SuspensionReason = l.ReasonCode
		e.StatusChangedAt = *l.SuspendedAt
		e.UpdatedAt = *l.SuspendedAt
	case academy.EnrollmentStatusDisqualified:
		if l.DisqualifiedAt == nil || l.SuspendedAt != nil || l.ReasonCode != "historical_disqualification" {
			return ErrConfig
		}
		e.DisqualifiedAt = l.DisqualifiedAt
		e.DisqualificationReason = l.ReasonCode
		e.StatusChangedAt = *l.DisqualifiedAt
		e.UpdatedAt = *l.DisqualifiedAt
	default:
		return ErrConfig
	}
	g := academy.LegacyEnrollmentGraph{Application: app, Profile: profile, Enrollment: e}
	if g.Validate() != nil {
		return ErrConfig
	}
	return nil
}
