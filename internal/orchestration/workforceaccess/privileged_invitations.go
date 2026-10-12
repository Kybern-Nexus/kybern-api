package workforceaccess

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
)

type invitationRelationshipKey struct{}

// PrivilegedInvitations composes Identity invitations with Workforce records.
// Each create/accept operation commits both modules and their events atomically.
type PrivilegedInvitations struct {
	*identity.InvitationService
	db identity.SessionDatabase
}

func NewPostgreSQLPrivilegedInvitations(db identity.SessionDatabase, config identity.InvitationConfig) (*PrivilegedInvitations, error) {
	if db == nil {
		return nil, identity.ErrInvitationUnavailable
	}
	store := &privilegedInvitationStore{PostgreSQLInvitationStore: identity.NewPostgreSQLInvitationStore(db), db: db}
	service, err := identity.NewPostgreSQLInvitationService(db, config, store)
	if err != nil {
		return nil, err
	}
	return &PrivilegedInvitations{InvitationService: service, db: db}, nil
}

func (s *PrivilegedInvitations) IssueWithRelationship(ctx context.Context, input identity.IssueInvitationInput, relationship workforce.RelationshipKind) (identity.CreatedInvitation, error) {
	actor, actorErr := workforce.NewPostgreSQLStore(s.db).CurrentMemberByUser(ctx, workforce.UserID(input.InvitedBy))
	if actorErr != nil || !actor.EligibleForStaffAccess() {
		return identity.CreatedInvitation{}, identity.ErrInvitationForbidden
	}
	if !relationship.Valid() {
		return identity.CreatedInvitation{}, identity.ErrInvalidInvitation
	}
	return s.Issue(context.WithValue(ctx, invitationRelationshipKey{}, relationship), input)
}

type privilegedInvitationStore struct {
	*identity.PostgreSQLInvitationStore
	db identity.SessionDatabase
}

type invitationTransaction struct{ database.Transaction }

func (t invitationTransaction) WithinTransaction(ctx context.Context, fn func(database.Transaction) error) error {
	return fn(t.Transaction)
}

func (s *privilegedInvitationStore) CreateInvitation(ctx context.Context, user identity.User, secret identity.OneTimeSecret, invite identity.Invitation) (identity.CreatedInvitation, error) {
	var result identity.CreatedInvitation
	err := s.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		adapter := invitationTransaction{tx}
		var err error
		result, err = identity.NewPostgreSQLInvitationStore(adapter).CreateInvitation(ctx, user, secret, invite)
		if err != nil {
			return err
		}
		store := workforce.NewPostgreSQLStore(adapter)
		member, err := store.CurrentMemberByUser(ctx, workforce.UserID(result.User.ID))
		if err == nil {
			if member.Status != workforce.MemberStatusPending && member.Status != workforce.MemberStatusActive {
				return identity.ErrInvitationConflict
			}
			return nil // Existing staff retain their selected employment relationship.
		}
		if !errors.Is(err, workforce.ErrMemberNotFound) {
			return err
		}
		relationship, _ := ctx.Value(invitationRelationshipKey{}).(workforce.RelationshipKind)
		if relationship == "" {
			relationship = workforce.RelationshipEmployee
		}
		candidate, err := workforce.NewMember(workforce.MemberID(uuid.NewString()), workforce.UserID(result.User.ID), relationship, invite.CreatedAt)
		if err != nil {
			return err
		}
		_, err = store.CreateMember(ctx, candidate, workforce.UserID(invite.InvitedBy))
		return err
	})
	if err != nil {
		return identity.CreatedInvitation{}, privilegedInvitationError(err)
	}
	return result, nil
}

func (s *privilegedInvitationStore) AcceptInvitation(ctx context.Context, pending identity.PendingInvitation, credential identity.Credential, assignment identity.RoleAssignment, at time.Time) (identity.User, error) {
	var user identity.User
	err := s.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		adapter := invitationTransaction{tx}
		var err error
		user, err = identity.NewPostgreSQLInvitationStore(adapter).AcceptInvitation(ctx, pending, credential, assignment, at)
		if err != nil {
			return err
		}
		store := workforce.NewPostgreSQLStore(adapter)
		member, err := store.CurrentMemberByUser(ctx, workforce.UserID(user.ID))
		if errors.Is(err, workforce.ErrMemberNotFound) {
			// Existing invitations predate automatic staff onboarding. Their first
			// acceptance creates a pending employee record before activation.
			candidate, newErr := workforce.NewMember(workforce.MemberID(uuid.NewString()), workforce.UserID(user.ID), workforce.RelationshipEmployee, at)
			if newErr != nil {
				return newErr
			}
			created, createErr := store.CreateMember(ctx, candidate, workforce.UserID(pending.InvitedBy))
			if createErr != nil {
				return createErr
			}
			member = created.Member
		} else if err != nil {
			return err
		}
		if member.Status == workforce.MemberStatusActive {
			return nil
		}
		if member.Status != workforce.MemberStatusPending {
			return identity.ErrInvitationConflict
		}
		_, err = store.TransitionMember(ctx, member.ID, member.Version, workforce.MemberStatusActive, at, workforce.UserID(user.ID))
		return err
	})
	if err != nil {
		return identity.User{}, privilegedInvitationError(err)
	}
	return user, nil
}

func privilegedInvitationError(err error) error {
	if errors.Is(err, workforce.ErrConflict) || errors.Is(err, workforce.ErrConcurrentUpdate) {
		return identity.ErrInvitationConflict
	}
	if errors.Is(err, identity.ErrInvitationConflict) || errors.Is(err, identity.ErrOneTimeSecretNotUsable) || errors.Is(err, identity.ErrConcurrentRepositoryUpdate) || errors.Is(err, identity.ErrEmailAlreadyExists) {
		return err
	}
	return fmt.Errorf("%w: staff invitation transaction: %w", identity.ErrInvitationUnavailable, err)
}
