package academy

import "time"

type DisciplinaryActionType string

const (
	DisciplinaryActionWarning          DisciplinaryActionType = "warning"
	DisciplinaryActionProbation        DisciplinaryActionType = "probation"
	DisciplinaryActionSuspension       DisciplinaryActionType = "suspension"
	DisciplinaryActionDisqualification DisciplinaryActionType = "disqualification"
)

func (value DisciplinaryActionType) String() string { return string(value) }

func (value DisciplinaryActionType) valid() bool {
	switch value {
	case DisciplinaryActionWarning, DisciplinaryActionProbation,
		DisciplinaryActionSuspension, DisciplinaryActionDisqualification:
		return true
	default:
		return false
	}
}

type DisciplinaryActionStatus string

const (
	DisciplinaryActionRecorded DisciplinaryActionStatus = "recorded"
	DisciplinaryActionActive   DisciplinaryActionStatus = "active"
	DisciplinaryActionResolved DisciplinaryActionStatus = "resolved"
)

func (value DisciplinaryActionStatus) String() string { return string(value) }

type DisciplinaryAction struct {
	ID               DisciplinaryActionID
	EnrollmentID     EnrollmentID
	CohortID         CohortID
	CourseID         CourseID
	UserID           UserID
	Type             DisciplinaryActionType
	Status           DisciplinaryActionStatus
	Reason           string
	IssuedByUserID   UserID
	IssuedAt         time.Time
	ResolvedByUserID *UserID
	ResolutionNote   string
	ResolvedAt       *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func NewDisciplinaryAction(
	id DisciplinaryActionID,
	enrollment Enrollment,
	actionType DisciplinaryActionType,
	reason string,
	actor UserID,
	at time.Time,
) (DisciplinaryAction, error) {
	if err := enrollment.Validate(); err != nil {
		return DisciplinaryAction{}, err
	}
	if enrollment.Status != EnrollmentStatusActive {
		return DisciplinaryAction{}, invalidTransition("disciplinary_action", enrollment.Status, actionType)
	}
	status := DisciplinaryActionActive
	if actionType == DisciplinaryActionWarning {
		status = DisciplinaryActionRecorded
	}
	action := DisciplinaryAction{
		ID: id, EnrollmentID: enrollment.ID, CohortID: enrollment.CohortID,
		CourseID: enrollment.CourseID, UserID: enrollment.UserID,
		Type: actionType, Status: status, Reason: reason,
		IssuedByUserID: actor, IssuedAt: at, CreatedAt: at, UpdatedAt: at,
	}
	if err := action.Validate(); err != nil {
		return DisciplinaryAction{}, err
	}
	return action, nil
}

func (action DisciplinaryAction) Validate() error {
	if err := validateDisciplinaryActionID(action.ID); err != nil {
		return err
	}
	if err := validateEnrollmentID(action.EnrollmentID); err != nil {
		return err
	}
	if err := validateCohortID(action.CohortID); err != nil {
		return err
	}
	if err := validateCourseID(action.CourseID); err != nil {
		return err
	}
	if err := validateUserID("user_id", action.UserID); err != nil {
		return err
	}
	if err := validateUserID("issued_by_user_id", action.IssuedByUserID); err != nil {
		return err
	}
	if !action.Type.valid() {
		return invalidField("action_type", "is unsupported")
	}
	if err := validateReason("reason", action.Reason); err != nil {
		return err
	}
	if action.CreatedAt.IsZero() || action.IssuedAt != action.CreatedAt || action.UpdatedAt.Before(action.CreatedAt) {
		return invalidField("disciplinary_timeline", "is inconsistent")
	}
	if action.Type == DisciplinaryActionWarning {
		if action.Status != DisciplinaryActionRecorded || action.ResolvedByUserID != nil ||
			action.ResolvedAt != nil || action.ResolutionNote != "" || action.UpdatedAt != action.CreatedAt {
			return invalidField("disciplinary_status", "conflicts with a recorded warning")
		}
		return nil
	}
	if action.Status == DisciplinaryActionActive {
		if action.ResolvedByUserID != nil || action.ResolvedAt != nil ||
			action.ResolutionNote != "" || action.UpdatedAt != action.CreatedAt {
			return invalidField("disciplinary_status", "conflicts with an active action")
		}
		return nil
	}
	if action.Status != DisciplinaryActionResolved || action.ResolvedByUserID == nil || action.ResolvedAt == nil {
		return invalidField("disciplinary_status", "is unsupported")
	}
	if err := validateUserID("resolved_by_user_id", *action.ResolvedByUserID); err != nil {
		return err
	}
	if err := validateReason("resolution_note", action.ResolutionNote); err != nil {
		return err
	}
	if *action.ResolvedAt != action.UpdatedAt || action.ResolvedAt.Before(action.CreatedAt) {
		return invalidField("resolved_at", "conflicts with the action timeline")
	}
	return nil
}

func (action *DisciplinaryAction) Resolve(actor UserID, note string, at time.Time) error {
	if action == nil {
		return invalidField("disciplinary_action", "is required")
	}
	if err := action.Validate(); err != nil {
		return err
	}
	if action.Status != DisciplinaryActionActive {
		return invalidTransition("disciplinary_action", action.Status, DisciplinaryActionResolved)
	}
	if err := validateUserID("resolved_by_user_id", actor); err != nil {
		return err
	}
	if err := validateReason("resolution_note", note); err != nil {
		return err
	}
	if err := validateMutationTime(at, action.UpdatedAt); err != nil {
		return err
	}
	candidate := *action
	candidate.Status = DisciplinaryActionResolved
	candidate.ResolvedByUserID = &actor
	candidate.ResolutionNote = note
	candidate.ResolvedAt = &at
	candidate.UpdatedAt = at
	if err := candidate.Validate(); err != nil {
		return err
	}
	*action = candidate
	return nil
}
