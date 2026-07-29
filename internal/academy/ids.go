package academy

type CourseID string
type CohortID string
type ApplicationID string
type EnrollmentID string
type UserID string

func validateCourseID(value CourseID) error {
	return validateUUID("course_id", string(value))
}

func validateCohortID(value CohortID) error {
	return validateUUID("cohort_id", string(value))
}

func validateApplicationID(value ApplicationID) error {
	return validateUUID("application_id", string(value))
}

func validateEnrollmentID(value EnrollmentID) error {
	return validateUUID("enrollment_id", string(value))
}

func validateUserID(field string, value UserID) error {
	return validateUUID(field, string(value))
}
