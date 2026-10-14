package academy

import "time"

type CohortStatus string

const (
	CohortStatusDraft                 CohortStatus = "draft"
	CohortStatusAcceptingApplications CohortStatus = "accepting_applications"
	CohortStatusApplicationsClosed    CohortStatus = "applications_closed"
	CohortStatusActive                CohortStatus = "active"
	CohortStatusCompleted             CohortStatus = "completed"
	CohortStatusCancelled             CohortStatus = "cancelled"
)

func (status CohortStatus) String() string {
	return string(status)
}

func (status CohortStatus) valid() bool {
	switch status {
	case CohortStatusDraft,
		CohortStatusAcceptingApplications,
		CohortStatusApplicationsClosed,
		CohortStatusActive,
		CohortStatusCompleted,
		CohortStatusCancelled:
		return true
	default:
		return false
	}
}

type Cohort struct {
	ID                  CohortID
	Code                string
	Name                string
	Description         string
	Status              CohortStatus
	Capacity            int
	ApplicationsOpenAt  time.Time
	ApplicationsCloseAt time.Time
	StartsAt            time.Time
	EndsAt              time.Time
	StatusChangedAt     time.Time
	CompletedAt         *time.Time
	CancelledAt         *time.Time
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type NewCohortParams struct {
	ID                  CohortID
	Code                string
	Name                string
	Description         string
	Capacity            int
	ApplicationsOpenAt  time.Time
	ApplicationsCloseAt time.Time
	StartsAt            time.Time
	EndsAt              time.Time
	CreatedAt           time.Time
}

func NewCohort(params NewCohortParams) (Cohort, error) {
	cohort := Cohort{
		ID:                  params.ID,
		Code:                params.Code,
		Name:                params.Name,
		Description:         params.Description,
		Status:              CohortStatusDraft,
		Capacity:            params.Capacity,
		ApplicationsOpenAt:  params.ApplicationsOpenAt,
		ApplicationsCloseAt: params.ApplicationsCloseAt,
		StartsAt:            params.StartsAt,
		EndsAt:              params.EndsAt,
		StatusChangedAt:     params.CreatedAt,
		CreatedAt:           params.CreatedAt,
		UpdatedAt:           params.CreatedAt,
	}
	if err := cohort.Validate(); err != nil {
		return Cohort{}, err
	}
	return cohort, nil
}

func (cohort Cohort) Validate() error {
	if err := validateCohortID(cohort.ID); err != nil {
		return err
	}
	if err := validateCode("cohort_code", cohort.Code); err != nil {
		return err
	}
	if err := validateText("cohort_name", cohort.Name, true, maxNameLength); err != nil {
		return err
	}
	if err := validateText("cohort_description", cohort.Description, false, maxDescriptionLength); err != nil {
		return err
	}
	if !cohort.Status.valid() {
		return invalidField("cohort_status", "is unsupported")
	}
	if cohort.Capacity < 1 || cohort.Capacity > maxCohortCapacity {
		return invalidField("capacity", "must be between 1 and 10000")
	}
	if cohort.ApplicationsOpenAt.IsZero() {
		return invalidField("applications_open_at", "is required")
	}
	if !cohort.ApplicationsCloseAt.After(cohort.ApplicationsOpenAt) {
		return invalidField("applications_close_at", "must follow applications_open_at")
	}
	if cohort.StartsAt.Before(cohort.ApplicationsCloseAt) {
		return invalidField("starts_at", "must not precede applications_close_at")
	}
	if cohort.StartsAt.IsZero() {
		return invalidField("starts_at", "is required")
	}
	if !cohort.EndsAt.After(cohort.StartsAt) {
		return invalidField("ends_at", "must follow starts_at")
	}
	if err := validateTimeline(cohort.CreatedAt, cohort.UpdatedAt); err != nil {
		return err
	}
	if err := validateWithinTimeline("status_changed_at", cohort.StatusChangedAt, cohort.CreatedAt, cohort.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("completed_at", cohort.CompletedAt, cohort.CreatedAt, cohort.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("cancelled_at", cohort.CancelledAt, cohort.CreatedAt, cohort.UpdatedAt); err != nil {
		return err
	}

	switch cohort.Status {
	case CohortStatusCompleted:
		if cohort.CompletedAt == nil || cohort.CancelledAt != nil {
			return invalidField("cohort_status", "conflicts with completion fields")
		}
	case CohortStatusCancelled:
		if cohort.CancelledAt == nil || cohort.CompletedAt != nil {
			return invalidField("cohort_status", "conflicts with cancellation fields")
		}
	default:
		if cohort.CompletedAt != nil || cohort.CancelledAt != nil {
			return invalidField("cohort_status", "conflicts with terminal timestamps")
		}
	}
	return nil
}

func (cohort *Cohort) OpenApplications(at time.Time) error {
	return cohort.transition(CohortStatusAcceptingApplications, at)
}

func (cohort *Cohort) CloseApplications(at time.Time) error {
	return cohort.transition(CohortStatusApplicationsClosed, at)
}

func (cohort *Cohort) Start(at time.Time) error {
	return cohort.transition(CohortStatusActive, at)
}

func (cohort *Cohort) Complete(at time.Time) error {
	return cohort.transition(CohortStatusCompleted, at)
}

func (cohort *Cohort) Cancel(at time.Time) error {
	return cohort.transition(CohortStatusCancelled, at)
}

func (cohort *Cohort) transition(next CohortStatus, at time.Time) error {
	if cohort == nil {
		return invalidField("cohort", "is required")
	}
	if err := cohort.Validate(); err != nil {
		return err
	}
	if err := validateMutationTime(at, cohort.UpdatedAt); err != nil {
		return err
	}
	if !cohortTransitionAllowed(cohort.Status, next) {
		return invalidTransition("cohort", cohort.Status, next)
	}

	candidate := *cohort
	candidate.Status = next
	candidate.StatusChangedAt = at
	candidate.UpdatedAt = at
	if next == CohortStatusCompleted {
		candidate.CompletedAt = &at
	}
	if next == CohortStatusCancelled {
		candidate.CancelledAt = &at
	}
	if err := candidate.Validate(); err != nil {
		return err
	}
	*cohort = candidate
	return nil
}

func cohortTransitionAllowed(from CohortStatus, to CohortStatus) bool {
	if to == CohortStatusCancelled {
		return from == CohortStatusDraft ||
			from == CohortStatusAcceptingApplications ||
			from == CohortStatusApplicationsClosed ||
			from == CohortStatusActive
	}
	switch from {
	case CohortStatusDraft:
		return to == CohortStatusAcceptingApplications
	case CohortStatusAcceptingApplications:
		return to == CohortStatusApplicationsClosed
	case CohortStatusApplicationsClosed:
		return to == CohortStatusActive
	case CohortStatusActive:
		return to == CohortStatusCompleted
	default:
		return false
	}
}

func (cohort Cohort) AcceptsApplicationsAt(at time.Time) bool {
	if at.IsZero() || cohort.Status != CohortStatusAcceptingApplications {
		return false
	}
	return !at.Before(cohort.ApplicationsOpenAt) && at.Before(cohort.ApplicationsCloseAt)
}

// OpenForCourseAdmissions activates the intake gate without opening sibling courses.
func (cohort *Cohort) OpenForCourseAdmissions(at time.Time) error {
	if at.IsZero() || at.Before(cohort.UpdatedAt) || !at.Before(cohort.ApplicationsCloseAt) || !at.Before(cohort.StartsAt) {
		return invalidField("applications_open", "intake admissions have ended")
	}
	if cohort.Status == CohortStatusAcceptingApplications {
		return nil
	}
	if cohort.Status != CohortStatusDraft && cohort.Status != CohortStatusApplicationsClosed {
		return invalidTransition("cohort", cohort.Status, CohortStatusAcceptingApplications)
	}
	candidate := *cohort
	candidate.Status = CohortStatusAcceptingApplications
	candidate.StatusChangedAt = at
	candidate.UpdatedAt = at
	if err := candidate.Validate(); err != nil {
		return err
	}
	*cohort = candidate
	return nil
}
