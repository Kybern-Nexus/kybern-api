package consulting

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

type LeadStore interface {
	CaptureLead(context.Context, Lead) (SubmitLeadResult, error)
}

type IDGenerator interface{ NewID() string }
type Clock interface{ Now() time.Time }

type LeadService struct {
	store LeadStore
	ids   IDGenerator
	clock Clock
}

func NewLeadService(store LeadStore, ids IDGenerator, clock Clock) (*LeadService, error) {
	if store == nil || ids == nil || clock == nil {
		return nil, ErrUnavailable
	}
	return &LeadService{store: store, ids: ids, clock: clock}, nil
}

func NewPostgreSQLLeadService(db Database) (*LeadService, error) {
	if db == nil {
		return nil, ErrUnavailable
	}
	return NewLeadService(NewPostgreSQLLeadStore(db), randomIDGenerator{}, utcClock{})
}

func (service *LeadService) Submit(ctx context.Context, input SubmitLeadInput) (SubmitLeadResult, error) {
	if service == nil {
		return SubmitLeadResult{}, ErrUnavailable
	}
	normalized, err := normalizeLeadInput(input)
	if err != nil {
		return SubmitLeadResult{}, err
	}
	normalizedEmail, err := normalizeEmail(normalized.Email)
	if err != nil {
		return SubmitLeadResult{}, err
	}
	payloadDigest, err := leadPayloadDigest(normalized, normalizedEmail)
	if err != nil {
		return SubmitLeadResult{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return SubmitLeadResult{}, ErrUnavailable
	}
	lead := Lead{
		ID: LeadID(service.ids.NewID()), FirstName: normalized.FirstName, LastName: normalized.LastName,
		Email: normalized.Email, NormalizedEmail: normalizedEmail, Company: normalized.Company, Role: normalized.Role,
		Message: normalized.Message, Status: LeadStatusNew, Submission: normalized.Submission, Payload: payloadDigest,
		Version: 1, SubmittedAt: now, UpdatedAt: now,
	}
	if err := validateLeadID(lead.ID); err != nil {
		return SubmitLeadResult{}, fmt.Errorf("%w: generated identifier is invalid", ErrUnavailable)
	}
	result, err := service.store.CaptureLead(ctx, lead)
	if err != nil {
		if errors.Is(err, ErrIdempotencyConflict) {
			return SubmitLeadResult{}, err
		}
		return SubmitLeadResult{}, fmt.Errorf("%w: capture lead: %v", ErrUnavailable, err)
	}
	return result, nil
}

type randomIDGenerator struct{}

func (randomIDGenerator) NewID() string { return uuid.NewString() }

type utcClock struct{}

func (utcClock) Now() time.Time { return time.Now().UTC() }
