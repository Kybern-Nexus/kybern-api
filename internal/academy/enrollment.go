package academy

import "time"

type EnrollmentStatus string

const (
	EnrollmentStatusPending      EnrollmentStatus = "pending"
	EnrollmentStatusActive       EnrollmentStatus = "active"
	EnrollmentStatusSuspended    EnrollmentStatus = "suspended"
	EnrollmentStatusCompleted    EnrollmentStatus = "completed"
	EnrollmentStatusCancelled    EnrollmentStatus = "cancelled"
	EnrollmentStatusDisqualified EnrollmentStatus = "disqualified"
)

func (status EnrollmentStatus) String() string {
	return string(status)
}

func (status EnrollmentStatus) valid() bool {
	switch status {
	case EnrollmentStatusPending,
		EnrollmentStatusActive,
		EnrollmentStatusSuspended,
		EnrollmentStatusCompleted,
		EnrollmentStatusCancelled,
		EnrollmentStatusDisqualified:
		return true
	default:
		return false
	}
}

type Enrollment struct {
	ID                     EnrollmentID
	ApplicationID          ApplicationID
	CohortID               CohortID
	CourseID               CourseID
	UserID                 UserID
	PaymentLockID          *EnrollmentPaymentLockID
	Status                 EnrollmentStatus
	StatusChangedAt        time.Time
	ActivatedAt            *time.Time
	SuspendedAt            *time.Time
	SuspensionReason       string
	CompletedAt            *time.Time
	CancelledAt            *time.Time
	CancellationReason     string
	DisqualifiedAt         *time.Time
	DisqualificationReason string
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

type LearnerEnrollment struct {
	Enrollment Enrollment
	Course     Course
	Cohort     Cohort
}

func NewEnrollment(id EnrollmentID, application Application, createdAt time.Time) (Enrollment, error) {
	if err := application.Validate(); err != nil {
		return Enrollment{}, err
	}
	if application.Status != ApplicationStatusSeatConfirmed {
		return Enrollment{}, invalidField("application_status", "must have a payment-confirmed seat before enrollment")
	}
	if createdAt.Before(application.UpdatedAt) {
		return Enrollment{}, invalidField("created_at", "must not precede seat confirmation")
	}

	enrollment := Enrollment{
		ID:              id,
		ApplicationID:   application.ID,
		CohortID:        application.CohortID,
		CourseID:        application.CourseID,
		UserID:          application.ApplicantUserID,
		Status:          EnrollmentStatusPending,
		StatusChangedAt: createdAt,
		CreatedAt:       createdAt,
		UpdatedAt:       createdAt,
	}
	if err := enrollment.Validate(); err != nil {
		return Enrollment{}, err
	}
	return enrollment, nil
}

func (enrollment Enrollment) Validate() error {
	if err := validateEnrollmentID(enrollment.ID); err != nil {
		return err
	}
	if err := validateApplicationID(enrollment.ApplicationID); err != nil {
		return err
	}
	if err := validateCohortID(enrollment.CohortID); err != nil {
		return err
	}
	if err := validateCourseID(enrollment.CourseID); err != nil {
		return err
	}
	if err := validateUserID("user_id", enrollment.UserID); err != nil {
		return err
	}
	if !enrollment.Status.valid() {
		return invalidField("enrollment_status", "is unsupported")
	}
	if enrollment.PaymentLockID != nil {
		if err := validateEnrollmentPaymentLockID(*enrollment.PaymentLockID); err != nil {
			return err
		}
	}
	if err := validateTimeline(enrollment.CreatedAt, enrollment.UpdatedAt); err != nil {
		return err
	}
	if err := validateWithinTimeline("status_changed_at", enrollment.StatusChangedAt, enrollment.CreatedAt, enrollment.UpdatedAt); err != nil {
		return err
	}
	for _, timestamp := range []struct {
		field string
		value *time.Time
	}{
		{field: "activated_at", value: enrollment.ActivatedAt},
		{field: "suspended_at", value: enrollment.SuspendedAt},
		{field: "completed_at", value: enrollment.CompletedAt},
		{field: "cancelled_at", value: enrollment.CancelledAt},
		{field: "disqualified_at", value: enrollment.DisqualifiedAt},
	} {
		if err := validateOptionalWithinTimeline(timestamp.field, timestamp.value, enrollment.CreatedAt, enrollment.UpdatedAt); err != nil {
			return err
		}
	}

	switch enrollment.Status {
	case EnrollmentStatusPending:
		if enrollment.hasLifecycleDetails() {
			return invalidField("enrollment_status", "conflicts with lifecycle fields")
		}
	case EnrollmentStatusActive:
		if enrollment.ActivatedAt == nil || enrollment.SuspendedAt != nil || enrollment.SuspensionReason != "" ||
			enrollment.CompletedAt != nil || enrollment.CancelledAt != nil || enrollment.CancellationReason != "" ||
			enrollment.DisqualifiedAt != nil || enrollment.DisqualificationReason != "" {
			return invalidField("enrollment_status", "conflicts with activation fields")
		}
	case EnrollmentStatusSuspended:
		if enrollment.ActivatedAt == nil || enrollment.SuspendedAt == nil ||
			enrollment.CompletedAt != nil || enrollment.CancelledAt != nil || enrollment.CancellationReason != "" ||
			enrollment.DisqualifiedAt != nil || enrollment.DisqualificationReason != "" {
			return invalidField("enrollment_status", "conflicts with suspension fields")
		}
		if enrollment.SuspendedAt.Before(*enrollment.ActivatedAt) {
			return invalidField("suspended_at", "must not precede activated_at")
		}
		if err := validateReason("suspension_reason", enrollment.SuspensionReason); err != nil {
			return err
		}
	case EnrollmentStatusCompleted:
		if enrollment.ActivatedAt == nil || enrollment.CompletedAt == nil ||
			enrollment.SuspendedAt != nil || enrollment.SuspensionReason != "" ||
			enrollment.CancelledAt != nil || enrollment.CancellationReason != "" ||
			enrollment.DisqualifiedAt != nil || enrollment.DisqualificationReason != "" {
			return invalidField("enrollment_status", "conflicts with completion fields")
		}
		if enrollment.CompletedAt.Before(*enrollment.ActivatedAt) {
			return invalidField("completed_at", "must not precede activated_at")
		}
	case EnrollmentStatusCancelled:
		if enrollment.CancelledAt == nil || enrollment.CompletedAt != nil ||
			enrollment.SuspendedAt != nil || enrollment.SuspensionReason != "" ||
			enrollment.DisqualifiedAt != nil || enrollment.DisqualificationReason != "" {
			return invalidField("enrollment_status", "conflicts with cancellation fields")
		}
		if err := validateReason("cancellation_reason", enrollment.CancellationReason); err != nil {
			return err
		}
	case EnrollmentStatusDisqualified:
		if enrollment.ActivatedAt == nil || enrollment.DisqualifiedAt == nil ||
			enrollment.SuspendedAt != nil || enrollment.SuspensionReason != "" ||
			enrollment.CompletedAt != nil || enrollment.CancelledAt != nil || enrollment.CancellationReason != "" {
			return invalidField("enrollment_status", "conflicts with disqualification fields")
		}
		if enrollment.DisqualifiedAt.Before(*enrollment.ActivatedAt) {
			return invalidField("disqualified_at", "must not precede activated_at")
		}
		if err := validateReason("disqualification_reason", enrollment.DisqualificationReason); err != nil {
			return err
		}
	}
	return nil
}

func (enrollment Enrollment) hasLifecycleDetails() bool {
	return enrollment.ActivatedAt != nil ||
		enrollment.SuspendedAt != nil ||
		enrollment.SuspensionReason != "" ||
		enrollment.CompletedAt != nil ||
		enrollment.CancelledAt != nil ||
		enrollment.CancellationReason != "" ||
		enrollment.DisqualifiedAt != nil ||
		enrollment.DisqualificationReason != ""
}

func (enrollment *Enrollment) Activate(at time.Time) error {
	return enrollment.transition(EnrollmentStatusActive, "", at)
}

func (enrollment *Enrollment) Suspend(reason string, at time.Time) error {
	return enrollment.transition(EnrollmentStatusSuspended, reason, at)
}

func (enrollment *Enrollment) Reactivate(at time.Time) error {
	return enrollment.transition(EnrollmentStatusActive, "", at)
}

func (enrollment *Enrollment) Complete(at time.Time) error {
	return enrollment.transition(EnrollmentStatusCompleted, "", at)
}

func (enrollment *Enrollment) Cancel(reason string, at time.Time) error {
	return enrollment.transition(EnrollmentStatusCancelled, reason, at)
}

func (enrollment *Enrollment) Disqualify(reason string, at time.Time) error {
	return enrollment.transition(EnrollmentStatusDisqualified, reason, at)
}

func (enrollment *Enrollment) Reinstate(at time.Time) error {
	return enrollment.transition(EnrollmentStatusActive, "", at)
}

func (enrollment *Enrollment) transition(next EnrollmentStatus, reason string, at time.Time) error {
	if enrollment == nil {
		return invalidField("enrollment", "is required")
	}
	if err := enrollment.Validate(); err != nil {
		return err
	}
	if err := validateMutationTime(at, enrollment.UpdatedAt); err != nil {
		return err
	}
	if !enrollmentTransitionAllowed(enrollment.Status, next) {
		return invalidTransition("enrollment", enrollment.Status, next)
	}
	if next == EnrollmentStatusSuspended {
		if err := validateReason("suspension_reason", reason); err != nil {
			return err
		}
	}
	if next == EnrollmentStatusCancelled {
		if err := validateReason("cancellation_reason", reason); err != nil {
			return err
		}
	}
	if next == EnrollmentStatusDisqualified {
		if err := validateReason("disqualification_reason", reason); err != nil {
			return err
		}
	}

	candidate := *enrollment
	candidate.Status = next
	candidate.StatusChangedAt = at
	candidate.UpdatedAt = at
	candidate.SuspendedAt = nil
	candidate.SuspensionReason = ""
	candidate.DisqualifiedAt = nil
	candidate.DisqualificationReason = ""
	switch next {
	case EnrollmentStatusActive:
		if candidate.ActivatedAt == nil {
			candidate.ActivatedAt = &at
		}
	case EnrollmentStatusSuspended:
		candidate.SuspendedAt = &at
		candidate.SuspensionReason = reason
	case EnrollmentStatusCompleted:
		candidate.CompletedAt = &at
	case EnrollmentStatusCancelled:
		candidate.CancelledAt = &at
		candidate.CancellationReason = reason
	case EnrollmentStatusDisqualified:
		candidate.DisqualifiedAt = &at
		candidate.DisqualificationReason = reason
	}
	if err := candidate.Validate(); err != nil {
		return err
	}
	*enrollment = candidate
	return nil
}

func enrollmentTransitionAllowed(from EnrollmentStatus, to EnrollmentStatus) bool {
	if to == EnrollmentStatusCancelled {
		return from == EnrollmentStatusPending ||
			from == EnrollmentStatusActive ||
			from == EnrollmentStatusSuspended
	}
	if to == EnrollmentStatusDisqualified {
		return from == EnrollmentStatusActive
	}
	switch from {
	case EnrollmentStatusPending:
		return to == EnrollmentStatusActive
	case EnrollmentStatusActive:
		return to == EnrollmentStatusSuspended || to == EnrollmentStatusCompleted
	case EnrollmentStatusSuspended:
		return to == EnrollmentStatusActive
	case EnrollmentStatusDisqualified:
		return to == EnrollmentStatusActive
	default:
		return false
	}
}

func (enrollment Enrollment) CanAccess() bool {
	return enrollment.Status == EnrollmentStatusActive && enrollment.PaymentLockID == nil
}
