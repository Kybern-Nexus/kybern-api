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
	AcademyClassSessionScheduledEventType     = "academy.session.scheduled.v1"
	AcademyClassSessionRescheduledEventType   = "academy.session.rescheduled.v1"
	AcademyClassSessionCancelledEventType     = "academy.session.cancelled.v1"
	AcademySessionRecordingPublishedEventType = "academy.session.recording_published.v1"
)

const classSessionProjection = `
    id::text,
    course_id::text,
    curriculum_version_id::text,
    curriculum_week_id::text,
    title,
    meeting_url,
    starts_at,
    ends_at,
    created_by_user_id::text,
    cancelled_at,
    cancellation_reason,
    created_at,
    updated_at`

type PostgreSQLClassSessionStore struct {
	db             AdministrationDatabase
	administration *PostgreSQLAdministrationStore
	curriculum     *PostgreSQLCurriculumContentStore
}

func NewPostgreSQLClassSessionStore(db AdministrationDatabase) *PostgreSQLClassSessionStore {
	return &PostgreSQLClassSessionStore{
		db: db, administration: NewPostgreSQLAdministrationStore(db),
		curriculum: NewPostgreSQLCurriculumContentStore(db),
	}
}

func NewPostgreSQLClassSessionService(db AdministrationDatabase, authorizer AdministrationAuthorizer) (*ClassSessionService, error) {
	if db == nil {
		return nil, ErrClassSessionUnavailable
	}
	return NewClassSessionService(NewPostgreSQLClassSessionStore(db), authorizer, randomAcademyIDGenerator{}, utcAdministrationClock{})
}

func (store *PostgreSQLClassSessionStore) FindCourse(ctx context.Context, id CourseID) (Course, error) {
	if err := store.available(); err != nil {
		return Course{}, err
	}
	return store.administration.FindCourse(ctx, id)
}

func (store *PostgreSQLClassSessionStore) FindCohort(ctx context.Context, id CohortID) (Cohort, error) {
	if err := store.available(); err != nil {
		return Cohort{}, err
	}
	return store.administration.FindCohort(ctx, id)
}

func (store *PostgreSQLClassSessionStore) FindActiveInstructorAssignment(ctx context.Context, courseID CourseID, userID UserID, at time.Time) (CourseInstructorAssignment, error) {
	if err := store.available(); err != nil {
		return CourseInstructorAssignment{}, err
	}
	return store.administration.FindActiveInstructorAssignment(ctx, courseID, userID, at)
}

func (store *PostgreSQLClassSessionStore) HasActiveEnrollment(ctx context.Context, userID UserID, courseID CourseID) (bool, error) {
	if err := store.available(); err != nil {
		return false, err
	}
	return store.curriculum.HasActiveEnrollment(ctx, userID, courseID)
}

func (store *PostgreSQLClassSessionStore) FindPublishedCurriculumWeek(ctx context.Context, courseID CourseID, weekID CurriculumWeekID) (CurriculumWeek, error) {
	if err := store.available(); err != nil {
		return CurriculumWeek{}, err
	}
	if err := validateCourseID(courseID); err != nil {
		return CurriculumWeek{}, err
	}
	if err := validateCurriculumWeekID(weekID); err != nil {
		return CurriculumWeek{}, err
	}
	var versionID string
	var week CurriculumWeek
	err := store.db.QueryRow(ctx, `
		SELECT week.curriculum_version_id::text, week.position, week.title,
		       week.summary, week.created_at, week.updated_at
		FROM academy.curriculum_weeks AS week
		JOIN academy.courses AS course
		  ON course.id = $1::uuid
		 AND course.status = 'published'
		 AND course.published_curriculum_version_id = week.curriculum_version_id
		WHERE week.id = $2::uuid`, courseID, weekID).Scan(
		&versionID, &week.Position, &week.Title, &week.Summary, &week.CreatedAt, &week.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return CurriculumWeek{}, ErrCurriculumWeekNotFound
	}
	if err != nil {
		return CurriculumWeek{}, mapAcademyReadError("find published curriculum week", err)
	}
	week.ID, week.CurriculumVersionID, week.Materials = weekID, CurriculumVersionID(versionID), []CurriculumMaterial{}
	if err := week.Validate(); err != nil {
		return CurriculumWeek{}, fmt.Errorf("decode published curriculum week: %w", err)
	}
	return week, nil
}

