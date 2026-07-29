package academy

import "time"

type ApplicationStatus string

const (
	ApplicationStatusSubmitted ApplicationStatus = "submitted"
	ApplicationStatusAccepted  ApplicationStatus = "accepted"
	ApplicationStatusRejected  ApplicationStatus = "rejected"
	ApplicationStatusWithdrawn ApplicationStatus = "withdrawn"
)

func (status ApplicationStatus) String() string {
	return string(status)
}

func (status ApplicationStatus) valid() bool {
	return status == ApplicationStatusSubmitted ||
		status == ApplicationStatusAccepted ||
		status == ApplicationStatusRejected ||
		status == ApplicationStatusWithdrawn
}

type Application struct {
	ID              ApplicationID
	CohortID        CohortID
	CourseID        CourseID
	ApplicantUserID UserID
	Status          ApplicationStatus
	SubmittedAt     time.Time
	DecidedAt       *time.Time
	DecidedByUserID *UserID
	DecisionReason  string
	WithdrawnAt     *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func NewApplication(
	id ApplicationID,
	cohort Cohort,
	course Course,
	applicantUserID UserID,
	submittedAt time.Time,
) (Application, error) {
	if err := cohort.Validate(); err != nil {
		return Application{}, err
	}
	if err := course.Validate(); err != nil {
		return Application{}, err
	}
	if course.CohortID != cohort.ID {
		return Application{}, invalidField("course_id", "must belong to the selected cohort")
	}
	if !cohort.AcceptsApplicationsAt(submittedAt) {
		return Application{}, invalidField("cohort_status", "must accept applications at submission time")
	}
	if !course.AcceptsApplications() {
		return Application{}, invalidField("course_status", "must be published for applications")
	}

	application := Application{
		ID:              id,
		CohortID:        cohort.ID,
		CourseID:        course.ID,
		ApplicantUserID: applicantUserID,
		Status:          ApplicationStatusSubmitted,
		SubmittedAt:     submittedAt,
		CreatedAt:       submittedAt,
		UpdatedAt:       submittedAt,
	}
	if err := application.Validate(); err != nil {
		return Application{}, err
	}
	return application, nil
}

func (application Application) Validate() error {
	if err := validateApplicationID(application.ID); err != nil {
		return err
	}
	if err := validateCohortID(application.CohortID); err != nil {
		return err
	}
	if err := validateCourseID(application.CourseID); err != nil {
		return err
	}
	if err := validateUserID("applicant_user_id", application.ApplicantUserID); err != nil {
		return err
	}
	if !application.Status.valid() {
		return invalidField("application_status", "is unsupported")
	}
	if err := validateTimeline(application.CreatedAt, application.UpdatedAt); err != nil {
		return err
	}
	if err := validateWithinTimeline("submitted_at", application.SubmittedAt, application.CreatedAt, application.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("decided_at", application.DecidedAt, application.CreatedAt, application.UpdatedAt); err != nil {
		return err
	}
	if application.DecidedByUserID != nil {
		if err := validateUserID("decided_by_user_id", *application.DecidedByUserID); err != nil {
			return err
		}
	}
	if err := validateOptionalWithinTimeline("withdrawn_at", application.WithdrawnAt, application.CreatedAt, application.UpdatedAt); err != nil {
		return err
	}

	switch application.Status {
	case ApplicationStatusSubmitted:
		if application.DecidedAt != nil || application.DecidedByUserID != nil || application.DecisionReason != "" || application.WithdrawnAt != nil {
			return invalidField("application_status", "conflicts with decision fields")
		}
	case ApplicationStatusAccepted:
		if application.DecidedAt == nil || application.DecidedByUserID == nil || application.DecisionReason != "" || application.WithdrawnAt != nil {
			return invalidField("application_status", "conflicts with acceptance fields")
		}
	case ApplicationStatusRejected:
		if application.DecidedAt == nil || application.DecidedByUserID == nil || application.WithdrawnAt != nil {
			return invalidField("application_status", "conflicts with rejection fields")
		}
		if err := validateReason("decision_reason", application.DecisionReason); err != nil {
			return err
		}
	case ApplicationStatusWithdrawn:
		if application.WithdrawnAt == nil || application.DecidedAt != nil || application.DecidedByUserID != nil || application.DecisionReason != "" {
			return invalidField("application_status", "conflicts with withdrawal fields")
		}
	}
	return nil
}

func (application *Application) Accept(decidedBy UserID, at time.Time) error {
	return application.decide(ApplicationStatusAccepted, decidedBy, "", at)
}

func (application *Application) Reject(decidedBy UserID, reason string, at time.Time) error {
	return application.decide(ApplicationStatusRejected, decidedBy, reason, at)
}

func (application *Application) decide(next ApplicationStatus, decidedBy UserID, reason string, at time.Time) error {
	if application == nil {
		return invalidField("application", "is required")
	}
	if err := application.Validate(); err != nil {
		return err
	}
	if err := validateMutationTime(at, application.UpdatedAt); err != nil {
		return err
	}
	if application.Status != ApplicationStatusSubmitted ||
		(next != ApplicationStatusAccepted && next != ApplicationStatusRejected) {
		return invalidTransition("application", application.Status, next)
	}
	if err := validateUserID("decided_by_user_id", decidedBy); err != nil {
		return err
	}
	if next == ApplicationStatusRejected {
		if err := validateReason("decision_reason", reason); err != nil {
			return err
		}
	}

	candidate := *application
	candidate.Status = next
	candidate.DecidedAt = &at
	candidate.DecidedByUserID = &decidedBy
	candidate.DecisionReason = reason
	candidate.UpdatedAt = at
	if err := candidate.Validate(); err != nil {
		return err
	}
	*application = candidate
	return nil
}

func (application *Application) Withdraw(at time.Time) error {
	if application == nil {
		return invalidField("application", "is required")
	}
	if err := application.Validate(); err != nil {
		return err
	}
	if err := validateMutationTime(at, application.UpdatedAt); err != nil {
		return err
	}
	if application.Status != ApplicationStatusSubmitted {
		return invalidTransition("application", application.Status, ApplicationStatusWithdrawn)
	}

	candidate := *application
	candidate.Status = ApplicationStatusWithdrawn
	candidate.WithdrawnAt = &at
	candidate.UpdatedAt = at
	if err := candidate.Validate(); err != nil {
		return err
	}
	*application = candidate
	return nil
}
