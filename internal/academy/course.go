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
	ID              CourseID
	Code            string
	Name            string
	Description     string
	Status          CourseStatus
	StatusChangedAt time.Time
	PublishedAt     *time.Time
	ArchivedAt      *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type NewCourseParams struct {
	ID          CourseID
	Code        string
	Name        string
	Description string
	CreatedAt   time.Time
}

func NewCourse(params NewCourseParams) (Course, error) {
	course := Course{
		ID:              params.ID,
		Code:            params.Code,
		Name:            params.Name,
		Description:     params.Description,
		Status:          CourseStatusDraft,
		StatusChangedAt: params.CreatedAt,
		CreatedAt:       params.CreatedAt,
		UpdatedAt:       params.CreatedAt,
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
	if err := validateCode("course_code", course.Code); err != nil {
		return err
	}
	if err := validateText("course_name", course.Name, true, maxNameLength); err != nil {
		return err
	}
	if err := validateText("course_description", course.Description, false, maxDescriptionLength); err != nil {
		return err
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

	switch course.Status {
	case CourseStatusDraft:
		if course.PublishedAt != nil || course.ArchivedAt != nil {
			return invalidField("course_status", "conflicts with lifecycle timestamps")
		}
	case CourseStatusPublished:
		if course.PublishedAt == nil || course.ArchivedAt != nil {
			return invalidField("course_status", "conflicts with lifecycle timestamps")
		}
	case CourseStatusArchived:
		if course.PublishedAt == nil || course.ArchivedAt == nil {
			return invalidField("course_status", "requires publication and archive timestamps")
		}
		if course.ArchivedAt.Before(*course.PublishedAt) {
			return invalidField("archived_at", "must not precede published_at")
		}
	}
	return nil
}

func (course *Course) Publish(at time.Time) error {
	return course.transition(CourseStatusPublished, at)
}

func (course *Course) Archive(at time.Time) error {
	return course.transition(CourseStatusArchived, at)
}

func (course *Course) transition(next CourseStatus, at time.Time) error {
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

func (course Course) CanHostCohorts() bool {
	return course.Status == CourseStatusPublished
}
