package academy

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const PermissionDisciplineManage = "academy.discipline.manage"

var (
	ErrDisciplinaryActionNotFound = errors.New("academy disciplinary action not found")
	ErrDisciplineForbidden        = errors.New("academy disciplinary operation is forbidden")
	ErrDisciplineConflict         = errors.New("academy disciplinary operation conflicts with current state")
	ErrDisciplineUnavailable      = errors.New("academy disciplinary workflows are unavailable")
	ErrConcurrentDisciplineUpdate = errors.New("academy disciplinary action changed concurrently")
)

type DisciplineStore interface {
	FindEnrollment(context.Context, EnrollmentID) (Enrollment, error)
	FindDisciplinaryAction(context.Context, DisciplinaryActionID) (DisciplinaryAction, error)
	ListDisciplinaryActions(context.Context, EnrollmentID, int) ([]DisciplinaryAction, error)
	CreateDisciplinaryAction(context.Context, DisciplinaryAction, *Enrollment, time.Time) (DisciplinaryAction, error)
	ResolveDisciplinaryAction(context.Context, DisciplinaryAction, *Enrollment, time.Time, time.Time) (DisciplinaryAction, error)
}

type DisciplineService struct {
	store      DisciplineStore
	authorizer AdministrationAuthorizer
	ids        AcademyIDGenerator
	clock      AdministrationClock
}

type IssueDisciplinaryActionInput struct {
	ActorID      UserID
	EnrollmentID EnrollmentID
	Type         DisciplinaryActionType
	Reason       string
}

type ResolveDisciplinaryActionInput struct {
	ActorID           UserID
	EnrollmentID      EnrollmentID
	ActionID          DisciplinaryActionID
	ExpectedUpdatedAt time.Time
	ResolutionNote    string
}

func NewDisciplineService(store DisciplineStore, authorizer AdministrationAuthorizer, ids AcademyIDGenerator, clock AdministrationClock) (*DisciplineService, error) {
	if store == nil || authorizer == nil || ids == nil || clock == nil {
		return nil, ErrDisciplineUnavailable
	}
	return &DisciplineService{store: store, authorizer: authorizer, ids: ids, clock: clock}, nil
}

func (service *DisciplineService) Issue(ctx context.Context, input IssueDisciplinaryActionInput) (DisciplinaryAction, error) {
	if err := service.available(); err != nil {
		return DisciplinaryAction{}, err
	}
	if err := service.requireManager(ctx, input.ActorID); err != nil {
		return DisciplinaryAction{}, err
	}
	if err := validateEnrollmentID(input.EnrollmentID); err != nil {
		return DisciplinaryAction{}, err
	}
	enrollment, err := service.store.FindEnrollment(ctx, input.EnrollmentID)
	if err != nil {
		return DisciplinaryAction{}, service.failure("find enrollment", err)
	}
	id, err := service.ids.NewID()
	if err != nil || !isCanonicalUUID(id) {
		return DisciplinaryAction{}, fmt.Errorf("%w: generate disciplinary action id", ErrDisciplineUnavailable)
	}
	at := service.clock.Now().UTC()
	if !at.After(enrollment.UpdatedAt) {
		at = enrollment.UpdatedAt.Add(time.Microsecond)
	}
	action, err := NewDisciplinaryAction(DisciplinaryActionID(id), enrollment, input.Type, input.Reason, input.ActorID, at)
	if err != nil {
		return DisciplinaryAction{}, err
	}
	expectedEnrollmentUpdatedAt := enrollment.UpdatedAt
	var changed *Enrollment
	switch action.Type {
	case DisciplinaryActionSuspension:
		if err := enrollment.Suspend(action.Reason, at); err != nil {
			return DisciplinaryAction{}, err
		}
		changed = &enrollment
	case DisciplinaryActionDisqualification:
		if err := enrollment.Disqualify(action.Reason, at); err != nil {
			return DisciplinaryAction{}, err
		}
		changed = &enrollment
	}
	stored, err := service.store.CreateDisciplinaryAction(ctx, action, changed, expectedEnrollmentUpdatedAt)
	if err != nil {
		return DisciplinaryAction{}, service.failure("issue disciplinary action", err)
	}
	return stored, nil
}

