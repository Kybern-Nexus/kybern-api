package academy

import "time"

type CourseInstructorRole string

const (
	CourseInstructorRoleLead      CourseInstructorRole = "lead"
	CourseInstructorRoleAssistant CourseInstructorRole = "assistant"
)

func (role CourseInstructorRole) valid() bool {
	return role == CourseInstructorRoleLead || role == CourseInstructorRoleAssistant
}

type CourseInstructorAssignment struct {
	ID               CourseInstructorAssignmentID
	CourseID         CourseID
	InstructorUserID UserID
	Role             CourseInstructorRole
	AssignedByUserID UserID
	AssignedAt       time.Time
	RevokedByUserID  *UserID
	RevocationReason string
	RevokedAt        *time.Time
}

func NewCourseInstructorAssignment(
	id CourseInstructorAssignmentID,
	courseID CourseID,
	instructorUserID UserID,
	role CourseInstructorRole,
	assignedByUserID UserID,
	assignedAt time.Time,
) (CourseInstructorAssignment, error) {
	assignment := CourseInstructorAssignment{
		ID:               id,
		CourseID:         courseID,
		InstructorUserID: instructorUserID,
		Role:             role,
		AssignedByUserID: assignedByUserID,
		AssignedAt:       assignedAt,
	}
	if err := assignment.Validate(); err != nil {
		return CourseInstructorAssignment{}, err
	}
	return assignment, nil
}

func (assignment CourseInstructorAssignment) Validate() error {
	if err := validateCourseInstructorAssignmentID(assignment.ID); err != nil {
		return err
	}
	if err := validateCourseID(assignment.CourseID); err != nil {
		return err
	}
	if err := validateUserID("instructor_user_id", assignment.InstructorUserID); err != nil {
		return err
	}
	if !assignment.Role.valid() {
		return invalidField("instructor_role", "is unsupported")
	}
	if err := validateUserID("assigned_by_user_id", assignment.AssignedByUserID); err != nil {
		return err
	}
	if assignment.AssignedAt.IsZero() {
		return invalidField("assigned_at", "is required")
	}
	if assignment.RevokedAt == nil {
		if assignment.RevokedByUserID != nil || assignment.RevocationReason != "" {
			return invalidField("revoked_at", "is required with revocation details")
		}
		return nil
	}
	if assignment.RevokedAt.Before(assignment.AssignedAt) {
		return invalidField("revoked_at", "must not precede assigned_at")
	}
	if assignment.RevokedByUserID == nil {
		return invalidField("revoked_by_user_id", "is required for a revoked assignment")
	}
	if err := validateUserID("revoked_by_user_id", *assignment.RevokedByUserID); err != nil {
		return err
	}
	return validateReason("revocation_reason", assignment.RevocationReason)
}

func (assignment CourseInstructorAssignment) ActiveAt(at time.Time) bool {
	if at.IsZero() || at.Before(assignment.AssignedAt) {
		return false
	}
	return assignment.RevokedAt == nil || at.Before(*assignment.RevokedAt)
}

func (assignment CourseInstructorAssignment) CanManage(courseID CourseID, userID UserID, at time.Time) bool {
	return assignment.CourseID == courseID &&
		assignment.InstructorUserID == userID &&
		assignment.ActiveAt(at)
}

func (assignment *CourseInstructorAssignment) Revoke(revokedBy UserID, reason string, at time.Time) error {
	if assignment == nil {
		return invalidField("course_instructor_assignment", "is required")
	}
	if err := assignment.Validate(); err != nil {
		return err
	}
	if assignment.RevokedAt != nil {
		return invalidField("revoked_at", "assignment is already revoked")
	}
	if at.IsZero() || at.Before(assignment.AssignedAt) {
		return invalidField("revoked_at", "must not precede assigned_at")
	}
	if err := validateUserID("revoked_by_user_id", revokedBy); err != nil {
		return err
	}
	if err := validateReason("revocation_reason", reason); err != nil {
		return err
	}

	candidate := *assignment
	candidate.RevokedByUserID = &revokedBy
	candidate.RevocationReason = reason
	candidate.RevokedAt = &at
	if err := candidate.Validate(); err != nil {
		return err
	}
	*assignment = candidate
	return nil
}
