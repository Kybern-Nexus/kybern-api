package academy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	AcademyDisciplinaryActionIssuedEventType   = "academy.discipline.action_issued.v1"
	AcademyDisciplinaryActionResolvedEventType = "academy.discipline.action_resolved.v1"
)

const disciplinaryActionProjection = `id::text,enrollment_id::text,cohort_id::text,course_id::text,user_id::text,action_type,status,reason,issued_by_user_id::text,issued_at,resolved_by_user_id::text,resolution_note,resolved_at,created_at,updated_at`

type PostgreSQLDisciplineStore struct {
	db          AdministrationDatabase
	enrollments *PostgreSQLApplicationEnrollmentStore
}

func NewPostgreSQLDisciplineStore(db AdministrationDatabase) *PostgreSQLDisciplineStore {
	return &PostgreSQLDisciplineStore{db: db, enrollments: NewPostgreSQLApplicationEnrollmentStore(db)}
}

func NewPostgreSQLDisciplineService(db AdministrationDatabase, authorizer AdministrationAuthorizer) (*DisciplineService, error) {
	if db == nil {
		return nil, ErrDisciplineUnavailable
	}
	return NewDisciplineService(NewPostgreSQLDisciplineStore(db), authorizer, randomAcademyIDGenerator{}, utcAdministrationClock{})
}

func (store *PostgreSQLDisciplineStore) FindEnrollment(ctx context.Context, id EnrollmentID) (Enrollment, error) {
	return store.enrollments.FindEnrollment(ctx, id)
}