func (service *DisciplineService) Resolve(ctx context.Context, input ResolveDisciplinaryActionInput) (DisciplinaryAction, error) {
	if err := service.available(); err != nil {
		return DisciplinaryAction{}, err
	}
	if err := service.requireManager(ctx, input.ActorID); err != nil {
		return DisciplinaryAction{}, err
	}
	if err := validateEnrollmentID(input.EnrollmentID); err != nil {
		return DisciplinaryAction{}, err
	}
	if err := validateDisciplinaryActionID(input.ActionID); err != nil {
		return DisciplinaryAction{}, err
	}
	action, err := service.store.FindDisciplinaryAction(ctx, input.ActionID)
	if err != nil {
		return DisciplinaryAction{}, service.failure("find disciplinary action", err)
	}
	if action.EnrollmentID != input.EnrollmentID {
		return DisciplinaryAction{}, ErrDisciplinaryActionNotFound
	}
	if input.ExpectedUpdatedAt.IsZero() || !input.ExpectedUpdatedAt.Equal(action.UpdatedAt) {
		return DisciplinaryAction{}, ErrConcurrentDisciplineUpdate
	}
	enrollment, err := service.store.FindEnrollment(ctx, input.EnrollmentID)
	if err != nil {
		return DisciplinaryAction{}, service.failure("find enrollment", err)
	}
	at := service.clock.Now().UTC()
	if !at.After(action.UpdatedAt) {
		at = action.UpdatedAt.Add(time.Microsecond)
	}
	if !at.After(enrollment.UpdatedAt) {
		at = enrollment.UpdatedAt.Add(time.Microsecond)
	}
	expectedActionUpdatedAt := action.UpdatedAt
	expectedEnrollmentUpdatedAt := enrollment.UpdatedAt
	if err := action.Resolve(input.ActorID, input.ResolutionNote, at); err != nil {
		return DisciplinaryAction{}, err
	}
	var changed *Enrollment
	switch action.Type {
	case DisciplinaryActionSuspension:
		if enrollment.Status != EnrollmentStatusSuspended {
			return DisciplinaryAction{}, ErrDisciplineConflict
		}
		if err := enrollment.Reactivate(at); err != nil {
			return DisciplinaryAction{}, err
		}
		changed = &enrollment
	case DisciplinaryActionDisqualification:
		if enrollment.Status != EnrollmentStatusDisqualified {
			return DisciplinaryAction{}, ErrDisciplineConflict
		}
		if err := enrollment.Reinstate(at); err != nil {
			return DisciplinaryAction{}, err
		}
		changed = &enrollment
	}
	stored, err := service.store.ResolveDisciplinaryAction(ctx, action, changed, expectedActionUpdatedAt, expectedEnrollmentUpdatedAt)
	if err != nil {
		return DisciplinaryAction{}, service.failure("resolve disciplinary action", err)
	}
	return stored, nil
}

func (service *DisciplineService) List(ctx context.Context, actor UserID, enrollmentID EnrollmentID, limit int) ([]DisciplinaryAction, error) {
	if err := service.available(); err != nil {
		return nil, err
	}
	if err := validateUserID("actor_id", actor); err != nil {
		return nil, err
	}
	if err := validateEnrollmentID(enrollmentID); err != nil {
		return nil, err
	}
	if limit < 1 || limit > 200 {
		return nil, invalidField("limit", "must be between 1 and 200")
	}
	enrollment, err := service.store.FindEnrollment(ctx, enrollmentID)
	if err != nil {
		return nil, service.failure("find enrollment", err)
	}
	if actor != enrollment.UserID {
		if err := service.requireManager(ctx, actor); err != nil {
			return nil, err
		}
	}
	items, err := service.store.ListDisciplinaryActions(ctx, enrollmentID, limit)
	if err != nil {
		return nil, service.failure("list disciplinary actions", err)
	}
	return items, nil
}

func (service *DisciplineService) requireManager(ctx context.Context, actor UserID) error {
	if err := validateUserID("actor_id", actor); err != nil {
		return err
	}
	allowed, err := service.authorizer.HasPermission(ctx, actor, PermissionDisciplineManage)
	if err != nil {
		return fmt.Errorf("%w: authorize discipline manager: %v", ErrDisciplineUnavailable, err)
	}
	if !allowed {
		return ErrDisciplineForbidden
	}
	return nil
}

func (service *DisciplineService) available() error {
	if service == nil || service.store == nil || service.authorizer == nil || service.ids == nil || service.clock == nil {
		return ErrDisciplineUnavailable
	}
	return nil
}

func (service *DisciplineService) failure(operation string, err error) error {
	if errors.Is(err, ErrDisciplinaryActionNotFound) || errors.Is(err, ErrEnrollmentNotFound) ||
		errors.Is(err, ErrDisciplineConflict) || errors.Is(err, ErrConcurrentDisciplineUpdate) ||
		errors.Is(err, ErrInvalidModel) || errors.Is(err, ErrInvalidTransition) {
		return err
	}
	return fmt.Errorf("%w: %s: %v", ErrDisciplineUnavailable, operation, err)
}
