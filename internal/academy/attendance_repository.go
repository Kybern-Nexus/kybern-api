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

const AcademyAttendanceRecordedEventType = "academy.attendance.recorded.v1"

const attendanceProjection = `
    id::text,
    session_id::text,
    enrollment_id::text,
    course_id::text,
    user_id::text,
    first_joined_at,
    last_joined_at,
    created_at,
    updated_at`

const qualifiedAttendanceProjection = `
    attendance.id::text,
    attendance.session_id::text,
    attendance.enrollment_id::text,
    attendance.course_id::text,
    attendance.user_id::text,
    attendance.first_joined_at,
    attendance.last_joined_at,
    attendance.created_at,
    attendance.updated_at`

const qualifiedAttendanceSessionProjection = `
    session.id::text,
    session.course_id::text,
    session.curriculum_version_id::text,
    session.curriculum_week_id::text,
    session.title,
    session.meeting_url,
    session.starts_at,
    session.ends_at,
    session.created_by_user_id::text,
    session.cancelled_at,
    session.cancellation_reason,
    session.created_at,
    session.updated_at`

type PostgreSQLAttendanceStore struct {
	db             AdministrationDatabase
	classSessions  *PostgreSQLClassSessionStore
	administration *PostgreSQLAdministrationStore
}

func NewPostgreSQLAttendanceStore(db AdministrationDatabase) *PostgreSQLAttendanceStore {
	return &PostgreSQLAttendanceStore{
		db: db, classSessions: NewPostgreSQLClassSessionStore(db),
		administration: NewPostgreSQLAdministrationStore(db),
	}
}

func NewPostgreSQLAttendanceService(db AdministrationDatabase, authorizer AdministrationAuthorizer) (*AttendanceService, error) {
	if db == nil {
		return nil, ErrAttendanceUnavailable
	}
	return NewAttendanceService(NewPostgreSQLAttendanceStore(db), authorizer, randomAcademyIDGenerator{}, utcAdministrationClock{})
}

func (store *PostgreSQLAttendanceStore) FindClassSession(ctx context.Context, id ClassSessionID) (ClassSession, []SessionRecording, error) {
	if err := store.available(); err != nil {
		return ClassSession{}, nil, err
	}
	return store.classSessions.FindClassSession(ctx, id)
}

func (store *PostgreSQLAttendanceStore) FindActiveInstructorAssignment(ctx context.Context, courseID CourseID, userID UserID, at time.Time) (CourseInstructorAssignment, error) {
	if err := store.available(); err != nil {
		return CourseInstructorAssignment{}, err
	}
	return store.administration.FindActiveInstructorAssignment(ctx, courseID, userID, at)
}

func (store *PostgreSQLAttendanceStore) FindAttendanceEnrollment(ctx context.Context, userID UserID, courseID CourseID) (Enrollment, error) {
	if err := store.available(); err != nil {
		return Enrollment{}, err
	}
	if err := validateUserID("user_id", userID); err != nil {
		return Enrollment{}, err
	}
	if err := validateCourseID(courseID); err != nil {
		return Enrollment{}, err
	}
	enrollment, err := scanEnrollment(store.db.QueryRow(ctx, `
		SELECT `+enrollmentProjection+`
		FROM academy.enrollments
		WHERE user_id = $1::uuid AND course_id = $2::uuid
		ORDER BY CASE status WHEN 'active' THEN 0 WHEN 'completed' THEN 1 ELSE 2 END,
		         updated_at DESC, id
		LIMIT 1`, userID, courseID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Enrollment{}, ErrEnrollmentNotFound
	}
	if err != nil {
		return Enrollment{}, mapApplicationEnrollmentReadError("find attendance enrollment", err)
	}
	return enrollment, nil
}

func (store *PostgreSQLAttendanceStore) RecordAttendanceJoin(ctx context.Context, sessionID ClassSessionID, enrollmentID EnrollmentID, recordID AttendanceRecordID, joinedAt time.Time) (ClassSession, AttendanceRecord, bool, error) {
	if err := store.available(); err != nil {
		return ClassSession{}, AttendanceRecord{}, false, err
	}
	if err := validateClassSessionID(sessionID); err != nil {
		return ClassSession{}, AttendanceRecord{}, false, err
	}
	if err := validateEnrollmentID(enrollmentID); err != nil {
		return ClassSession{}, AttendanceRecord{}, false, err
	}
	if err := validateAttendanceRecordID(recordID); err != nil {
		return ClassSession{}, AttendanceRecord{}, false, err
	}
	joinedAt = joinedAt.UTC()
	var session ClassSession
	var record AttendanceRecord
	recorded := false
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var err error
		session, err = scanClassSession(tx.QueryRow(ctx, `SELECT `+classSessionProjection+` FROM academy.class_sessions WHERE id=$1::uuid FOR SHARE`, sessionID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrClassSessionNotFound
		}
		if err != nil {
			return err
		}
		enrollment, err := scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentProjection+` FROM academy.enrollments WHERE id=$1::uuid FOR UPDATE`, enrollmentID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAttendanceForbidden
		}
		if err != nil {
			return err
		}
		if err := validateAttendanceJoin(session, enrollment, joinedAt); err != nil {
			return err
		}
		record, err = scanAttendanceRecord(tx.QueryRow(ctx, `SELECT `+attendanceProjection+` FROM academy.attendance_records WHERE session_id=$1::uuid AND enrollment_id=$2::uuid FOR UPDATE`, session.ID, enrollment.ID))
		if errors.Is(err, pgx.ErrNoRows) {
			record, err = NewAttendanceRecord(recordID, session, enrollment, joinedAt)
			if err != nil {
				return err
			}
			record, err = scanAttendanceRecord(tx.QueryRow(ctx, `
				INSERT INTO academy.attendance_records (
				    id, session_id, enrollment_id, course_id, user_id,
				    first_joined_at, last_joined_at, created_at, updated_at
				) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6,$6,$6,$6)
				RETURNING `+attendanceProjection,
				record.ID, record.SessionID, record.EnrollmentID, record.CourseID, record.UserID, joinedAt,
			))
			if err != nil {
				return err
			}
			recorded = true
			return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{
				Type: AcademyAttendanceRecordedEventType, Subject: string(record.ID), OccurredAt: record.FirstJoinedAt,
				Payload: administrationEventPayload{
					Operation: "attendance_recorded", ActorID: record.UserID,
					CourseID: &record.CourseID, ClassSessionID: &record.SessionID,
					AttendanceRecordID: &record.ID, EnrollmentID: &record.EnrollmentID,
					UserID: &record.UserID, Status: string(AttendanceEvidenceRecorded),
				},
			})
		}
		if err != nil {
			return err
		}
		if joinedAt.After(record.LastJoinedAt) {
			record, err = scanAttendanceRecord(tx.QueryRow(ctx, `
				UPDATE academy.attendance_records
				SET last_joined_at=$2, updated_at=$2
				WHERE id=$1::uuid
				RETURNING `+attendanceProjection, record.ID, joinedAt))
			return err
		}
		return nil
	})
	if err != nil {
		return ClassSession{}, AttendanceRecord{}, false, mapAttendanceWriteError("record attendance join", err)
	}
	return session, record, recorded, nil
}