func (store *PostgreSQLClassSessionStore) CreateClassSession(ctx context.Context, session ClassSession, actorID UserID, requireAssignment bool) (ClassSession, error) {
	if err := store.available(); err != nil {
		return ClassSession{}, err
	}
	if err := session.Validate(); err != nil {
		return ClassSession{}, err
	}
	var stored ClassSession
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := revalidateSessionManager(ctx, tx, session.CourseID, actorID, session.CreatedAt, requireAssignment); err != nil {
			return err
		}
		var insertErr error
		stored, insertErr = scanClassSession(tx.QueryRow(ctx, `
			INSERT INTO academy.class_sessions (
			    id, course_id, curriculum_version_id, curriculum_week_id,
			    title, meeting_url, starts_at, ends_at, created_by_user_id,
			    cancelled_at, cancellation_reason, created_at, updated_at
			)
			SELECT $1::uuid, course.id, week.curriculum_version_id, week.id,
			       $5, $6, $7, $8, $9::uuid, NULL, '', $10, $10
			FROM academy.courses AS course
			JOIN academy.cohorts AS cohort ON cohort.id = course.cohort_id
			JOIN academy.curriculum_weeks AS week ON week.id = $4::uuid
			WHERE course.id = $2::uuid
			  AND course.status = 'published'
			  AND course.published_curriculum_version_id = $3::uuid
			  AND week.curriculum_version_id = $3::uuid
			  AND $7 >= cohort.starts_at AND $8 <= cohort.ends_at
			RETURNING `+classSessionProjection,
			session.ID, session.CourseID, session.CurriculumVersionID, session.CurriculumWeekID,
			session.Title, session.MeetingURL, session.StartsAt, session.EndsAt,
			session.CreatedByUserID, session.CreatedAt,
		))
		if errors.Is(insertErr, pgx.ErrNoRows) {
			return ErrClassSessionConflict
		}
		if insertErr != nil {
			return insertErr
		}
		return enqueueClassSessionEvent(ctx, tx, AcademyClassSessionScheduledEventType, "class_session_scheduled", stored, actorID, nil)
	})
	if err != nil {
		return ClassSession{}, mapClassSessionWriteError("create class session", err)
	}
	return stored, nil
}

