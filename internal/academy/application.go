package academy

import "time"

const (
	maxApplicationNameLength       = 120
	maxApplicationPhoneLength      = 32
	maxApplicationRoleLength       = 160
	maxApplicationGoalLength       = 2000
	maxApplicationExperienceLength = 64
)

type ApplicationStatus string

const (
	ApplicationStatusPaymentPending ApplicationStatus = "payment_pending"
	ApplicationStatusSeatConfirmed  ApplicationStatus = "seat_confirmed"
	ApplicationStatusExpired        ApplicationStatus = "expired"
	ApplicationStatusWithdrawn      ApplicationStatus = "withdrawn"
)

func (status ApplicationStatus) String() string { return string(status) }

func (status ApplicationStatus) valid() bool {
	switch status {
	case ApplicationStatusPaymentPending,
		ApplicationStatusSeatConfirmed,
		ApplicationStatusExpired,
		ApplicationStatusWithdrawn:
		return true
	default:
		return false
	}
}

// Application is the non-financial Academy record of a learner selecting a
// course. Billing remains the payment source of truth; Academy records only
// the resulting seat-confirmation state.
type Application struct {
	ID                 ApplicationID
	CohortID           CohortID
	CourseID           CourseID
	ApplicantUserID    UserID
	Status             ApplicationStatus
	SubmittedAt        time.Time
	PaymentConfirmedAt *time.Time
	ExpiredAt          *time.Time
	WithdrawnAt        *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// ApplicationProfile contains the application-form data. It is deliberately
// separate from Application so domain events can carry stable IDs and status
// without copying applicant PII or free-form prose into the outbox.
type ApplicationProfile struct {
	ID              ApplicationProfileID
	ApplicationID   ApplicationID
	FirstName       string
	LastName        string
	Phone           string
	CurrentRole     string
	LearningGoal    string
	ExperienceLevel string
	HasLaptop       bool
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type ApplicationProfileInput struct {
	FirstName       string
	LastName        string
	Phone           string
	CurrentRole     string
	LearningGoal    string
	ExperienceLevel string
	HasLaptop       bool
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
		ID: id, CohortID: cohort.ID, CourseID: course.ID,
		ApplicantUserID: applicantUserID,
		Status:          ApplicationStatusPaymentPending,
		SubmittedAt:     submittedAt, CreatedAt: submittedAt, UpdatedAt: submittedAt,
	}
	if err := application.Validate(); err != nil {
		return Application{}, err
	}
	return application, nil
}

func NewApplicationProfile(
	id ApplicationProfileID,
	application Application,
	input ApplicationProfileInput,
	createdAt time.Time,
) (ApplicationProfile, error) {
	if err := application.Validate(); err != nil {
		return ApplicationProfile{}, err
	}
	if createdAt.Before(application.CreatedAt) {
		return ApplicationProfile{}, invalidField("created_at", "must not precede the application")
	}
	profile := ApplicationProfile{
		ID: id, ApplicationID: application.ID,
		FirstName: input.FirstName, LastName: input.LastName, Phone: input.Phone,
		CurrentRole: input.CurrentRole, LearningGoal: input.LearningGoal,
		ExperienceLevel: input.ExperienceLevel, HasLaptop: input.HasLaptop,
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}
	if err := profile.Validate(); err != nil {
		return ApplicationProfile{}, err
	}
	return profile, nil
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
	if err := validateOptionalWithinTimeline("payment_confirmed_at", application.PaymentConfirmedAt, application.CreatedAt, application.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("expired_at", application.ExpiredAt, application.CreatedAt, application.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("withdrawn_at", application.WithdrawnAt, application.CreatedAt, application.UpdatedAt); err != nil {
		return err
	}
	switch application.Status {
	case ApplicationStatusPaymentPending:
		if application.PaymentConfirmedAt != nil || application.ExpiredAt != nil || application.WithdrawnAt != nil {
			return invalidField("application_status", "conflicts with lifecycle fields")
		}
	case ApplicationStatusSeatConfirmed:
		if application.PaymentConfirmedAt == nil || application.ExpiredAt != nil || application.WithdrawnAt != nil {
			return invalidField("application_status", "conflicts with confirmation fields")
		}
	case ApplicationStatusExpired:
		if application.PaymentConfirmedAt != nil || application.ExpiredAt == nil || application.WithdrawnAt != nil {
			return invalidField("application_status", "conflicts with expiration fields")
		}
	case ApplicationStatusWithdrawn:
		if application.PaymentConfirmedAt != nil || application.ExpiredAt != nil || application.WithdrawnAt == nil {
			return invalidField("application_status", "conflicts with withdrawal fields")
		}
	}
	return nil
}

func (profile ApplicationProfile) Validate() error {
	if err := validateApplicationProfileID(profile.ID); err != nil {
		return err
	}
	if err := validateApplicationID(profile.ApplicationID); err != nil {
		return err
	}
	for _, field := range []struct {
		name, value string
		max         int
	}{
		{"first_name", profile.FirstName, maxApplicationNameLength},
		{"last_name", profile.LastName, maxApplicationNameLength},
		{"phone", profile.Phone, maxApplicationPhoneLength},
		{"current_role", profile.CurrentRole, maxApplicationRoleLength},
		{"learning_goal", profile.LearningGoal, maxApplicationGoalLength},
		{"experience_level", profile.ExperienceLevel, maxApplicationExperienceLength},
	} {
		if err := validateText(field.name, field.value, true, field.max); err != nil {
			return err
		}
	}
	return validateTimeline(profile.CreatedAt, profile.UpdatedAt)
}

func (application *Application) ConfirmSeat(at time.Time) error {
	return application.transition(ApplicationStatusSeatConfirmed, at)
}

func (application *Application) Expire(at time.Time) error {
	return application.transition(ApplicationStatusExpired, at)
}

func (application *Application) Renew(at time.Time) error {
	return application.transition(ApplicationStatusPaymentPending, at)
}

func (application *Application) Withdraw(at time.Time) error {
	return application.transition(ApplicationStatusWithdrawn, at)
}

func (application *Application) transition(next ApplicationStatus, at time.Time) error {
	if application == nil {
		return invalidField("application", "is required")
	}
	if err := application.Validate(); err != nil {
		return err
	}
	if err := validateMutationTime(at, application.UpdatedAt); err != nil {
		return err
	}
	allowed := (application.Status == ApplicationStatusPaymentPending &&
		(next == ApplicationStatusSeatConfirmed || next == ApplicationStatusExpired || next == ApplicationStatusWithdrawn)) ||
		(application.Status == ApplicationStatusExpired && next == ApplicationStatusPaymentPending)
	if !allowed {
		return invalidTransition("application", application.Status, next)
	}
	candidate := *application
	candidate.Status = next
	candidate.PaymentConfirmedAt = nil
	candidate.ExpiredAt = nil
	candidate.WithdrawnAt = nil
	switch next {
	case ApplicationStatusSeatConfirmed:
		candidate.PaymentConfirmedAt = &at
	case ApplicationStatusExpired:
		candidate.ExpiredAt = &at
	case ApplicationStatusWithdrawn:
		candidate.WithdrawnAt = &at
	}
	candidate.UpdatedAt = at
	if err := candidate.Validate(); err != nil {
		return err
	}
	*application = candidate
	return nil
}