func (store *PostgreSQLDisciplineStore) FindDisciplinaryAction(ctx context.Context, id DisciplinaryActionID) (DisciplinaryAction, error) {
	if err := validateDisciplinaryActionID(id); err != nil {
		return DisciplinaryAction{}, err
	}
	action, err := scanDisciplinaryAction(store.db.QueryRow(ctx, `SELECT `+disciplinaryActionProjection+` FROM academy.disciplinary_actions WHERE id=$1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return DisciplinaryAction{}, ErrDisciplinaryActionNotFound
	}
	if err != nil {
		return DisciplinaryAction{}, mapDisciplineError("find disciplinary action", err)
	}
	return action, nil
}

func (store *PostgreSQLDisciplineStore) ListDisciplinaryActions(ctx context.Context, enrollmentID EnrollmentID, limit int) ([]DisciplinaryAction, error) {
	if err := validateEnrollmentID(enrollmentID); err != nil {
		return nil, err
	}
	rows, err := store.db.Query(ctx, `SELECT `+disciplinaryActionProjection+` FROM academy.disciplinary_actions WHERE enrollment_id=$1::uuid ORDER BY issued_at DESC,id LIMIT $2`, enrollmentID, limit)
	if err != nil {
		return nil, mapDisciplineError("list disciplinary actions", err)
	}
	defer rows.Close()
	items := make([]DisciplinaryAction, 0)
	for rows.Next() {
		item, scanErr := scanDisciplinaryAction(rows)
		if scanErr != nil {
			return nil, mapDisciplineError("decode disciplinary action", scanErr)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDisciplineError("list disciplinary actions", err)
	}
	return items, nil
}

func (store *PostgreSQLDisciplineStore) CreateDisciplinaryAction(ctx context.Context, action DisciplinaryAction, enrollment *Enrollment, expectedEnrollmentUpdatedAt time.Time) (DisciplinaryAction, error) {
	if err := action.Validate(); err != nil {
		return DisciplinaryAction{}, err
	}
	var stored DisciplinaryAction
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := lockDisciplineEnrollment(ctx, tx, action.EnrollmentID, expectedEnrollmentUpdatedAt); err != nil {
			return err
		}
		var err error
		stored, err = scanDisciplinaryAction(tx.QueryRow(ctx, `INSERT INTO academy.disciplinary_actions (id,enrollment_id,cohort_id,course_id,user_id,action_type,status,reason,issued_by_user_id,issued_at,resolved_by_user_id,resolution_note,resolved_at,created_at,updated_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6,$7,$8,$9::uuid,$10,$11::uuid,$12,$13,$14,$15) RETURNING `+disciplinaryActionProjection,
			action.ID, action.EnrollmentID, action.CohortID, action.CourseID, action.UserID,
			action.Type, action.Status, action.Reason, action.IssuedByUserID, action.IssuedAt,
			nullableUserID(action.ResolvedByUserID), action.ResolutionNote, action.ResolvedAt,
			action.CreatedAt, action.UpdatedAt))
		if err != nil {
			return err
		}
		if enrollment != nil {
			changed, err := updateDisciplineEnrollment(ctx, tx, *enrollment, expectedEnrollmentUpdatedAt)
			if err != nil {
				return err
			}
			if err := enqueueDisciplineEnrollmentStatus(ctx, tx, changed, stored.IssuedByUserID); err != nil {
				return err
			}
		}
		return enqueueDisciplineEvent(ctx, tx, stored, AcademyDisciplinaryActionIssuedEventType, "disciplinary_action_issued", stored.IssuedByUserID, stored.IssuedAt)
	})
	if err != nil {
		return DisciplinaryAction{}, mapDisciplineWriteError("create disciplinary action", err)
	}
	return stored, nil
}

func (store *PostgreSQLDisciplineStore) ResolveDisciplinaryAction(ctx context.Context, action DisciplinaryAction, enrollment *Enrollment, expectedActionUpdatedAt, expectedEnrollmentUpdatedAt time.Time) (DisciplinaryAction, error) {
	if err := action.Validate(); err != nil {
		return DisciplinaryAction{}, err
	}
	var stored DisciplinaryAction
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var current string
		if err := tx.QueryRow(ctx, `SELECT status FROM academy.disciplinary_actions WHERE id=$1::uuid AND updated_at=$2 FOR UPDATE`, action.ID, expectedActionUpdatedAt).Scan(&current); errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentDisciplineUpdate
		} else if err != nil {
			return err
		}
		if DisciplinaryActionStatus(current) != DisciplinaryActionActive {
			return ErrDisciplineConflict
		}
		if enrollment != nil {
			if err := lockDisciplineEnrollment(ctx, tx, action.EnrollmentID, expectedEnrollmentUpdatedAt); err != nil {
				return err
			}
			changed, err := updateDisciplineEnrollment(ctx, tx, *enrollment, expectedEnrollmentUpdatedAt)
			if err != nil {
				return err
			}
			if err := enqueueDisciplineEnrollmentStatus(ctx, tx, changed, *action.ResolvedByUserID); err != nil {
				return err
			}
		}
		var err error
		stored, err = scanDisciplinaryAction(tx.QueryRow(ctx, `UPDATE academy.disciplinary_actions SET status=$2,resolved_by_user_id=$3::uuid,resolution_note=$4,resolved_at=$5,updated_at=$6 WHERE id=$1::uuid AND updated_at=$7 RETURNING `+disciplinaryActionProjection,
			action.ID, action.Status, nullableUserID(action.ResolvedByUserID), action.ResolutionNote,
			action.ResolvedAt, action.UpdatedAt, expectedActionUpdatedAt))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentDisciplineUpdate
		}
		if err != nil {
			return err
		}
		return enqueueDisciplineEvent(ctx, tx, stored, AcademyDisciplinaryActionResolvedEventType, "disciplinary_action_resolved", *stored.ResolvedByUserID, stored.UpdatedAt)
	})
	if err != nil {
		return DisciplinaryAction{}, mapDisciplineWriteError("resolve disciplinary action", err)
	}
	return stored, nil
}

func lockDisciplineEnrollment(ctx context.Context, tx database.Transaction, id EnrollmentID, expected time.Time) error {
	var ignored string
	err := tx.QueryRow(ctx, `SELECT status FROM academy.enrollments WHERE id=$1::uuid AND updated_at=$2 FOR UPDATE`, id, expected).Scan(&ignored)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConcurrentDisciplineUpdate
	}
	return err
}

func updateDisciplineEnrollment(ctx context.Context, tx database.Transaction, enrollment Enrollment, expected time.Time) (Enrollment, error) {
	if err := enrollment.Validate(); err != nil {
		return Enrollment{}, err
	}
	stored, err := scanEnrollment(tx.QueryRow(ctx, `UPDATE academy.enrollments SET status=$2,status_changed_at=$3,activated_at=$4,suspended_at=$5,suspension_reason=$6,completed_at=$7,cancelled_at=$8,cancellation_reason=$9,disqualified_at=$10,disqualification_reason=$11,updated_at=$12 WHERE id=$1::uuid AND updated_at=$13 RETURNING `+enrollmentProjection,
		enrollment.ID, enrollment.Status, enrollment.StatusChangedAt, enrollment.ActivatedAt,
		enrollment.SuspendedAt, enrollment.SuspensionReason, enrollment.CompletedAt,
		enrollment.CancelledAt, enrollment.CancellationReason, enrollment.DisqualifiedAt,
		enrollment.DisqualificationReason, enrollment.UpdatedAt, expected))
	if errors.Is(err, pgx.ErrNoRows) {
		return Enrollment{}, ErrConcurrentDisciplineUpdate
	}
	return stored, err
}

func scanDisciplinaryAction(row pgx.Row) (DisciplinaryAction, error) {
	var id, enrollmentID, cohortID, courseID, userID, actionType, status, issuer string
	var resolver *string
	var action DisciplinaryAction
	if err := row.Scan(&id, &enrollmentID, &cohortID, &courseID, &userID, &actionType, &status,
		&action.Reason, &issuer, &action.IssuedAt, &resolver, &action.ResolutionNote,
		&action.ResolvedAt, &action.CreatedAt, &action.UpdatedAt); err != nil {
		return DisciplinaryAction{}, err
	}
	action.ID = DisciplinaryActionID(id)
	action.EnrollmentID = EnrollmentID(enrollmentID)
	action.CohortID = CohortID(cohortID)
	action.CourseID = CourseID(courseID)
	action.UserID = UserID(userID)
	action.Type = DisciplinaryActionType(actionType)
	action.Status = DisciplinaryActionStatus(status)
	action.IssuedByUserID = UserID(issuer)
	if resolver != nil {
		value := UserID(*resolver)
		action.ResolvedByUserID = &value
	}
	if err := action.Validate(); err != nil {
		return DisciplinaryAction{}, fmt.Errorf("decode academy disciplinary action: %w", err)
	}
	return action, nil
}

func nullableUserID(value *UserID) any {
	if value == nil {
		return nil
	}
	return *value
}

func enqueueDisciplineEvent(ctx context.Context, tx database.Transaction, action DisciplinaryAction, eventType, operation string, actor UserID, at time.Time) error {
	return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{
		Type: eventType, Subject: string(action.ID), OccurredAt: at,
		Payload: administrationEventPayload{
			Operation: operation, ActorID: actor, CohortID: &action.CohortID,
			CourseID: &action.CourseID, EnrollmentID: &action.EnrollmentID,
			UserID: &action.UserID, DisciplinaryActionID: &action.ID,
			DisciplinaryActionType: action.Type.String(), Status: action.Status.String(),
		},
	})
}

func enqueueDisciplineEnrollmentStatus(ctx context.Context, tx database.Transaction, enrollment Enrollment, actor UserID) error {
	return enqueueApplicationEnrollmentEvent(ctx, tx, applicationEnrollmentEvent{
		Type: AcademyEnrollmentStatusChangedEventType, Subject: string(enrollment.ID),
		OccurredAt: enrollment.StatusChangedAt,
		Payload: applicationEnrollmentEventPayload{
			Operation: "enrollment_status_changed", ActorID: &actor,
			ApplicationID: &enrollment.ApplicationID, EnrollmentID: &enrollment.ID,
			CohortID: &enrollment.CohortID, CourseID: &enrollment.CourseID,
			UserID: &enrollment.UserID, Status: enrollment.Status.String(),
		},
	})
}

func mapDisciplineWriteError(operation string, err error) error {
	if errors.Is(err, ErrConcurrentDisciplineUpdate) || errors.Is(err, ErrDisciplineConflict) ||
		errors.Is(err, ErrInvalidModel) || errors.Is(err, ErrInvalidTransition) {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (pgErr.ConstraintName == "uq_disciplinary_actions_active_type" || pgErr.Code == "23505") {
		return ErrDisciplineConflict
	}
	return mapDisciplineError(operation, err)
}

func mapDisciplineError(operation string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return sanitizedAcademyPostgreSQLError(operation, pgErr)
	}
	return fmt.Errorf("%s: %w", operation, err)
}