func (store *PostgreSQLClassSessionStore) FindClassSession(ctx context.Context, id ClassSessionID) (ClassSession, []SessionRecording, error) {
	if err := store.available(); err != nil {
		return ClassSession{}, nil, err
	}
	if err := validateClassSessionID(id); err != nil {
		return ClassSession{}, nil, err
	}
	session, err := scanClassSession(store.db.QueryRow(ctx, `SELECT `+classSessionProjection+` FROM academy.class_sessions WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return ClassSession{}, nil, ErrClassSessionNotFound
	}
	if err != nil {
		return ClassSession{}, nil, mapAcademyReadError("find class session", err)
	}
	recordings, err := listSessionRecordings(ctx, store.db, []ClassSessionID{id})
	if err != nil {
		return ClassSession{}, nil, mapAcademyReadError("list session recordings", err)
	}
	return session, recordings[id], nil
}

func (store *PostgreSQLClassSessionStore) ListClassSessions(ctx context.Context, courseID CourseID, limit, offset int) ([]ClassSession, map[ClassSessionID][]SessionRecording, int, error) {
	if err := store.available(); err != nil {
		return nil, nil, 0, err
	}
	if err := validateCourseID(courseID); err != nil {
		return nil, nil, 0, err
	}
	if err := validateAdministrationListLimit(limit); err != nil {
		return nil, nil, 0, err
	}
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.class_sessions WHERE course_id = $1::uuid`, courseID).Scan(&total); err != nil {
		return nil, nil, 0, mapAcademyReadError("count class sessions", err)
	}
	rows, err := store.db.Query(ctx, `SELECT `+classSessionProjection+` FROM academy.class_sessions WHERE course_id = $1::uuid ORDER BY starts_at, id LIMIT $2 OFFSET $3`, courseID, limit, offset)
	if err != nil {
		return nil, nil, 0, mapAcademyReadError("list class sessions", err)
	}
	defer rows.Close()
	sessions := make([]ClassSession, 0)
	ids := make([]ClassSessionID, 0)
	for rows.Next() {
		session, scanErr := scanClassSession(rows)
		if scanErr != nil {
			return nil, nil, 0, scanErr
		}
		sessions, ids = append(sessions, session), append(ids, session.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, 0, err
	}
	recordings, err := listSessionRecordings(ctx, store.db, ids)
	if err != nil {
		return nil, nil, 0, mapAcademyReadError("list session recordings", err)
	}
	return sessions, recordings, total, nil
}

func (store *PostgreSQLClassSessionStore) ListClassSessionReschedules(ctx context.Context, sessionID ClassSessionID) ([]ClassSessionReschedule, error) {
	if err := store.available(); err != nil {
		return nil, err
	}
	rows, err := store.db.Query(ctx, `
		SELECT id::text, session_id::text, actor_user_id::text,
		       previous_starts_at, previous_ends_at, new_starts_at, new_ends_at,
		       reason, created_at
		FROM academy.class_session_reschedules
		WHERE session_id = $1::uuid ORDER BY created_at, id`, sessionID)
	if err != nil {
		return nil, mapAcademyReadError("list class session reschedules", err)
	}
	defer rows.Close()
	changes := make([]ClassSessionReschedule, 0)
	for rows.Next() {
		var id, idSession, actor string
		var change ClassSessionReschedule
		if err := rows.Scan(&id, &idSession, &actor, &change.PreviousStartsAt, &change.PreviousEndsAt, &change.NewStartsAt, &change.NewEndsAt, &change.Reason, &change.CreatedAt); err != nil {
			return nil, err
		}
		change.ID, change.SessionID, change.ActorID = ClassSessionRescheduleID(id), ClassSessionID(idSession), UserID(actor)
		if err := change.Validate(); err != nil {
			return nil, fmt.Errorf("decode class session reschedule: %w", err)
		}
		changes = append(changes, change)
	}
	return changes, rows.Err()
}

func (store *PostgreSQLClassSessionStore) RescheduleClassSession(ctx context.Context, updated ClassSession, change ClassSessionReschedule, expectedUpdatedAt time.Time, actorID UserID, requireAssignment bool) (ClassSession, error) {
	if err := updated.Validate(); err != nil {
		return ClassSession{}, err
	}
	if err := change.Validate(); err != nil {
		return ClassSession{}, err
	}
	var stored ClassSession
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := lockClassSession(ctx, tx, updated.ID, expectedUpdatedAt)
		if err != nil {
			return err
		}
		if current.CancelledAt != nil || !change.CreatedAt.Before(current.StartsAt) || current.StartsAt != change.PreviousStartsAt || current.EndsAt != change.PreviousEndsAt {
			return ErrClassSessionConflict
		}
		if err := revalidateSessionManager(ctx, tx, current.CourseID, actorID, change.CreatedAt, requireAssignment); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO academy.class_session_reschedules (id, session_id, actor_user_id, previous_starts_at, previous_ends_at, new_starts_at, new_ends_at, reason, created_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9)`, change.ID, change.SessionID, change.ActorID, change.PreviousStartsAt, change.PreviousEndsAt, change.NewStartsAt, change.NewEndsAt, change.Reason, change.CreatedAt); err != nil {
			return err
		}
		stored, err = scanClassSession(tx.QueryRow(ctx, `UPDATE academy.class_sessions SET starts_at=$2, ends_at=$3, updated_at=$4 WHERE id=$1::uuid AND updated_at=$5 RETURNING `+classSessionProjection, updated.ID, updated.StartsAt, updated.EndsAt, updated.UpdatedAt, expectedUpdatedAt))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentAdministrationUpdate
		}
		if err != nil {
			return err
		}
		return enqueueClassSessionEvent(ctx, tx, AcademyClassSessionRescheduledEventType, "class_session_rescheduled", stored, actorID, nil)
	})
	if err != nil {
		return ClassSession{}, mapClassSessionWriteError("reschedule class session", err)
	}
	return stored, nil
}

func (store *PostgreSQLClassSessionStore) CancelClassSession(ctx context.Context, updated ClassSession, expectedUpdatedAt time.Time, actorID UserID, requireAssignment bool) (ClassSession, error) {
	if err := updated.Validate(); err != nil {
		return ClassSession{}, err
	}
	var stored ClassSession
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := lockClassSession(ctx, tx, updated.ID, expectedUpdatedAt)
		if err != nil {
			return err
		}
		if current.CancelledAt != nil || !updated.UpdatedAt.Before(current.EndsAt) {
			return ErrClassSessionConflict
		}
		if err := revalidateSessionManager(ctx, tx, current.CourseID, actorID, updated.UpdatedAt, requireAssignment); err != nil {
			return err
		}
		stored, err = scanClassSession(tx.QueryRow(ctx, `UPDATE academy.class_sessions SET cancelled_at=$2, cancellation_reason=$3, updated_at=$2 WHERE id=$1::uuid AND updated_at=$4 RETURNING `+classSessionProjection, updated.ID, updated.CancelledAt, updated.CancellationReason, expectedUpdatedAt))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentAdministrationUpdate
		}
		if err != nil {
			return err
		}
		return enqueueClassSessionEvent(ctx, tx, AcademyClassSessionCancelledEventType, "class_session_cancelled", stored, actorID, nil)
	})
	if err != nil {
		return ClassSession{}, mapClassSessionWriteError("cancel class session", err)
	}
	return stored, nil
}

func (store *PostgreSQLClassSessionStore) PublishSessionRecording(ctx context.Context, session ClassSession, recording SessionRecording, expectedUpdatedAt time.Time, actorID UserID, requireAssignment bool) (ClassSession, SessionRecording, error) {
	if err := recording.Validate(); err != nil {
		return ClassSession{}, SessionRecording{}, err
	}
	var storedSession ClassSession
	var storedRecording SessionRecording
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := lockClassSession(ctx, tx, session.ID, expectedUpdatedAt)
		if err != nil {
			return err
		}
		if current.CancelledAt != nil || recording.PublishedAt.Before(current.StartsAt) {
			return ErrClassSessionConflict
		}
		if err := revalidateSessionManager(ctx, tx, current.CourseID, actorID, recording.PublishedAt, requireAssignment); err != nil {
			return err
		}
		var position int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(position),0)+1 FROM academy.class_session_recordings WHERE session_id=$1::uuid`, session.ID).Scan(&position); err != nil {
			return err
		}
		if position > MaximumSessionRecordings {
			return ErrClassSessionConflict
		}
		recording.Position = position
		var id, sessionID, publisher string
		if err := tx.QueryRow(ctx, `INSERT INTO academy.class_session_recordings (id,session_id,position,title,url,published_by_user_id,published_at) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6::uuid,$7) RETURNING id::text,session_id::text,position,title,url,published_by_user_id::text,published_at`, recording.ID, recording.SessionID, recording.Position, recording.Title, recording.URL, recording.PublishedByUserID, recording.PublishedAt).Scan(&id, &sessionID, &storedRecording.Position, &storedRecording.Title, &storedRecording.URL, &publisher, &storedRecording.PublishedAt); err != nil {
			return err
		}
		storedRecording.ID, storedRecording.SessionID, storedRecording.PublishedByUserID = SessionRecordingID(id), ClassSessionID(sessionID), UserID(publisher)
		storedSession, err = scanClassSession(tx.QueryRow(ctx, `UPDATE academy.class_sessions SET updated_at=$2 WHERE id=$1::uuid AND updated_at=$3 RETURNING `+classSessionProjection, session.ID, recording.PublishedAt, expectedUpdatedAt))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentAdministrationUpdate
		}
		if err != nil {
			return err
		}
		return enqueueClassSessionEvent(ctx, tx, AcademySessionRecordingPublishedEventType, "session_recording_published", storedSession, actorID, &storedRecording.ID)
	})
	if err != nil {
		return ClassSession{}, SessionRecording{}, mapClassSessionWriteError("publish session recording", err)
	}
	return storedSession, storedRecording, nil
}

