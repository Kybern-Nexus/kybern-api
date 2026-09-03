package workforce

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrMemberNotFound        = errors.New("Workforce member not found")
	ErrArmMembershipNotFound = errors.New("Workforce arm membership not found")
	ErrConflict              = errors.New("Workforce state conflicts with an existing record")
	ErrConcurrentUpdate      = errors.New("Workforce record changed concurrently")
	ErrUnavailable           = errors.New("Workforce service unavailable")
)

// Database is the persistence capability required by the Workforce adapter.
// It deliberately exposes no Identity repository or auth-schema dependency.
type Database interface {
	database.DBTX
	WithinTransaction(context.Context, func(database.Transaction) error) error
}

type MemberMutationResult struct {
	Member   Member
	Replayed bool
}

type MemberTransitionResult struct {
	Member                   Member
	EndedArmMemberships      []ArmMembership
	Replayed                 bool
	StaffAccessRevocationDue bool
}

type MemberFilters struct {
	Status       *MemberStatus
	Relationship *RelationshipKind
	Limit        int
	Offset       int
}

type MemberPage struct {
	Items  []Member
	Total  int
	Limit  int
	Offset int
}

type ArmMembershipMutationResult struct {
	Membership ArmMembership
	Replayed   bool
}

// Store is the Workforce-owned application port used by lifecycle use cases.
type Store interface {
	CreateMember(context.Context, Member, UserID) (MemberMutationResult, error)
	Member(context.Context, MemberID) (Member, error)
	CurrentMemberByUser(context.Context, UserID) (Member, error)
	ListMembers(context.Context, MemberFilters) (MemberPage, error)
	TransitionMember(context.Context, MemberID, int64, MemberStatus, time.Time, UserID) (MemberTransitionResult, error)
	CreateArmMembership(context.Context, ArmMembership, UserID) (ArmMembershipMutationResult, error)
	ArmMembership(context.Context, ArmMembershipID) (ArmMembership, error)
	ListArmMemberships(context.Context, MemberID) ([]ArmMembership, error)
	EndArmMembership(context.Context, ArmMembershipID, int64, time.Time, UserID) (ArmMembershipMutationResult, error)
}

type PostgreSQLStore struct{ db Database }

func NewPostgreSQLStore(db Database) *PostgreSQLStore { return &PostgreSQLStore{db: db} }

const memberProjection = `id::text,identity_user_id::text,relationship_kind,status,status_changed_at,
    activated_at,suspended_at,ended_at,version,created_at,updated_at`

const armMembershipProjection = `id::text,member_id::text,arm,status,starts_at,scheduled_ends_at,
    ended_at,version,created_at,updated_at`

func (store *PostgreSQLStore) CreateMember(ctx context.Context, candidate Member, actorID UserID) (MemberMutationResult, error) {
	if store == nil || store.db == nil {
		return MemberMutationResult{}, ErrUnavailable
	}
	if err := candidate.Validate(); err != nil {
		return MemberMutationResult{}, err
	}
	if err := validateUUID("actor_id", string(actorID)); err != nil {
		return MemberMutationResult{}, err
	}
	if candidate.Status != MemberStatusPending || candidate.Version != 1 {
		return MemberMutationResult{}, invalidField("member", "must begin as pending version one")
	}

	var result MemberMutationResult
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		stored, err := scanMember(tx.QueryRow(ctx, `INSERT INTO workforce.members (
            id,identity_user_id,relationship_kind,status,status_changed_at,activated_at,
            suspended_at,ended_at,version,created_at,updated_at
        ) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11)
        ON CONFLICT DO NOTHING RETURNING `+memberProjection,
			candidate.ID, candidate.UserID, candidate.Relationship, candidate.Status,
			candidate.StatusChangedAt, candidate.ActivatedAt, candidate.SuspendedAt,
			candidate.EndedAt, candidate.Version, candidate.CreatedAt, candidate.UpdatedAt))
		if err == nil {
			result = MemberMutationResult{Member: stored}
			if err := enqueueWorkforceEvent(ctx, tx, MemberCreatedEventType, string(stored.ID), MemberCreatedEventPayload{
				MemberID: stored.ID, IdentityUserID: stored.UserID, ActorUserID: actorID,
				Relationship: stored.Relationship, Status: stored.Status, CreatedAt: stored.CreatedAt,
			}, stored.CreatedAt); err != nil {
				return err
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		byID, idErr := findMember(ctx, tx, `id=$1::uuid`, candidate.ID, false)
		if idErr == nil {
			if byID.UserID != candidate.UserID || byID.Relationship != candidate.Relationship {
				return ErrConflict
			}
			result = MemberMutationResult{Member: byID, Replayed: true}
			return nil
		}
		if !errors.Is(idErr, ErrMemberNotFound) {
			return idErr
		}

		current, currentErr := findMember(ctx, tx, `identity_user_id=$1::uuid AND status<>'ended'`, candidate.UserID, false)
		if currentErr != nil {
			if errors.Is(currentErr, ErrMemberNotFound) {
				return ErrConflict
			}
			return currentErr
		}
		if current.Relationship != candidate.Relationship {
			return ErrConflict
		}
		result = MemberMutationResult{Member: current, Replayed: true}
		return nil
	})
	if err != nil {
		return MemberMutationResult{}, repositoryError("create member", err)
	}
	return result, nil
}

