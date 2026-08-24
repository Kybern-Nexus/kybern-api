package academy

type CourseID string
type CohortID string
type CourseInstructorAssignmentID string
type CurriculumVersionID string
type CurriculumReviewID string
type CurriculumWeekID string
type CurriculumMaterialID string
type ClassSessionID string
type ClassSessionRescheduleID string
type SessionRecordingID string
type AttendanceRecordID string
type AssignmentID string
type AssignmentSubmissionID string
type AssignmentSubmissionRevisionID string
type AssignmentSubmissionFileID string
type AssignmentGradeID string
type BreakItLabID string
type LabSubmissionID string
type LabSubmissionRevisionID string
type LabSubmissionReviewID string
type LabWinnerID string
type ApplicationID string
type ApplicationProfileID string
type SeatReservationID string
type EnrollmentID string
type EnrollmentPaymentLockID string
type DisciplinaryActionID string
type CapstoneID string
type CapstoneRevisionID string
type CapstoneReviewID string
type GraduationID string
type AlumniProfileID string
type BillingEventID string
type UserID string

func validateCourseID(value CourseID) error {
	return validateUUID("course_id", string(value))
}

func validateCohortID(value CohortID) error {
	return validateUUID("cohort_id", string(value))
}

func validateCourseInstructorAssignmentID(value CourseInstructorAssignmentID) error {
	return validateUUID("course_instructor_assignment_id", string(value))
}

func validateCurriculumVersionID(value CurriculumVersionID) error {
	return validateUUID("curriculum_version_id", string(value))
}

func validateCurriculumReviewID(value CurriculumReviewID) error {
	return validateUUID("curriculum_review_id", string(value))
}

func validateCurriculumWeekID(value CurriculumWeekID) error {
	return validateUUID("curriculum_week_id", string(value))
}

func validateCurriculumMaterialID(value CurriculumMaterialID) error {
	return validateUUID("curriculum_material_id", string(value))
}

func validateClassSessionID(value ClassSessionID) error {
	return validateUUID("class_session_id", string(value))
}

func validateClassSessionRescheduleID(value ClassSessionRescheduleID) error {
	return validateUUID("class_session_reschedule_id", string(value))
}

func validateSessionRecordingID(value SessionRecordingID) error {
	return validateUUID("session_recording_id", string(value))
}

func validateAttendanceRecordID(value AttendanceRecordID) error {
	return validateUUID("attendance_record_id", string(value))
}

func validateAssignmentID(value AssignmentID) error {
	return validateUUID("assignment_id", string(value))
}

func validateAssignmentSubmissionID(value AssignmentSubmissionID) error {
	return validateUUID("assignment_submission_id", string(value))
}

func validateAssignmentSubmissionRevisionID(value AssignmentSubmissionRevisionID) error {
	return validateUUID("assignment_submission_revision_id", string(value))
}

func validateAssignmentSubmissionFileID(value AssignmentSubmissionFileID) error {
	return validateUUID("assignment_submission_file_id", string(value))
}

func validateAssignmentGradeID(value AssignmentGradeID) error {
	return validateUUID("assignment_grade_id", string(value))
}

func validateBreakItLabID(value BreakItLabID) error {
	return validateUUID("lab_id", string(value))
}

func validateLabSubmissionID(value LabSubmissionID) error {
	return validateUUID("lab_submission_id", string(value))
}

func validateLabSubmissionRevisionID(value LabSubmissionRevisionID) error {
	return validateUUID("lab_submission_revision_id", string(value))
}

func validateLabSubmissionReviewID(value LabSubmissionReviewID) error {
	return validateUUID("lab_submission_review_id", string(value))
}

func validateLabWinnerID(value LabWinnerID) error {
	return validateUUID("lab_winner_id", string(value))
}

func validateDiscussionThreadID(value DiscussionThreadID) error {
	return validateUUID("discussion_thread_id", string(value))
}

func validateDiscussionThreadRevisionID(value DiscussionThreadRevisionID) error {
	return validateUUID("discussion_thread_revision_id", string(value))
}

func validateDiscussionReplyID(value DiscussionReplyID) error {
	return validateUUID("discussion_reply_id", string(value))
}

func validateDiscussionReplyRevisionID(value DiscussionReplyRevisionID) error {
	return validateUUID("discussion_reply_revision_id", string(value))
}

func validateApplicationID(value ApplicationID) error {
	return validateUUID("application_id", string(value))
}

func validateApplicationProfileID(value ApplicationProfileID) error {
	return validateUUID("application_profile_id", string(value))
}

func validateSeatReservationID(value SeatReservationID) error {
	return validateUUID("seat_reservation_id", string(value))
}

func validateEnrollmentID(value EnrollmentID) error {
	return validateUUID("enrollment_id", string(value))
}

func validateEnrollmentPaymentLockID(value EnrollmentPaymentLockID) error {
	return validateUUID("enrollment_payment_lock_id", string(value))
}

func validateDisciplinaryActionID(value DisciplinaryActionID) error {
	return validateUUID("disciplinary_action_id", string(value))
}

func validateCapstoneID(value CapstoneID) error { return validateUUID("capstone_id", string(value)) }
func validateCapstoneRevisionID(value CapstoneRevisionID) error {
	return validateUUID("capstone_revision_id", string(value))
}
func validateCapstoneReviewID(value CapstoneReviewID) error {
	return validateUUID("capstone_review_id", string(value))
}
func validateGraduationID(value GraduationID) error {
	return validateUUID("graduation_id", string(value))
}
func validateAlumniProfileID(value AlumniProfileID) error {
	return validateUUID("alumni_profile_id", string(value))
}

func validateBillingEventID(value BillingEventID) error {
	return validateUUID("billing_event_id", string(value))
}

func validateUserID(field string, value UserID) error {
	return validateUUID(field, string(value))
}