func scanClassSession(row pgx.Row) (ClassSession, error) {
	var id, courseID, versionID, weekID, creator string
	var session ClassSession
	if err := row.Scan(&id, &courseID, &versionID, &weekID, &session.Title, &session.MeetingURL, &session.StartsAt, &session.EndsAt, &creator, &session.CancelledAt, &session.CancellationReason, &session.CreatedAt, &session.UpdatedAt); err != nil {
		return ClassSession{}, err
	}
	session.ID, session.CourseID = ClassSessionID(id), CourseID(courseID)
	session.CurriculumVersionID, session.CurriculumWeekID = CurriculumVersionID(versionID), CurriculumWeekID(weekID)
	session.CreatedByUserID = UserID(creator)
	if err := session.Validate(); err != nil {
		return ClassSession{}, fmt.Errorf("decode class session: %w", err)
	}
	return session, nil
}

func lockClassSession(ctx context.Context, tx database.Transaction, id ClassSessionID, expectedUpdatedAt time.Time) (ClassSession, error) {
	session, err := scanClassSession(tx.QueryRow(ctx, `SELECT `+classSessionProjection+` FROM academy.class_sessions WHERE id=$1::uuid AND updated_at=$2 FOR UPDATE`, id, expectedUpdatedAt))
	if errors.Is(err, pgx.ErrNoRows) {
		return ClassSession{}, ErrConcurrentAdministrationUpdate
	}
	return session, err
}

