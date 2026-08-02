package academy

import "time"

type CourseStatus string

const (
	CourseStatusDraft     CourseStatus = "draft"
	CourseStatusPublished CourseStatus = "published"
	CourseStatusArchived  CourseStatus = "archived"
)

func (status CourseStatus) String() string {
	return string(status)
}

func (status CourseStatus) valid() bool {
	return status == CourseStatusDraft ||
		status == CourseStatusPublished ||
		status == CourseStatusArchived
}

type Course struct {
	ID                           CourseID
	CohortID                     CohortID
	LeadInstructorAssignmentID   CourseInstructorAssignmentID
	Code                         string
	Name                         string
	Description                  string
	TuitionAmountMinor           int64
	Status                       CourseStatus
	StatusChangedAt              time.Time
	PublishedCurriculumVersionID *CurriculumVersionID
	PublishedAt                  *time.Time
	ArchivedAt                   *time.Time
	CreatedAt                    time.Time
	UpdatedAt                    time.Time
}

type NewCourseParams struct {
	ID                 CourseID
	CohortID           CohortID
	LeadInstructor     CourseInstructorAssignment
	Code               string
	Name               string
	Description        string
	TuitionAmountMinor int64
	CreatedAt          time.Time
}

func NewCourse(params NewCourseParams) (Course, error) {
	if err := params.LeadInstructor.Validate(); err != nil {
		return Course{}, err
	}
	if params.LeadInstructor.CourseID != params.ID {
		return Course{}, invalidField("lead_instructor_assignment", "must belong to the course")
	}
	if params.LeadInstructor.Role != CourseInstructorRoleLead {
		return Course{}, invalidField("lead_instructor_assignment", "must have the lead role")
	}
	if !params.LeadInstructor.ActiveAt(params.CreatedAt) {
		return Course{}, invalidField("lead_instructor_assignment", "must be active when the course is created")
	}

	course := Course{
		ID:                         params.ID,
		CohortID:                   params.CohortID,
		LeadInstructorAssignmentID: params.LeadInstructor.ID,
		Code:                       params.Code,
		Name:                       params.Name,
		Description:                params.Description,
		TuitionAmountMinor:         params.TuitionAmountMinor,
		Status:                     CourseStatusDraft,
		StatusChangedAt:            params.CreatedAt,
		CreatedAt:                  params.CreatedAt,
		UpdatedAt:                  params.CreatedAt,
	}
	if err := course.Validate(); err != nil {
		return Course{}, err
	}
	return course, nil
}

func (course Course) Validate() error {
	if err := validateCourseID(course.ID); err != nil {
		return err
	}
	if err := validateCohortID(course.CohortID); err != nil {
		return err
	}
	if err := validateCourseInstructorAssignmentID(course.LeadInstructorAssignmentID); err != nil {
		return err
	}
	if err := validateCode("course_code", course.Code); err != nil {
		return err
	}
	if err := validateText("course_name", course.Name, true, maxNameLength); err != nil {
		return err
	}
	if err := validateText("course_description", course.Description, false, maxDescriptionLength); err != nil {
		return err
	}
	if course.TuitionAmountMinor < 0 {
		return invalidField("tuition_amount_minor", "must not be negative")
	}
	if !course.Status.valid() {
		return invalidField("course_status", "is unsupported")
	}
	if err := validateTimeline(course.CreatedAt, course.UpdatedAt); err != nil {
		return err
	}
	if err := validateWithinTimeline("status_changed_at", course.StatusChangedAt, course.CreatedAt, course.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("published_at", course.PublishedAt, course.CreatedAt, course.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("archived_at", course.ArchivedAt, course.CreatedAt, course.UpdatedAt); err != nil {
		return err
	}
	if course.PublishedCurriculumVersionID != nil {
		if err := validateCurriculumVersionID(*course.PublishedCurriculumVersionID); err != nil {
			return err
		}
	}

	switch course.Status {
	case CourseStatusDraft:
		if course.PublishedCurriculumVersionID != nil || course.PublishedAt != nil || course.ArchivedAt != nil {
			return invalidField("course_status", "conflicts with lifecycle timestamps")
		}
	case CourseStatusPublished:
		if course.PublishedCurriculumVersionID == nil || course.PublishedAt == nil || course.ArchivedAt != nil {
			return invalidField("course_status", "conflicts with lifecycle timestamps")
		}
	case CourseStatusArchived:
		if course.PublishedCurriculumVersionID == nil || course.PublishedAt == nil || course.ArchivedAt == nil {
			return invalidField("course_status", "requires publication and archive timestamps")
		}
		if course.ArchivedAt.Before(*course.PublishedAt) {
			return invalidField("archived_at", "must not precede published_at")
		}
	}
	return nil
}

func (course *Course) Publish(curriculum CurriculumVersion, at time.Time) error {
	if course == nil {
		return invalidField("course", "is required")
	}
	if err := curriculum.Validate(); err != nil {
		return err
	}
	if curriculum.CourseID != course.ID {
		return invalidField("curriculum_version", "must belong to the course")
	}
	if curriculum.Status != CurriculumVersionStatusApproved {
		return invalidField("curriculum_version_status", "must be approved before course publication")
	}
	if at.Before(curriculum.UpdatedAt) {
		return invalidField("published_at", "must not precede curriculum approval")
	}
	curriculumID := curriculum.ID
	return course.transition(CourseStatusPublished, &curriculumID, at)
}

func (course *Course) Archive(at time.Time) error {
	return course.transition(CourseStatusArchived, nil, at)
}

func (course *Course) transition(
	next CourseStatus,
	publishedCurriculumVersionID *CurriculumVersionID,
	at time.Time,
) error {
	if course == nil {
		return invalidField("course", "is required")
	}
	if err := course.Validate(); err != nil {
		return err
	}
	if err := validateMutationTime(at, course.UpdatedAt); err != nil {
		return err
	}
	allowed := course.Status == CourseStatusDraft && next == CourseStatusPublished ||
		course.Status == CourseStatusPublished && next == CourseStatusArchived
	if !allowed {
		return invalidTransition("course", course.Status, next)
	}

	candidate := *course
	candidate.Status = next
	candidate.StatusChangedAt = at
	candidate.UpdatedAt = at
	if next == CourseStatusPublished {
		candidate.PublishedAt = &at
		candidate.PublishedCurriculumVersionID = publishedCurriculumVersionID
	}
	if next == CourseStatusArchived {
		candidate.ArchivedAt = &at
	}
	if err := candidate.Validate(); err != nil {
		return err
	}
	*course = candidate
	return nil
}

func (course Course) AcceptsApplications() bool {
	return course.Status == CourseStatusPublished
}