func (store *PostgreSQLStore) Member(ctx context.Context, id MemberID) (Member, error) {
	if store == nil || store.db == nil {
		return Member{}, ErrUnavailable
	}
	if err := validateUUID("member_id", string(id)); err != nil {
		return Member{}, err
	}
	value, err := findMember(ctx, store.db, `id=$1::uuid`, id, false)
	if err != nil {
		return Member{}, repositoryError("load member", err)
	}
	return value, nil
}

func (store *PostgreSQLStore) CurrentMemberByUser(ctx context.Context, userID UserID) (Member, error) {
	if store == nil || store.db == nil {
		return Member{}, ErrUnavailable
	}
	if err := validateUUID("user_id", string(userID)); err != nil {
		return Member{}, err
	}
	value, err := findMember(ctx, store.db, `identity_user_id=$1::uuid AND status<>'ended'`, userID, false)
	if err != nil {
		return Member{}, repositoryError("load current member", err)
	}
	return value, nil
}

func (store *PostgreSQLStore) ListMembers(ctx context.Context, filters MemberFilters) (MemberPage, error) {
	if store == nil || store.db == nil {
		return MemberPage{}, ErrUnavailable
	}
	status, relationship := "", ""
	if filters.Status != nil {
		status = string(*filters.Status)
	}
	if filters.Relationship != nil {
		relationship = string(*filters.Relationship)
	}
	page := MemberPage{Items: make([]Member, 0), Limit: filters.Limit, Offset: filters.Offset}
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM workforce.members
		WHERE ($1='' OR status=$1) AND ($2='' OR relationship_kind=$2)`,
		status, relationship,
	).Scan(&page.Total); err != nil {
		return MemberPage{}, repositoryError("count members", err)
	}
	rows, err := store.db.Query(ctx, `SELECT `+memberProjection+` FROM workforce.members
		WHERE ($1='' OR status=$1) AND ($2='' OR relationship_kind=$2)
		ORDER BY created_at DESC,id LIMIT $3 OFFSET $4`,
		status, relationship, filters.Limit, filters.Offset,
	)
	if err != nil {
		return MemberPage{}, repositoryError("list members", err)
	}
	defer rows.Close()
	for rows.Next() {
		member, scanErr := scanMember(rows)
		if scanErr != nil {
			return MemberPage{}, repositoryError("list members", scanErr)
		}
		page.Items = append(page.Items, member)
	}
	if err := rows.Err(); err != nil {
		return MemberPage{}, repositoryError("list members", err)
	}
	return page, nil
}

func (store *PostgreSQLStore) TransitionMember(
	ctx context.Context,
	id MemberID,
	expectedVersion int64,
	next MemberStatus,
	at time.Time,
	actorID UserID,
) (MemberTransitionResult, error) {
	if store == nil || store.db == nil {
		return MemberTransitionResult{}, ErrUnavailable
	}
	if err := validateUUID("member_id", string(id)); err != nil {
		return MemberTransitionResult{}, err
	}
	if err := validateUUID("actor_id", string(actorID)); err != nil {
		return MemberTransitionResult{}, err
	}
	if expectedVersion < 1 {
		return MemberTransitionResult{}, invalidField("expected_version", "must be greater than zero")
	}
	if !next.Valid() {
		return MemberTransitionResult{}, invalidField("status", "is unsupported")
	}
	if at.IsZero() {
		return MemberTransitionResult{}, invalidField("transition_at", "is required")
	}

	var result MemberTransitionResult
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := findMember(ctx, tx, `id=$1::uuid`, id, true)
		if err != nil {
			return err
		}
		if current.Status == next {
			if expectedVersion != current.Version && expectedVersion != current.Version-1 {
				return ErrConcurrentUpdate
			}
			result = MemberTransitionResult{
				Member: current, Replayed: true,
				StaffAccessRevocationDue: next == MemberStatusSuspended || next == MemberStatusEnded,
			}
			return nil
		}
		if current.Version != expectedVersion {
			return ErrConcurrentUpdate
		}
		updated, err := current.Transition(next, at)
		if err != nil {
			return err
		}

		if next == MemberStatusEnded {
			memberships, err := endCurrentArmMemberships(ctx, tx, id, at)
			if err != nil {
				return err
			}
			result.EndedArmMemberships = memberships
		}

		stored, err := scanMember(tx.QueryRow(ctx, `UPDATE workforce.members SET
            status=$2,status_changed_at=$3,activated_at=$4,suspended_at=$5,ended_at=$6,
            version=$7,updated_at=$8
        WHERE id=$1::uuid AND version=$9 RETURNING `+memberProjection,
			updated.ID, updated.Status, updated.StatusChangedAt, updated.ActivatedAt,
			updated.SuspendedAt, updated.EndedAt, updated.Version, updated.UpdatedAt,
			expectedVersion))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentUpdate
		}
		if err != nil {
			return err
		}
		result.Member = stored
		result.StaffAccessRevocationDue = next == MemberStatusSuspended || next == MemberStatusEnded
		if err := enqueueWorkforceEvent(ctx, tx, MemberStatusChangedEventType, string(stored.ID), MemberStatusChangedEventPayload{
			MemberID: stored.ID, IdentityUserID: stored.UserID, ActorUserID: actorID,
			From: current.Status, To: stored.Status, ChangedAt: stored.StatusChangedAt,
		}, stored.StatusChangedAt); err != nil {
			return err
		}
		for _, membership := range result.EndedArmMemberships {
			if err := enqueueWorkforceEvent(ctx, tx, ArmMembershipEndedEventType, string(membership.ID), ArmMembershipEndedEventPayload{
				ArmMembershipID: membership.ID, MemberID: membership.MemberID,
				IdentityUserID: stored.UserID, ActorUserID: actorID, Arm: membership.Arm,
				Status: membership.Status, Trigger: ArmMembershipEndByOffboarding, EndedAt: *membership.EndedAt,
			}, *membership.EndedAt); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return MemberTransitionResult{}, repositoryError("transition member", err)
	}
	return result, nil
}

func (store *PostgreSQLStore) CreateArmMembership(
	ctx context.Context,
	candidate ArmMembership,
	actorID UserID,
) (ArmMembershipMutationResult, error) {
	if store == nil || store.db == nil {
		return ArmMembershipMutationResult{}, ErrUnavailable
	}
	if err := candidate.Validate(); err != nil {
		return ArmMembershipMutationResult{}, err
	}
	if err := validateUUID("actor_id", string(actorID)); err != nil {
		return ArmMembershipMutationResult{}, err
	}
	if candidate.Status != ArmMembershipStatusActive || candidate.Version != 1 {
		return ArmMembershipMutationResult{}, invalidField("arm_membership", "must begin as active version one")
	}

	var result ArmMembershipMutationResult
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		member, err := findMember(ctx, tx, `id=$1::uuid`, candidate.MemberID, true)
		if err != nil {
			return err
		}
		if member.Status == MemberStatusEnded {
			return fmt.Errorf("%w: ended member cannot receive an arm membership", ErrInvalidTransition)
		}

		existing, err := findArmMembership(ctx, tx,
			`member_id=$1::uuid AND arm=$2 AND status='active' AND starts_at=$3
             AND scheduled_ends_at IS NOT DISTINCT FROM $4::timestamptz`,
			[]any{candidate.MemberID, candidate.Arm, candidate.StartsAt, candidate.ScheduledEndsAt}, false)
		if err == nil {
			result = ArmMembershipMutationResult{Membership: existing, Replayed: true}
			return nil
		}
		if !errors.Is(err, ErrArmMembershipNotFound) {
			return err
		}

		stored, err := scanArmMembership(tx.QueryRow(ctx, `INSERT INTO workforce.arm_memberships (
            id,member_id,arm,status,starts_at,scheduled_ends_at,ended_at,version,created_at,updated_at
        ) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING `+armMembershipProjection,
			candidate.ID, candidate.MemberID, candidate.Arm, candidate.Status,
			candidate.StartsAt, candidate.ScheduledEndsAt, candidate.EndedAt,
			candidate.Version, candidate.CreatedAt, candidate.UpdatedAt))
		if err != nil {
			return err
		}
		result = ArmMembershipMutationResult{Membership: stored}
		if err := enqueueWorkforceEvent(ctx, tx, ArmMembershipCreatedEventType, string(stored.ID), ArmMembershipCreatedEventPayload{
			ArmMembershipID: stored.ID, MemberID: stored.MemberID,
			IdentityUserID: member.UserID, ActorUserID: actorID, Arm: stored.Arm,
			Status: stored.Status, StartsAt: stored.StartsAt,
			ScheduledEndsAt: stored.ScheduledEndsAt, CreatedAt: stored.CreatedAt,
		}, stored.CreatedAt); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return ArmMembershipMutationResult{}, repositoryError("create arm membership", err)
	}
	return result, nil
}

func (store *PostgreSQLStore) ArmMembership(ctx context.Context, id ArmMembershipID) (ArmMembership, error) {
	if store == nil || store.db == nil {
		return ArmMembership{}, ErrUnavailable
	}
	if err := validateUUID("arm_membership_id", string(id)); err != nil {
		return ArmMembership{}, err
	}
	value, err := findArmMembership(ctx, store.db, `id=$1::uuid`, []any{id}, false)
	if err != nil {
		return ArmMembership{}, repositoryError("load arm membership", err)
	}
	return value, nil
}

func (store *PostgreSQLStore) ListArmMemberships(ctx context.Context, memberID MemberID) ([]ArmMembership, error) {
	if store == nil || store.db == nil {
		return nil, ErrUnavailable
	}
	if err := validateUUID("member_id", string(memberID)); err != nil {
		return nil, err
	}
	if _, err := findMember(ctx, store.db, `id=$1::uuid`, memberID, false); err != nil {
		return nil, repositoryError("load member before listing arm memberships", err)
	}
	rows, err := store.db.Query(ctx, `SELECT `+armMembershipProjection+`
        FROM workforce.arm_memberships WHERE member_id=$1::uuid
        ORDER BY starts_at DESC,id`, memberID)
	if err != nil {
		return nil, repositoryError("list arm memberships", err)
	}
	defer rows.Close()
	values := make([]ArmMembership, 0)
	for rows.Next() {
		value, scanErr := scanArmMembership(rows)
		if scanErr != nil {
			return nil, repositoryError("list arm memberships", scanErr)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, repositoryError("list arm memberships", err)
	}
	return values, nil
}

func (store *PostgreSQLStore) EndArmMembership(
	ctx context.Context,
	id ArmMembershipID,
	expectedVersion int64,
	at time.Time,
	actorID UserID,
) (ArmMembershipMutationResult, error) {
	if store == nil || store.db == nil {
		return ArmMembershipMutationResult{}, ErrUnavailable
	}
	if err := validateUUID("arm_membership_id", string(id)); err != nil {
		return ArmMembershipMutationResult{}, err
	}
	if err := validateUUID("actor_id", string(actorID)); err != nil {
		return ArmMembershipMutationResult{}, err
	}
	if expectedVersion < 1 {
		return ArmMembershipMutationResult{}, invalidField("expected_version", "must be greater than zero")
	}
	if at.IsZero() {
		return ArmMembershipMutationResult{}, invalidField("ended_at", "is required")
	}

	var result ArmMembershipMutationResult
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var memberID MemberID
		if err := tx.QueryRow(ctx, `SELECT member_id::text FROM workforce.arm_memberships WHERE id=$1::uuid`, id).Scan(&memberID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrArmMembershipNotFound
			}
			return err
		}
		member, err := findMember(ctx, tx, `id=$1::uuid`, memberID, true)
		if err != nil {
			return err
		}
		current, err := findArmMembership(ctx, tx, `id=$1::uuid`, []any{id}, true)
		if err != nil {
			return err
		}
		if current.Status == ArmMembershipStatusEnded {
			if expectedVersion != current.Version && expectedVersion != current.Version-1 {
				return ErrConcurrentUpdate
			}
			result = ArmMembershipMutationResult{Membership: current, Replayed: true}
			return nil
		}
		if current.Version != expectedVersion {
			return ErrConcurrentUpdate
		}
		updated, err := current.End(at)
		if err != nil {
			return err
		}
		stored, err := scanArmMembership(tx.QueryRow(ctx, `UPDATE workforce.arm_memberships SET
            status=$2,ended_at=$3,version=$4,updated_at=$5
        WHERE id=$1::uuid AND version=$6 RETURNING `+armMembershipProjection,
			updated.ID, updated.Status, updated.EndedAt, updated.Version,
			updated.UpdatedAt, expectedVersion))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentUpdate
		}
		if err != nil {
			return err
		}
		result = ArmMembershipMutationResult{Membership: stored}
		if err := enqueueWorkforceEvent(ctx, tx, ArmMembershipEndedEventType, string(stored.ID), ArmMembershipEndedEventPayload{
			ArmMembershipID: stored.ID, MemberID: stored.MemberID,
			IdentityUserID: member.UserID, ActorUserID: actorID, Arm: stored.Arm,
			Status: stored.Status, Trigger: ArmMembershipEndExplicit, EndedAt: *stored.EndedAt,
		}, *stored.EndedAt); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return ArmMembershipMutationResult{}, repositoryError("end arm membership", err)
	}
	return result, nil
}

func findMember(ctx context.Context, db database.DBTX, predicate string, value any, lock bool) (Member, error) {
	query := `SELECT ` + memberProjection + ` FROM workforce.members WHERE ` + predicate
	if lock {
		query += ` FOR UPDATE`
	}
	member, err := scanMember(db.QueryRow(ctx, query, value))
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrMemberNotFound
	}
	return member, err
}

func findArmMembership(
	ctx context.Context,
	db database.DBTX,
	predicate string,
	arguments []any,
	lock bool,
) (ArmMembership, error) {
	query := `SELECT ` + armMembershipProjection + ` FROM workforce.arm_memberships WHERE ` + predicate
	if lock {
		query += ` FOR UPDATE`
	}
	value, err := scanArmMembership(db.QueryRow(ctx, query, arguments...))
	if errors.Is(err, pgx.ErrNoRows) {
		return ArmMembership{}, ErrArmMembershipNotFound
	}
	return value, err
}

func endCurrentArmMemberships(
	ctx context.Context,
	tx database.Transaction,
	memberID MemberID,
	at time.Time,
) ([]ArmMembership, error) {
	rows, err := tx.Query(ctx, `UPDATE workforce.arm_memberships SET
        status='ended',ended_at=$2,version=version+1,updated_at=$2
        WHERE member_id=$1::uuid AND status='active'
        RETURNING `+armMembershipProjection, memberID, at)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make([]ArmMembership, 0)
	for rows.Next() {
		value, scanErr := scanArmMembership(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(values, func(left, right int) bool {
		if values[left].StartsAt.Equal(values[right].StartsAt) {
			return values[left].ID < values[right].ID
		}
		return values[left].StartsAt.Before(values[right].StartsAt)
	})
	return values, nil
}

func scanMember(row pgx.Row) (Member, error) {
	var value Member
	err := row.Scan(
		&value.ID, &value.UserID, &value.Relationship, &value.Status,
		&value.StatusChangedAt, &value.ActivatedAt, &value.SuspendedAt,
		&value.EndedAt, &value.Version, &value.CreatedAt, &value.UpdatedAt,
	)
	if err != nil {
		return Member{}, err
	}
	if err := value.Validate(); err != nil {
		return Member{}, err
	}
	return value, nil
}

func scanArmMembership(row pgx.Row) (ArmMembership, error) {
	var value ArmMembership
	err := row.Scan(
		&value.ID, &value.MemberID, &value.Arm, &value.Status,
		&value.StartsAt, &value.ScheduledEndsAt, &value.EndedAt,
		&value.Version, &value.CreatedAt, &value.UpdatedAt,
	)
	if err != nil {
		return ArmMembership{}, err
	}
	if err := value.Validate(); err != nil {
		return ArmMembership{}, err
	}
	return value, nil
}

func repositoryError(operation string, err error) error {
	if errors.Is(err, errEventPublication) {
		return fmt.Errorf("%w: %s", ErrUnavailable, operation)
	}
	for _, known := range []error{
		ErrMemberNotFound, ErrArmMembershipNotFound, ErrConflict,
		ErrConcurrentUpdate, ErrInvalidModel, ErrInvalidTransition,
	} {
		if errors.Is(err, known) {
			return err
		}
	}
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) {
		switch postgresError.Code {
		case "23505", "23P01":
			return ErrConflict
		case "23503":
			return ErrMemberNotFound
		case "23514", "22P02":
			return ErrInvalidModel
		}
	}
	return fmt.Errorf("%w: %s", ErrUnavailable, operation)
}