func listSessionRecordings(ctx context.Context, db database.DBTX, sessionIDs []ClassSessionID) (map[ClassSessionID][]SessionRecording, error) {
	result := make(map[ClassSessionID][]SessionRecording, len(sessionIDs))
	if len(sessionIDs) == 0 {
		return result, nil
	}
	values := make([]string, len(sessionIDs))
	for index, id := range sessionIDs {
		values[index], result[id] = string(id), []SessionRecording{}
	}
	rows, err := db.Query(ctx, `SELECT id::text,session_id::text,position,title,url,published_by_user_id::text,published_at FROM academy.class_session_recordings WHERE session_id = ANY($1::uuid[]) ORDER BY session_id,position`, values)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, sessionID, publisher string
		var recording SessionRecording
		if err := rows.Scan(&id, &sessionID, &recording.Position, &recording.Title, &recording.URL, &publisher, &recording.PublishedAt); err != nil {
			return nil, err
		}
		recording.ID, recording.SessionID, recording.PublishedByUserID = SessionRecordingID(id), ClassSessionID(sessionID), UserID(publisher)
		if err := recording.Validate(); err != nil {
			return nil, fmt.Errorf("decode session recording: %w", err)
		}
		result[recording.SessionID] = append(result[recording.SessionID], recording)
	}
	return result, rows.Err()
}

func revalidateSessionManager(ctx context.Context, tx database.Transaction, courseID CourseID, actorID UserID, at time.Time, required bool) error {
	if !required {
		return nil
	}
	active, err := hasActiveInstructorAssignment(ctx, tx, courseID, actorID, at)
	if err != nil {
		return err
	}
	if !active {
		return ErrClassSessionForbidden
	}
	return nil
}

func enqueueClassSessionEvent(ctx context.Context, tx database.Transaction, eventType, operation string, session ClassSession, actorID UserID, recordingID *SessionRecordingID) error {
	return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{
		Type: eventType, Subject: string(session.ID), OccurredAt: session.UpdatedAt,
		Payload: administrationEventPayload{Operation: operation, ActorID: actorID, CourseID: &session.CourseID, CurriculumVersionID: &session.CurriculumVersionID, CurriculumWeekID: &session.CurriculumWeekID, ClassSessionID: &session.ID, SessionRecordingID: recordingID, Status: string(session.Status(session.UpdatedAt))},
	})
}

func mapClassSessionWriteError(operation string, err error) error {
	if errors.Is(err, ErrClassSessionConflict) || errors.Is(err, ErrClassSessionForbidden) || errors.Is(err, ErrConcurrentAdministrationUpdate) || errors.Is(err, ErrInvalidModel) {
		return err
	}
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		if pgError.Code == "23503" && pgError.ConstraintName == "class_sessions_course_fk" {
			return fmt.Errorf("%s: %w", operation, ErrCourseNotFound)
		}
		if pgError.Code == "23505" || pgError.Code == "23514" || pgError.Code == "23503" {
			return fmt.Errorf("%s: %w", operation, ErrClassSessionConflict)
		}
		return sanitizedAcademyPostgreSQLError(operation, pgError)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func (store *PostgreSQLClassSessionStore) available() error {
	if store == nil || store.db == nil || store.administration == nil || store.curriculum == nil {
		return ErrAcademyRepositoryUnavailable
	}
	return nil
}
