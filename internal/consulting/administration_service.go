package consulting

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type Authorizer interface {
	HasPermission(context.Context, UserID, string) (bool, error)
}

type AdministrationService struct {
	store      AdministrationStore
	authorizer Authorizer
	ids        IDGenerator
	clock      Clock
}

func NewAdministrationService(store AdministrationStore, authorizer Authorizer, ids IDGenerator, clock Clock) (*AdministrationService, error) {
	if store == nil || authorizer == nil || ids == nil || clock == nil {
		return nil, ErrUnavailable
	}
	return &AdministrationService{store: store, authorizer: authorizer, ids: ids, clock: clock}, nil
}

func NewPostgreSQLAdministrationService(db Database, authorizer Authorizer) (*AdministrationService, error) {
	if db == nil {
		return nil, ErrUnavailable
	}
	return NewAdministrationService(NewPostgreSQLAdministrationStore(db), authorizer, randomIDGenerator{}, utcClock{})
}

func (service *AdministrationService) List(ctx context.Context, actor UserID, filters LeadFilters) (LeadPage, error) {
	if err := service.requireManage(ctx, actor); err != nil {
		return LeadPage{}, err
	}
	if filters.Status != nil && !filters.Status.Valid() {
		return LeadPage{}, invalidField("status", "is unsupported")
	}
	if filters.AssignedTo != nil {
		if err := validateUserID("assigned_to_user_id", *filters.AssignedTo); err != nil {
			return LeadPage{}, err
		}
	}
	if filters.Limit < 1 || filters.Limit > 100 || filters.Offset < 0 {
		return LeadPage{}, invalidField("pagination", "is outside the supported range")
	}
	page, err := service.store.ListLeads(ctx, filters)
	if err != nil {
		return LeadPage{}, service.failure("list leads", err)
	}
	return page, nil
}

func (service *AdministrationService) Detail(ctx context.Context, actor UserID, leadID LeadID) (LeadDetail, error) {
	if err := service.requireManage(ctx, actor); err != nil {
		return LeadDetail{}, err
	}
	if err := validateLeadID(leadID); err != nil {
		return LeadDetail{}, err
	}
	detail, err := service.store.LeadDetail(ctx, leadID)
	if err != nil {
		return LeadDetail{}, service.failure("read lead detail", err)
	}
	return detail, nil
}

func (service *AdministrationService) Assign(ctx context.Context, input AssignLeadInput) (Lead, error) {
	if err := service.requireManage(ctx, input.ActorID); err != nil {
		return Lead{}, err
	}
	if err := validateLeadID(input.LeadID); err != nil {
		return Lead{}, err
	}
	if input.ExpectedVersion < 1 {
		return Lead{}, invalidField("expected_version", "must be positive")
	}
	if input.AssignedTo != nil {
		if err := validateUserID("assigned_to_user_id", *input.AssignedTo); err != nil {
			return Lead{}, err
		}
		allowed, err := service.authorizer.HasPermission(ctx, *input.AssignedTo, PermissionLeadManage)
		if err != nil {
			return Lead{}, fmt.Errorf("%w: authorize Consulting assignee: %v", ErrUnavailable, err)
		}
		if !allowed {
			return Lead{}, ErrForbidden
		}
	}
	reason, err := normalizeReason(input.Reason)
	if err != nil {
		return Lead{}, err
	}
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return Lead{}, ErrUnavailable
	}
	value, err := service.store.AssignLead(ctx, LeadAssignmentHistory{
		ID: LeadAssignmentHistoryID(service.ids.NewID()), LeadID: input.LeadID,
		To: input.AssignedTo, ActorID: input.ActorID, Reason: reason, CreatedAt: now,
	}, input.ExpectedVersion)
	if err != nil {
		return Lead{}, service.failure("assign lead", err)
	}
	return value, nil
}

func (service *AdministrationService) ChangeStatus(ctx context.Context, input ChangeLeadStatusInput) (Lead, error) {
	if err := service.requireManage(ctx, input.ActorID); err != nil {
		return Lead{}, err
	}
	if err := validateLeadID(input.LeadID); err != nil {
		return Lead{}, err
	}
	if !input.Status.Valid() {
		return Lead{}, invalidField("status", "is unsupported")
	}
	if input.ExpectedVersion < 1 {
		return Lead{}, invalidField("expected_version", "must be positive")
	}
	reason, err := normalizeReason(input.Reason)
	if err != nil {
		return Lead{}, err
	}
	current, err := service.store.Lead(ctx, input.LeadID)
	if err != nil {
		return Lead{}, service.failure("read lead before lifecycle change", err)
	}
	if current.Version != input.ExpectedVersion {
		return Lead{}, ErrConcurrentUpdate
	}
	if !leadTransitionAllowed(current.Status, input.Status) {
		return Lead{}, fmt.Errorf("%w: %s cannot move from %q to %q", ErrInvalidTransition, input.LeadID, current.Status, input.Status)
	}
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return Lead{}, ErrUnavailable
	}
	value, err := service.store.ChangeLeadStatus(ctx, LeadStatusHistory{
		ID: LeadStatusHistoryID(service.ids.NewID()), LeadID: input.LeadID,
		From: current.Status, To: input.Status, ActorID: input.ActorID, Reason: reason, CreatedAt: now,
	}, input.ExpectedVersion)
	if err != nil {
		return Lead{}, service.failure("change lead lifecycle", err)
	}
	return value, nil
}

func (service *AdministrationService) AddNote(ctx context.Context, input AddLeadNoteInput) (LeadNote, error) {
	if err := service.requireManage(ctx, input.ActorID); err != nil {
		return LeadNote{}, err
	}
	if err := validateLeadID(input.LeadID); err != nil {
		return LeadNote{}, err
	}
	body, err := normalizeNote(input.Body)
	if err != nil {
		return LeadNote{}, err
	}
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return LeadNote{}, ErrUnavailable
	}
	value, err := service.store.AddLeadNote(ctx, LeadNote{
		ID: LeadNoteID(service.ids.NewID()), LeadID: input.LeadID,
		AuthorID: input.ActorID, Body: body, CreatedAt: now,
	})
	if err != nil {
		return LeadNote{}, service.failure("append lead note", err)
	}
	return value, nil
}

func (service *AdministrationService) requireManage(ctx context.Context, actor UserID) error {
	if service == nil {
		return ErrUnavailable
	}
	if err := validateUserID("actor_user_id", actor); err != nil {
		return err
	}
	allowed, err := service.authorizer.HasPermission(ctx, actor, PermissionLeadManage)
	if err != nil {
		return fmt.Errorf("%w: authorize Consulting management: %v", ErrUnavailable, err)
	}
	if !allowed {
		return ErrForbidden
	}
	return nil
}

func (service *AdministrationService) failure(operation string, err error) error {
	for _, known := range []error{ErrLeadNotFound, ErrForbidden, ErrConflict, ErrConcurrentUpdate, ErrInvalidTransition, ErrInvalidLead} {
		if errors.Is(err, known) {
			return err
		}
	}
	return fmt.Errorf("%w: %s", ErrUnavailable, strings.TrimSpace(operation))
}