func (store *PostgreSQLAttendanceStore) ListLearnerAttendance(ctx context.Context, enrollment Enrollment, at time.Time, limit, offset int) ([]AttendanceHistoryItem, int, error) {
	if err := store.available(); err != nil {
		return nil, 0, err
	}
	if err := enrollment.Validate(); err != nil {
		return nil, 0, err
	}
	if enrollment.ActivatedAt == nil {
		return nil, 0, ErrAttendanceForbidden
	}
	cutoff := at.UTC()
	if enrollment.CompletedAt != nil && enrollment.CompletedAt.Before(cutoff) {
		cutoff = enrollment.CompletedAt.UTC()
	}
	var total int
	if err := store.db.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM academy.class_sessions
		WHERE course_id=$1::uuid AND cancelled_at IS NULL
		  AND starts_at >= $2 AND starts_at <= $3`, enrollment.CourseID, enrollment.ActivatedAt, cutoff).Scan(&total); err != nil {
		return nil, 0, mapAcademyReadError("count learner attendance history", err)
	}
	rows, err := store.db.Query(ctx, `
		SELECT `+qualifiedAttendanceSessionProjection+`,
		       attendance.id::text, attendance.first_joined_at,
		       attendance.last_joined_at, attendance.created_at, attendance.updated_at
		FROM academy.class_sessions AS session
		LEFT JOIN academy.attendance_records AS attendance
		  ON attendance.session_id = session.id
		 AND attendance.enrollment_id = $4::uuid
		WHERE session.course_id=$1::uuid AND session.cancelled_at IS NULL
		  AND session.starts_at >= $2 AND session.starts_at <= $3
		ORDER BY session.starts_at DESC, session.id
		LIMIT $5 OFFSET $6`, enrollment.CourseID, enrollment.ActivatedAt, cutoff, enrollment.ID, limit, offset)
	if err != nil {
		return nil, 0, mapAcademyReadError("list learner attendance history", err)
	}
	defer rows.Close()
	items := make([]AttendanceHistoryItem, 0)
	for rows.Next() {
		var session ClassSession
		var sessionID, courseID, versionID, weekID, creator string
		var recordID *string
		var firstJoinedAt, lastJoinedAt, createdAt, updatedAt *time.Time
		if err := rows.Scan(
			&sessionID, &courseID, &versionID, &weekID, &session.Title, &session.MeetingURL,
			&session.StartsAt, &session.EndsAt, &creator, &session.CancelledAt,
			&session.CancellationReason, &session.CreatedAt, &session.UpdatedAt,
			&recordID, &firstJoinedAt, &lastJoinedAt, &createdAt, &updatedAt,
		); err != nil {
			return nil, 0, err
		}
		session.ID, session.CourseID = ClassSessionID(sessionID), CourseID(courseID)
		session.CurriculumVersionID, session.CurriculumWeekID = CurriculumVersionID(versionID), CurriculumWeekID(weekID)
		session.CreatedByUserID = UserID(creator)
		if err := session.Validate(); err != nil {
			return nil, 0, fmt.Errorf("decode attendance history session: %w", err)
		}
		item := AttendanceHistoryItem{Session: session, Status: session.Status(at), Evidence: AttendanceEvidenceUnrecorded}
		if recordID != nil {
			record := AttendanceRecord{
				ID: AttendanceRecordID(*recordID), SessionID: session.ID,
				EnrollmentID: enrollment.ID, CourseID: enrollment.CourseID, UserID: enrollment.UserID,
				FirstJoinedAt: *firstJoinedAt, LastJoinedAt: *lastJoinedAt,
				CreatedAt: *createdAt, UpdatedAt: *updatedAt,
			}
			if err := record.Validate(); err != nil {
				return nil, 0, fmt.Errorf("decode learner attendance: %w", err)
			}
			item.Evidence, item.Record = AttendanceEvidenceRecorded, &record
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (store *PostgreSQLAttendanceStore) ListSessionAttendance(ctx context.Context, sessionID ClassSessionID, limit, offset int) ([]AttendanceEntry, int, error) {
	if err := store.available(); err != nil {
		return nil, 0, err
	}
	if err := validateClassSessionID(sessionID); err != nil {
		return nil, 0, err
	}
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.attendance_records WHERE session_id=$1::uuid`, sessionID).Scan(&total); err != nil {
		return nil, 0, mapAcademyReadError("count session attendance", err)
	}
	rows, err := store.db.Query(ctx, `
		SELECT `+qualifiedAttendanceProjection+`, COALESCE(profile.first_name,''), COALESCE(profile.last_name,'')
		FROM academy.attendance_records AS attendance
		JOIN academy.enrollments AS enrollment ON enrollment.id = attendance.enrollment_id
		LEFT JOIN academy.application_profiles AS profile ON profile.application_id = enrollment.application_id
		WHERE attendance.session_id=$1::uuid
		ORDER BY attendance.first_joined_at, attendance.id
		LIMIT $2 OFFSET $3`, sessionID, limit, offset)
	if err != nil {
		return nil, 0, mapAcademyReadError("list session attendance", err)
	}
	defer rows.Close()
	entries := make([]AttendanceEntry, 0)
	for rows.Next() {
		var id, rowSessionID, enrollmentID, courseID, userID string
		var entry AttendanceEntry
		if err := rows.Scan(
			&id, &rowSessionID, &enrollmentID, &courseID, &userID,
			&entry.Record.FirstJoinedAt, &entry.Record.LastJoinedAt,
			&entry.Record.CreatedAt, &entry.Record.UpdatedAt,
			&entry.FirstName, &entry.LastName,
		); err != nil {
			return nil, 0, err
		}
		entry.Record.ID, entry.Record.SessionID = AttendanceRecordID(id), ClassSessionID(rowSessionID)
		entry.Record.EnrollmentID, entry.Record.CourseID = EnrollmentID(enrollmentID), CourseID(courseID)
		entry.Record.UserID = UserID(userID)
		if err := entry.Record.Validate(); err != nil {
			return nil, 0, fmt.Errorf("decode session attendance: %w", err)
		}
		entries = append(entries, entry)
	}
	return entries, total, rows.Err()
}

func scanAttendanceRecord(row pgx.Row) (AttendanceRecord, error) {
	var id, sessionID, enrollmentID, courseID, userID string
	var record AttendanceRecord
	if err := row.Scan(
		&id, &sessionID, &enrollmentID, &courseID, &userID,
		&record.FirstJoinedAt, &record.LastJoinedAt, &record.CreatedAt, &record.UpdatedAt,
	); err != nil {
		return AttendanceRecord{}, err
	}
	record.ID, record.SessionID = AttendanceRecordID(id), ClassSessionID(sessionID)
	record.EnrollmentID, record.CourseID = EnrollmentID(enrollmentID), CourseID(courseID)
	record.UserID = UserID(userID)
	if err := record.Validate(); err != nil {
		return AttendanceRecord{}, fmt.Errorf("decode attendance record: %w", err)
	}
	return record, nil
}

func mapAttendanceWriteError(operation string, err error) error {
	if errors.Is(err, ErrAttendanceForbidden) || errors.Is(err, ErrAttendanceConflict) || errors.Is(err, ErrClassSessionNotFound) || errors.Is(err, ErrEnrollmentNotFound) || errors.Is(err, ErrInvalidModel) {
		return err
	}
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		if pgError.Code == "23505" || pgError.Code == "23514" || pgError.Code == "23503" {
			return fmt.Errorf("%s: %w", operation, ErrAttendanceConflict)
		}
		return sanitizedAcademyPostgreSQLError(operation, pgError)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func (store *PostgreSQLAttendanceStore) available() error {
	if store == nil || store.db == nil || store.classSessions == nil || store.administration == nil {
		return ErrAcademyRepositoryUnavailable
	}
	return nil
}
