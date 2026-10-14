package academy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	AcademyApplicationStartedEventType           = "academy.application.started.v1"
	AcademyApplicationSubmittedEventType         = "academy.application.submitted.v1"
	AcademyApplicationStatusChangedEventType     = "academy.application.status_changed.v1"
	AcademySeatReservationHeldEventType          = "academy.seat_reservation.held.v1"
	AcademySeatReservationStatusChangedEventType = "academy.seat_reservation.status_changed.v1"
	AcademyEnrollmentCreatedEventType            = "academy.enrollment.created.v1"
	AcademyEnrollmentActivatedEventType          = "academy.enrollment.activated.v1"
	AcademyEnrollmentStatusChangedEventType      = "academy.enrollment.status_changed.v1"
)

var (
	ErrApplicationNotFound                   = errors.New("academy application not found")
	ErrEnrollmentNotFound                    = errors.New("academy enrollment not found")
	ErrSeatReservationNotFound               = errors.New("academy seat reservation not found")
	ErrApplicationAlreadyExists              = errors.New("academy application already exists")
	ErrEnrollmentAlreadyExists               = errors.New("academy enrollment already exists")
	ErrConcurrentApplicationEnrollmentUpdate = errors.New("academy application or enrollment changed or no longer exists")
	ErrCohortCapacityReached                 = errors.New("academy cohort enrollment capacity has been reached")
	ErrApplicationEnrollmentConflict         = errors.New("academy application or enrollment conflicts with current state")
)

const applicationProjection = `
    id::text,
    cohort_id::text,
    course_id::text,
    applicant_user_id::text,
    payment_plan,
    status,
    started_at,
    submitted_at,
    abandoned_at,
    payment_confirmed_at,
    expired_at,
    withdrawn_at,
    created_at,
    updated_at`

const qualifiedApplicationProjection = `
    application.id::text,
    application.cohort_id::text,
    application.course_id::text,
    application.applicant_user_id::text,
    application.payment_plan,
    application.status,
    application.started_at,
    application.submitted_at,
    application.abandoned_at,
    application.payment_confirmed_at,
    application.expired_at,
    application.withdrawn_at,
    application.created_at,
    application.updated_at`

const applicationProfileProjection = `
    id::text,
    application_id::text,
    first_name,
    last_name,
    phone,
    current_role_name,
    learning_goal,
    experience_level,
    has_laptop,
    created_at,
    updated_at`

const seatReservationProjection = `
    id::text,
    application_id::text,
    cohort_id::text,
    course_id::text,
    user_id::text,
    status,
    reserved_at,
    expires_at,
    confirmed_at,
    expired_at,
    released_at,
    billing_event_id::text,
    created_at,
    updated_at`

const enrollmentProjection = `
    id::text,
    application_id::text,
    cohort_id::text,
    course_id::text,
    user_id::text,
    payment_lock_id::text,
    status,
    status_changed_at,
    activated_at,
    suspended_at,
    suspension_reason,
    completed_at,
    cancelled_at,
    cancellation_reason,
    disqualified_at,
    disqualification_reason,
    created_at,
    updated_at`

type PostgreSQLApplicationEnrollmentStore struct {
	db AdministrationDatabase
}

func NewPostgreSQLApplicationEnrollmentStore(
	db AdministrationDatabase,
) *PostgreSQLApplicationEnrollmentStore {
	return &PostgreSQLApplicationEnrollmentStore{db: db}
}

func NewPostgreSQLApplicationEnrollmentService(
	db AdministrationDatabase,
	identity ApplicationEnrollmentIdentity,
) (*ApplicationEnrollmentService, error) {
	if db == nil {
		return nil, ErrApplicationEnrollmentUnavailable
	}
	return NewApplicationEnrollmentService(
		NewPostgreSQLApplicationEnrollmentStore(db),
		identity,
		randomAcademyIDGenerator{},
		utcAdministrationClock{},
	)
}

func (store *PostgreSQLApplicationEnrollmentStore) FindCohort(
	ctx context.Context,
	id CohortID,
) (Cohort, error) {
	if err := store.available(); err != nil {
		return Cohort{}, err
	}
	if err := validateCohortID(id); err != nil {
		return Cohort{}, err
	}
	cohort, err := scanCohort(store.db.QueryRow(ctx, `
		SELECT `+cohortProjection+`
		FROM academy.cohorts
		WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Cohort{}, ErrCohortNotFound
	}
	if err != nil {
		return Cohort{}, mapApplicationEnrollmentReadError("find academy cohort", err)
	}
	return cohort, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) FindCourse(
	ctx context.Context,
	id CourseID,
) (Course, error) {
	if err := store.available(); err != nil {
		return Course{}, err
	}
	if err := validateCourseID(id); err != nil {
		return Course{}, err
	}
	course, err := scanCourse(store.db.QueryRow(ctx, `
		SELECT `+courseProjection+`
		FROM academy.courses
		WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Course{}, ErrCourseNotFound
	}
	if err != nil {
		return Course{}, mapApplicationEnrollmentReadError("find academy course", err)
	}
	return course, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) CreateApplicationDraft(
	ctx context.Context,
	draft ApplicationDraft,
	expectedCohortUpdatedAt time.Time,
	expectedCourseUpdatedAt time.Time,
) (ApplicationDraft, error) {
	if err := store.available(); err != nil {
		return ApplicationDraft{}, err
	}
	if err := draft.Application.Validate(); err != nil {
		return ApplicationDraft{}, err
	}
	if draft.Application.Status != ApplicationStatusDraft || draft.Application.SubmittedAt != nil {
		return ApplicationDraft{}, ErrApplicationEnrollmentConflict
	}
	if err := draft.Profile.Validate(); err != nil {
		return ApplicationDraft{}, err
	}
	if draft.Profile.ApplicationID != draft.Application.ID {
		return ApplicationDraft{}, ErrApplicationEnrollmentConflict
	}
	if expectedCohortUpdatedAt.IsZero() || expectedCourseUpdatedAt.IsZero() {
		return ApplicationDraft{}, invalidField("expected_updated_at", "is required")
	}
	var stored ApplicationDraft
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var lockedCohortID string
		lockErr := tx.QueryRow(ctx, `
			SELECT id::text
			FROM academy.cohorts
			WHERE id = $1::uuid AND updated_at = $2
			  AND status = 'accepting_applications'
			  AND $3 >= applications_open_at AND $3 < applications_close_at
			FOR SHARE`, draft.Application.CohortID, expectedCohortUpdatedAt, draft.Application.StartedAt,
		).Scan(&lockedCohortID)
		if errors.Is(lockErr, pgx.ErrNoRows) {
			return ErrConcurrentApplicationEnrollmentUpdate
		}
		if lockErr != nil {
			return lockErr
		}
		var lockedCourseID string
		lockErr = tx.QueryRow(ctx, `
			SELECT id::text FROM academy.courses
			WHERE id = $1::uuid AND cohort_id = $2::uuid AND updated_at = $3 AND status = 'published' AND applications_open
			FOR SHARE`, draft.Application.CourseID, draft.Application.CohortID, expectedCourseUpdatedAt,
		).Scan(&lockedCourseID)
		if errors.Is(lockErr, pgx.ErrNoRows) {
			return ErrConcurrentApplicationEnrollmentUpdate
		}
		if lockErr != nil {
			return lockErr
		}
		var insertErr error
		stored.Application, insertErr = scanApplication(tx.QueryRow(ctx, `
			INSERT INTO academy.applications (
			    id, cohort_id, course_id, applicant_user_id, payment_plan, status, started_at,
			    submitted_at, abandoned_at, payment_confirmed_at, expired_at, withdrawn_at, created_at, updated_at
			) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
			RETURNING `+applicationProjection,
			draft.Application.ID, draft.Application.CohortID, draft.Application.CourseID,
			draft.Application.ApplicantUserID, draft.Application.PaymentPlan, draft.Application.Status, draft.Application.StartedAt,
			draft.Application.SubmittedAt, draft.Application.AbandonedAt, draft.Application.PaymentConfirmedAt, draft.Application.ExpiredAt,
			draft.Application.WithdrawnAt, draft.Application.CreatedAt, draft.Application.UpdatedAt,
		))
		if insertErr != nil {
			return insertErr
		}
		stored.Profile, insertErr = insertApplicationProfileRow(ctx, tx, draft.Profile)
		if insertErr != nil {
			return insertErr
		}
		return enqueueApplicationEnrollmentEvent(ctx, tx, applicationEnrollmentEvent{
			Type: AcademyApplicationStartedEventType, Subject: string(stored.Application.ID), OccurredAt: stored.Application.StartedAt,
			Payload: applicationEnrollmentEventPayload{
				Operation: "application_started", ActorID: &stored.Application.ApplicantUserID,
				ApplicationID: &stored.Application.ID, CohortID: &stored.Application.CohortID,
				CourseID: &stored.Application.CourseID, UserID: &stored.Application.ApplicantUserID,
				Status: stored.Application.Status.String(),
			},
		})
	})
	if err != nil {
		return ApplicationDraft{}, mapApplicationEnrollmentWriteError("create academy application draft", err)
	}
	return stored, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) SubmitApplicationForPayment(
	ctx context.Context,
	submission ApplicationSubmission,
	expectedApplicationUpdatedAt time.Time,
	expectedCohortUpdatedAt time.Time,
	expectedCourseUpdatedAt time.Time,
) (ApplicationSubmission, error) {
	if err := store.available(); err != nil {
		return ApplicationSubmission{}, err
	}
	application := submission.Application
	if err := application.Validate(); err != nil {
		return ApplicationSubmission{}, err
	}
	if application.Status != ApplicationStatusPaymentPending || application.SubmittedAt == nil {
		return ApplicationSubmission{}, ErrApplicationEnrollmentConflict
	}
	submittedAt := *application.SubmittedAt
	if err := submission.Profile.ValidateComplete(); err != nil {
		return ApplicationSubmission{}, err
	}
	if err := submission.Reservation.Validate(); err != nil {
		return ApplicationSubmission{}, err
	}
	if submission.Profile.ApplicationID != application.ID || submission.Reservation.ApplicationID != application.ID ||
		submission.Reservation.CohortID != application.CohortID || submission.Reservation.CourseID != application.CourseID ||
		submission.Reservation.UserID != application.ApplicantUserID {
		return ApplicationSubmission{}, ErrApplicationEnrollmentConflict
	}
	if expectedApplicationUpdatedAt.IsZero() || expectedCohortUpdatedAt.IsZero() || expectedCourseUpdatedAt.IsZero() {
		return ApplicationSubmission{}, invalidField("expected_updated_at", "is required")
	}
	var stored ApplicationSubmission
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var lockedCohortID string
		var capacity int
		lockErr := tx.QueryRow(ctx, `
			SELECT id::text, capacity
			FROM academy.cohorts
			WHERE id = $1::uuid
			  AND updated_at = $2
			  AND status = 'accepting_applications'
			  AND $3 >= applications_open_at
			  AND $3 < applications_close_at
			FOR UPDATE`,
			application.CohortID, expectedCohortUpdatedAt, submittedAt,
		).Scan(&lockedCohortID, &capacity)
		if errors.Is(lockErr, pgx.ErrNoRows) {
			return ErrConcurrentApplicationEnrollmentUpdate
		}
		if lockErr != nil {
			return lockErr
		}
		var occupied int
		if countErr := tx.QueryRow(ctx, `
			SELECT
			    (SELECT COUNT(*) FROM academy.enrollments
			     WHERE cohort_id = $1::uuid AND status <> 'cancelled') +
			    (SELECT COUNT(*) FROM academy.seat_reservations
			     WHERE cohort_id = $1::uuid AND status = 'held' AND expires_at > $2)`,
			application.CohortID, submittedAt,
		).Scan(&occupied); countErr != nil {
			return countErr
		}
		if occupied >= capacity {
			return ErrCohortCapacityReached
		}
		var lockedCourseID string
		lockErr = tx.QueryRow(ctx, `
			SELECT id::text
			FROM academy.courses
			WHERE id = $1::uuid
			  AND cohort_id = $2::uuid
			  AND updated_at = $3
			  AND status = 'published' AND applications_open
			FOR SHARE`,
			application.CourseID, application.CohortID, expectedCourseUpdatedAt,
		).Scan(&lockedCourseID)
		if errors.Is(lockErr, pgx.ErrNoRows) {
			return ErrConcurrentApplicationEnrollmentUpdate
		}
		if lockErr != nil {
			return lockErr
		}
		var insertErr error
		stored.Application, insertErr = updateApplicationRow(ctx, tx, application, expectedApplicationUpdatedAt)
		if insertErr != nil {
			return insertErr
		}
		stored.Profile = submission.Profile
		stored.Reservation, insertErr = insertSeatReservationRow(ctx, tx, submission.Reservation)
		if insertErr != nil {
			return insertErr
		}
		if eventErr := enqueueApplicationEnrollmentEvent(ctx, tx, applicationEnrollmentEvent{
			Type:    AcademyApplicationSubmittedEventType,
			Subject: string(stored.Application.ID), OccurredAt: *stored.Application.SubmittedAt,
			Payload: applicationEnrollmentEventPayload{
				Operation: "application_submitted", ActorID: &stored.Application.ApplicantUserID,
				ApplicationID: &stored.Application.ID, SeatReservationID: &stored.Reservation.ID,
				CohortID: &stored.Application.CohortID, CourseID: &stored.Application.CourseID,
				UserID: &stored.Application.ApplicantUserID, Status: stored.Application.Status.String(),
			},
		}); eventErr != nil {
			return eventErr
		}
		return enqueueSeatReservationEvent(ctx, tx, stored.Reservation, "seat_reservation_held")
	})
	if err != nil {
		return ApplicationSubmission{}, mapApplicationEnrollmentWriteError("submit academy application for payment", err)
	}
	return stored, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) FindApplication(
	ctx context.Context,
	id ApplicationID,
) (Application, error) {
	if err := store.available(); err != nil {
		return Application{}, err
	}
	if err := validateApplicationID(id); err != nil {
		return Application{}, err
	}
	application, err := scanApplication(store.db.QueryRow(ctx, `
		SELECT `+applicationProjection+`
		FROM academy.applications
		WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Application{}, ErrApplicationNotFound
	}
	if err != nil {
		return Application{}, mapApplicationEnrollmentReadError("find academy application", err)
	}
	return application, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) FindApplicationByApplicantAndCourse(
	ctx context.Context,
	applicantID UserID,
	courseID CourseID,
) (Application, error) {
	if err := store.available(); err != nil {
		return Application{}, err
	}
	if err := validateUserID("applicant_user_id", applicantID); err != nil {
		return Application{}, err
	}
	if err := validateCourseID(courseID); err != nil {
		return Application{}, err
	}
	application, err := scanApplication(store.db.QueryRow(ctx, `
		SELECT `+applicationProjection+`
		FROM academy.applications
		WHERE applicant_user_id = $1::uuid AND course_id = $2::uuid`, applicantID, courseID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Application{}, ErrApplicationNotFound
	}
	if err != nil {
		return Application{}, mapApplicationEnrollmentReadError("find academy application by applicant and course", err)
	}
	return application, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) FindApplicationProfile(
	ctx context.Context,
	applicationID ApplicationID,
) (ApplicationProfile, error) {
	if err := store.available(); err != nil {
		return ApplicationProfile{}, err
	}
	if err := validateApplicationID(applicationID); err != nil {
		return ApplicationProfile{}, err
	}
	profile, err := scanApplicationProfile(store.db.QueryRow(ctx, `
		SELECT `+applicationProfileProjection+`
		FROM academy.application_profiles
		WHERE application_id = $1::uuid`, applicationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return ApplicationProfile{}, ErrApplicationNotFound
	}
	if err != nil {
		return ApplicationProfile{}, mapApplicationEnrollmentReadError("find academy application profile", err)
	}
	return profile, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) UpdateApplicationDraft(
	ctx context.Context,
	application Application,
	profile ApplicationProfile,
	expectedApplicationUpdatedAt time.Time,
	expectedProfileUpdatedAt time.Time,
) (ApplicationDraft, error) {
	return store.updateApplicationDraft(
		ctx, application, profile, expectedApplicationUpdatedAt, expectedProfileUpdatedAt, nil,
	)
}

func (store *PostgreSQLApplicationEnrollmentStore) RestartApplicationDraft(
	ctx context.Context,
	application Application,
	profile ApplicationProfile,
	expectedApplicationUpdatedAt time.Time,
	expectedProfileUpdatedAt time.Time,
	actorID UserID,
) (ApplicationDraft, error) {
	if err := validateUserID("actor_id", actorID); err != nil {
		return ApplicationDraft{}, err
	}
	return store.updateApplicationDraft(
		ctx, application, profile, expectedApplicationUpdatedAt, expectedProfileUpdatedAt, &actorID,
	)
}

func (store *PostgreSQLApplicationEnrollmentStore) updateApplicationDraft(
	ctx context.Context,
	application Application,
	profile ApplicationProfile,
	expectedApplicationUpdatedAt time.Time,
	expectedProfileUpdatedAt time.Time,
	restartActorID *UserID,
) (ApplicationDraft, error) {
	if err := store.available(); err != nil {
		return ApplicationDraft{}, err
	}
	if err := application.Validate(); err != nil {
		return ApplicationDraft{}, err
	}
	if err := profile.Validate(); err != nil {
		return ApplicationDraft{}, err
	}
	if application.Status != ApplicationStatusDraft || profile.ApplicationID != application.ID {
		return ApplicationDraft{}, ErrApplicationEnrollmentConflict
	}
	if err := validateAdministrationUpdate(application.UpdatedAt, expectedApplicationUpdatedAt); err != nil {
		return ApplicationDraft{}, err
	}
	if err := validateAdministrationUpdate(profile.UpdatedAt, expectedProfileUpdatedAt); err != nil {
		return ApplicationDraft{}, err
	}
	var stored ApplicationDraft
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var updateErr error
		stored.Application, updateErr = updateApplicationRow(ctx, tx, application, expectedApplicationUpdatedAt)
		if updateErr != nil {
			return updateErr
		}
		stored.Profile, updateErr = scanApplicationProfile(tx.QueryRow(ctx, `
			UPDATE academy.application_profiles
			SET first_name = $2, last_name = $3, phone = $4,
			    current_role_name = $5, learning_goal = $6,
			    experience_level = $7, has_laptop = $8, updated_at = $9
			WHERE application_id = $1::uuid AND id = $10::uuid
			  AND created_at = $11 AND updated_at = $12
			RETURNING `+applicationProfileProjection,
			profile.ApplicationID, profile.FirstName, profile.LastName, profile.Phone,
			profile.CurrentRole, profile.LearningGoal, profile.ExperienceLevel,
			profile.HasLaptop, profile.UpdatedAt, profile.ID, profile.CreatedAt, expectedProfileUpdatedAt,
		))
		if errors.Is(updateErr, pgx.ErrNoRows) {
			return ErrConcurrentApplicationEnrollmentUpdate
		}
		if updateErr != nil {
			return updateErr
		}
		if restartActorID != nil {
			return enqueueApplicationStatusChanged(ctx, tx, stored.Application, restartActorID)
		}
		return nil
	})
	if err != nil {
		return ApplicationDraft{}, mapApplicationEnrollmentWriteError("update academy application draft", err)
	}
	return stored, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) ListApplicationsByApplicant(
	ctx context.Context,
	applicantID UserID,
	limit int,
) ([]Application, error) {
	if err := validateUserID("applicant_user_id", applicantID); err != nil {
		return nil, err
	}
	return store.listApplications(ctx, "applicant_user_id", applicantID, limit)
}

func (store *PostgreSQLApplicationEnrollmentStore) ListApplicationsByCourse(
	ctx context.Context,
	courseID CourseID,
	limit int,
) ([]Application, error) {
	if err := validateCourseID(courseID); err != nil {
		return nil, err
	}
	return store.listApplications(ctx, "course_id", courseID, limit)
}

func (store *PostgreSQLApplicationEnrollmentStore) listApplications(
	ctx context.Context,
	column string,
	value any,
	limit int,
) ([]Application, error) {
	if err := store.available(); err != nil {
		return nil, err
	}
	if err := validateAdministrationListLimit(limit); err != nil {
		return nil, err
	}
	query := `SELECT ` + applicationProjection + `
		FROM academy.applications
		WHERE ` + column + ` = $1::uuid
		ORDER BY started_at, id
		LIMIT $2`
	rows, err := store.db.Query(ctx, query, value, limit)
	if err != nil {
		return nil, mapApplicationEnrollmentReadError("list academy applications", err)
	}
	defer rows.Close()
	applications := make([]Application, 0)
	for rows.Next() {
		application, scanErr := scanApplication(rows)
		if scanErr != nil {
			return nil, mapApplicationEnrollmentReadError("decode academy application", scanErr)
		}
		applications = append(applications, application)
	}
	if err := rows.Err(); err != nil {
		return nil, mapApplicationEnrollmentReadError("iterate academy applications", err)
	}
	return applications, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) FindSeatReservationByApplication(
	ctx context.Context,
	applicationID ApplicationID,
) (SeatReservation, error) {
	if err := store.available(); err != nil {
		return SeatReservation{}, err
	}
	if err := validateApplicationID(applicationID); err != nil {
		return SeatReservation{}, err
	}
	reservation, err := scanSeatReservation(store.db.QueryRow(ctx, `
		SELECT `+seatReservationProjection+`
		FROM academy.seat_reservations
		WHERE application_id = $1::uuid
		ORDER BY reserved_at DESC, id DESC
		LIMIT 1`, applicationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return SeatReservation{}, ErrSeatReservationNotFound
	}
	if err != nil {
		return SeatReservation{}, mapApplicationEnrollmentReadError("find academy seat reservation", err)
	}
	return reservation, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) WithdrawApplication(
	ctx context.Context,
	application Application,
	reservation SeatReservation,
	expectedApplicationUpdatedAt time.Time,
	expectedReservationUpdatedAt time.Time,
	actorID UserID,
) (Application, SeatReservation, error) {
	if err := store.available(); err != nil {
		return Application{}, SeatReservation{}, err
	}
	if err := validateApplicationReservationMutation(application, reservation, expectedApplicationUpdatedAt, expectedReservationUpdatedAt); err != nil {
		return Application{}, SeatReservation{}, err
	}
	if application.Status != ApplicationStatusWithdrawn || reservation.Status != SeatReservationStatusReleased {
		return Application{}, SeatReservation{}, ErrApplicationEnrollmentConflict
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return Application{}, SeatReservation{}, err
	}
	var storedApplication Application
	var storedReservation SeatReservation
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var err error
		storedApplication, err = updateApplicationRow(ctx, tx, application, expectedApplicationUpdatedAt)
		if err != nil {
			return err
		}
		storedReservation, err = updateSeatReservationRow(ctx, tx, reservation, expectedReservationUpdatedAt)
		if err != nil {
			return err
		}
		if err = enqueueApplicationStatusChanged(ctx, tx, storedApplication, &actorID); err != nil {
			return err
		}
		return enqueueSeatReservationEvent(ctx, tx, storedReservation, "seat_reservation_released")
	})
	if err != nil {
		return Application{}, SeatReservation{}, mapApplicationEnrollmentWriteError("withdraw academy application", err)
	}
	return storedApplication, storedReservation, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) RenewApplication(
	ctx context.Context,
	application Application,
	expiredReservation SeatReservation,
	newReservation SeatReservation,
	expectedApplicationUpdatedAt time.Time,
	actorID UserID,
) (Application, SeatReservation, error) {
	if err := store.available(); err != nil {
		return Application{}, SeatReservation{}, err
	}
	if err := application.Validate(); err != nil {
		return Application{}, SeatReservation{}, err
	}
	if err := expiredReservation.Validate(); err != nil {
		return Application{}, SeatReservation{}, err
	}
	if err := newReservation.Validate(); err != nil {
		return Application{}, SeatReservation{}, err
	}
	if err := validateAdministrationUpdate(application.UpdatedAt, expectedApplicationUpdatedAt); err != nil {
		return Application{}, SeatReservation{}, err
	}
	if application.Status != ApplicationStatusPaymentPending || expiredReservation.Status != SeatReservationStatusExpired ||
		newReservation.ApplicationID != application.ID || newReservation.Status != SeatReservationStatusHeld ||
		expiredReservation.ApplicationID != application.ID ||
		expiredReservation.CohortID != application.CohortID || expiredReservation.CourseID != application.CourseID ||
		expiredReservation.UserID != application.ApplicantUserID ||
		newReservation.CohortID != application.CohortID || newReservation.CourseID != application.CourseID ||
		newReservation.UserID != application.ApplicantUserID {
		return Application{}, SeatReservation{}, ErrApplicationEnrollmentConflict
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return Application{}, SeatReservation{}, err
	}
	var storedApplication Application
	var storedReservation SeatReservation
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var capacity int
		var cohortStatus string
		if err := tx.QueryRow(ctx, `
			SELECT capacity, status
			FROM academy.cohorts
			WHERE id = $1::uuid
			  AND $2 >= applications_open_at AND $2 < applications_close_at
			FOR UPDATE`, application.CohortID, newReservation.ReservedAt).Scan(&capacity, &cohortStatus); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrApplicationEnrollmentConflict
			}
			return err
		}
		if cohortStatus != string(CohortStatusAcceptingApplications) {
			return ErrApplicationEnrollmentConflict
		}
		var coursePublished bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM academy.courses
			WHERE id = $1::uuid AND cohort_id = $2::uuid AND status = 'published' AND applications_open
		)`, application.CourseID, application.CohortID).Scan(&coursePublished); err != nil {
			return err
		}
		if !coursePublished {
			return ErrApplicationEnrollmentConflict
		}
		var occupied int
		if err := tx.QueryRow(ctx, `
			SELECT
			 (SELECT COUNT(*) FROM academy.enrollments WHERE cohort_id = $1::uuid AND status <> 'cancelled') +
			 (SELECT COUNT(*) FROM academy.seat_reservations WHERE cohort_id = $1::uuid AND status = 'held' AND expires_at > $2 AND id <> $3::uuid)`,
			application.CohortID, newReservation.ReservedAt, expiredReservation.ID,
		).Scan(&occupied); err != nil {
			return err
		}
		if occupied >= capacity {
			return ErrCohortCapacityReached
		}
		var err error
		storedApplication, err = updateApplicationRow(ctx, tx, application, expectedApplicationUpdatedAt)
		if err != nil {
			return err
		}
		storedReservation, err = insertSeatReservationRow(ctx, tx, newReservation)
		if err != nil {
			return err
		}
		if err = enqueueApplicationStatusChanged(ctx, tx, storedApplication, &actorID); err != nil {
			return err
		}
		return enqueueSeatReservationEvent(ctx, tx, storedReservation, "seat_reservation_held")
	})
	if err != nil {
		return Application{}, SeatReservation{}, mapApplicationEnrollmentWriteError("renew academy application", err)
	}
	return storedApplication, storedReservation, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) ExpireApplication(
	ctx context.Context,
	application Application,
	reservation SeatReservation,
	expectedApplicationUpdatedAt time.Time,
	expectedReservationUpdatedAt time.Time,
) (Application, SeatReservation, error) {
	if err := store.available(); err != nil {
		return Application{}, SeatReservation{}, err
	}
	if err := validateApplicationReservationMutation(application, reservation, expectedApplicationUpdatedAt, expectedReservationUpdatedAt); err != nil {
		return Application{}, SeatReservation{}, err
	}
	if application.Status != ApplicationStatusExpired || reservation.Status != SeatReservationStatusExpired {
		return Application{}, SeatReservation{}, ErrApplicationEnrollmentConflict
	}
	var storedApplication Application
	var storedReservation SeatReservation
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var err error
		storedApplication, err = updateApplicationRow(ctx, tx, application, expectedApplicationUpdatedAt)
		if err != nil {
			return err
		}
		storedReservation, err = updateSeatReservationRow(ctx, tx, reservation, expectedReservationUpdatedAt)
		if err != nil {
			return err
		}
		if err = enqueueApplicationStatusChanged(ctx, tx, storedApplication, nil); err != nil {
			return err
		}
		return enqueueSeatReservationEvent(ctx, tx, storedReservation, "seat_reservation_expired")
	})
	if err != nil {
		return Application{}, SeatReservation{}, mapApplicationEnrollmentWriteError("expire academy application", err)
	}
	return storedApplication, storedReservation, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) ConfirmApplicationPayment(
	ctx context.Context,
	application Application,
	reservation SeatReservation,
	enrollment Enrollment,
	expectedApplicationUpdatedAt time.Time,
	expectedReservationUpdatedAt time.Time,
) (Application, SeatReservation, Enrollment, error) {
	if err := store.available(); err != nil {
		return Application{}, SeatReservation{}, Enrollment{}, err
	}
	if err := validateApplicationReservationMutation(application, reservation, expectedApplicationUpdatedAt, expectedReservationUpdatedAt); err != nil {
		return Application{}, SeatReservation{}, Enrollment{}, err
	}
	if err := enrollment.Validate(); err != nil {
		return Application{}, SeatReservation{}, Enrollment{}, err
	}
	if application.Status != ApplicationStatusSeatConfirmed || reservation.Status != SeatReservationStatusConfirmed ||
		reservation.BillingEventID == nil || enrollment.ApplicationID != application.ID ||
		enrollment.CohortID != application.CohortID || enrollment.CourseID != application.CourseID ||
		enrollment.UserID != application.ApplicantUserID {
		return Application{}, SeatReservation{}, Enrollment{}, ErrApplicationEnrollmentConflict
	}
	var storedApplication Application
	var storedReservation SeatReservation
	var storedEnrollment Enrollment
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var err error
		storedApplication, err = updateApplicationRow(ctx, tx, application, expectedApplicationUpdatedAt)
		if err != nil {
			return err
		}
		storedReservation, err = updateSeatReservationRow(ctx, tx, reservation, expectedReservationUpdatedAt)
		if err != nil {
			return err
		}
		storedEnrollment, err = insertEnrollmentRow(ctx, tx, enrollment)
		if err != nil {
			return err
		}
		if err = enqueueApplicationStatusChanged(ctx, tx, storedApplication, nil); err != nil {
			return err
		}
		if err = enqueueSeatReservationEvent(ctx, tx, storedReservation, "seat_reservation_confirmed"); err != nil {
			return err
		}
		return enqueueApplicationEnrollmentEvent(ctx, tx, applicationEnrollmentEvent{
			Type: AcademyEnrollmentCreatedEventType, Subject: string(storedEnrollment.ID), OccurredAt: storedEnrollment.CreatedAt,
			Payload: applicationEnrollmentEventPayload{
				Operation: "enrollment_created", ApplicationID: &storedApplication.ID,
				SeatReservationID: &storedReservation.ID, EnrollmentID: &storedEnrollment.ID,
				CohortID: &storedEnrollment.CohortID, CourseID: &storedEnrollment.CourseID,
				UserID: &storedEnrollment.UserID, BillingEventID: storedReservation.BillingEventID,
				Status: storedEnrollment.Status.String(),
			},
		})
	})
	if err != nil {
		return Application{}, SeatReservation{}, Enrollment{}, mapApplicationEnrollmentWriteError("confirm academy application payment", err)
	}
	return storedApplication, storedReservation, storedEnrollment, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) FindEnrollment(
	ctx context.Context,
	id EnrollmentID,
) (Enrollment, error) {
	if err := store.available(); err != nil {
		return Enrollment{}, err
	}
	if err := validateEnrollmentID(id); err != nil {
		return Enrollment{}, err
	}
	enrollment, err := scanEnrollment(store.db.QueryRow(ctx, `
		SELECT `+enrollmentProjection+`
		FROM academy.enrollments
		WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Enrollment{}, ErrEnrollmentNotFound
	}
	if err != nil {
		return Enrollment{}, mapApplicationEnrollmentReadError("find academy enrollment", err)
	}
	return enrollment, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) FindEnrollmentByApplication(
	ctx context.Context,
	applicationID ApplicationID,
) (Enrollment, error) {
	if err := store.available(); err != nil {
		return Enrollment{}, err
	}
	if err := validateApplicationID(applicationID); err != nil {
		return Enrollment{}, err
	}
	enrollment, err := scanEnrollment(store.db.QueryRow(ctx, `
		SELECT `+enrollmentProjection+`
		FROM academy.enrollments
		WHERE application_id = $1::uuid`, applicationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Enrollment{}, ErrEnrollmentNotFound
	}
	if err != nil {
		return Enrollment{}, mapApplicationEnrollmentReadError("find enrollment by application", err)
	}
	return enrollment, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) ListEnrollmentsByUser(
	ctx context.Context,
	userID UserID,
	limit int,
) ([]Enrollment, error) {
	if err := validateUserID("user_id", userID); err != nil {
		return nil, err
	}
	return store.listEnrollments(ctx, "user_id", userID, limit)
}

func (store *PostgreSQLApplicationEnrollmentStore) ListLearnerEnrollments(
	ctx context.Context,
	userID UserID,
	limit int,
) ([]LearnerEnrollment, error) {
	if err := store.available(); err != nil {
		return nil, err
	}
	if err := validateUserID("user_id", userID); err != nil {
		return nil, err
	}
	if err := validateAdministrationListLimit(limit); err != nil {
		return nil, err
	}
	query := `SELECT ` + enrollmentProjection + `
		FROM academy.enrollments
		WHERE user_id = $1::uuid
		ORDER BY
			CASE status
				WHEN 'active' THEN 0
				WHEN 'completed' THEN 1
				WHEN 'pending' THEN 2
				ELSE 3
			END,
			updated_at DESC, id
		LIMIT $2`
	rows, err := store.db.Query(ctx, query, userID, limit)
	if err != nil {
		return nil, mapApplicationEnrollmentReadError("list learner enrollments", err)
	}
	defer rows.Close()
	enrollments := make([]Enrollment, 0)
	for rows.Next() {
		enrollment, scanErr := scanEnrollment(rows)
		if scanErr != nil {
			return nil, mapApplicationEnrollmentReadError("decode learner enrollment", scanErr)
		}
		enrollments = append(enrollments, enrollment)
	}
	if err := rows.Err(); err != nil {
		return nil, mapApplicationEnrollmentReadError("iterate learner enrollments", err)
	}
	result := make([]LearnerEnrollment, 0, len(enrollments))
	for _, e := range enrollments {
		course, courseErr := store.FindCourse(ctx, e.CourseID)
		if courseErr != nil {
			return nil, courseErr
		}
		cohort, cohortErr := store.FindCohort(ctx, e.CohortID)
		if cohortErr != nil {
			return nil, cohortErr
		}
		result = append(result, LearnerEnrollment{
			Enrollment: e,
			Course:     course,
			Cohort:     cohort,
		})
	}
	return result, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) ListEnrollmentsByCourse(
	ctx context.Context,
	courseID CourseID,
	limit int,
) ([]Enrollment, error) {
	if err := validateCourseID(courseID); err != nil {
		return nil, err
	}
	return store.listEnrollments(ctx, "course_id", courseID, limit)
}

func (store *PostgreSQLApplicationEnrollmentStore) listEnrollments(
	ctx context.Context,
	column string,
	value any,
	limit int,
) ([]Enrollment, error) {
	if err := store.available(); err != nil {
		return nil, err
	}
	if err := validateAdministrationListLimit(limit); err != nil {
		return nil, err
	}
	query := `SELECT ` + enrollmentProjection + `
		FROM academy.enrollments
		WHERE ` + column + ` = $1::uuid
		ORDER BY created_at, id
		LIMIT $2`
	rows, err := store.db.Query(ctx, query, value, limit)
	if err != nil {
		return nil, mapApplicationEnrollmentReadError("list academy enrollments", err)
	}
	defer rows.Close()
	enrollments := make([]Enrollment, 0)
	for rows.Next() {
		enrollment, scanErr := scanEnrollment(rows)
		if scanErr != nil {
			return nil, mapApplicationEnrollmentReadError("decode academy enrollment", scanErr)
		}
		enrollments = append(enrollments, enrollment)
	}
	if err := rows.Err(); err != nil {
		return nil, mapApplicationEnrollmentReadError("iterate academy enrollments", err)
	}
	return enrollments, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) UpdateEnrollment(
	ctx context.Context,
	enrollment Enrollment,
	expectedUpdatedAt time.Time,
	actorID UserID,
) (Enrollment, error) {
	if err := store.available(); err != nil {
		return Enrollment{}, err
	}
	if err := enrollment.Validate(); err != nil {
		return Enrollment{}, err
	}
	if err := validateAdministrationUpdate(enrollment.UpdatedAt, expectedUpdatedAt); err != nil {
		return Enrollment{}, err
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return Enrollment{}, err
	}
	var stored Enrollment
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var currentStatus string
		lockErr := tx.QueryRow(ctx, `
			SELECT status
			FROM academy.enrollments
			WHERE id = $1::uuid AND updated_at = $2
			FOR UPDATE`, enrollment.ID, expectedUpdatedAt).Scan(&currentStatus)
		if errors.Is(lockErr, pgx.ErrNoRows) {
			return ErrConcurrentApplicationEnrollmentUpdate
		}
		if lockErr != nil {
			return lockErr
		}
		if EnrollmentStatus(currentStatus) == EnrollmentStatusPending &&
			enrollment.Status == EnrollmentStatusActive {
			return ErrApplicationEnrollmentConflict
		}
		if !enrollmentTransitionAllowed(
			EnrollmentStatus(currentStatus), enrollment.Status,
		) {
			return ErrApplicationEnrollmentConflict
		}
		var updateErr error
		stored, updateErr = scanEnrollment(tx.QueryRow(ctx, `
			UPDATE academy.enrollments
			SET status = $2, status_changed_at = $3,
			    activated_at = $4, suspended_at = $5,
			    suspension_reason = $6, completed_at = $7,
			    cancelled_at = $8, cancellation_reason = $9,
			    disqualified_at = $10, disqualification_reason = $11,
			    updated_at = $12
			WHERE id = $1::uuid
			  AND application_id = $13::uuid
			  AND cohort_id = $14::uuid
			  AND course_id = $15::uuid
			  AND user_id = $16::uuid
			  AND created_at = $17
			  AND updated_at = $18
			RETURNING `+enrollmentProjection,
			enrollment.ID, enrollment.Status, enrollment.StatusChangedAt,
			enrollment.ActivatedAt, enrollment.SuspendedAt,
			enrollment.SuspensionReason, enrollment.CompletedAt,
			enrollment.CancelledAt, enrollment.CancellationReason,
			enrollment.DisqualifiedAt, enrollment.DisqualificationReason,
			enrollment.UpdatedAt, enrollment.ApplicationID,
			enrollment.CohortID, enrollment.CourseID, enrollment.UserID,
			enrollment.CreatedAt, expectedUpdatedAt,
		))
		if errors.Is(updateErr, pgx.ErrNoRows) {
			return ErrConcurrentApplicationEnrollmentUpdate
		}
		if updateErr != nil {
			return updateErr
		}
		return enqueueApplicationEnrollmentEvent(ctx, tx, applicationEnrollmentEvent{
			Type:    AcademyEnrollmentStatusChangedEventType,
			Subject: string(stored.ID), OccurredAt: stored.StatusChangedAt,
			Payload: applicationEnrollmentEventPayload{
				Operation: "enrollment_status_changed", ActorID: &actorID,
				ApplicationID: &stored.ApplicationID, EnrollmentID: &stored.ID,
				CohortID: &stored.CohortID, CourseID: &stored.CourseID,
				UserID: &stored.UserID, Status: stored.Status.String(),
			},
		})
	})
	if err != nil {
		return Enrollment{}, mapApplicationEnrollmentWriteError("update academy enrollment", err)
	}
	return stored, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) ActivateEnrollmentFromPayment(
	ctx context.Context,
	enrollment Enrollment,
	expectedUpdatedAt time.Time,
	billingEventID BillingEventID,
) (Enrollment, error) {
	if err := store.available(); err != nil {
		return Enrollment{}, err
	}
	if err := enrollment.Validate(); err != nil {
		return Enrollment{}, err
	}
	if err := validateAdministrationUpdate(enrollment.UpdatedAt, expectedUpdatedAt); err != nil {
		return Enrollment{}, err
	}
	if err := validateBillingEventID(billingEventID); err != nil {
		return Enrollment{}, err
	}
	if enrollment.Status != EnrollmentStatusActive {
		return Enrollment{}, ErrApplicationEnrollmentConflict
	}
	var stored Enrollment
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var currentStatus string
		lockErr := tx.QueryRow(ctx, `
			SELECT enrollment.status
			FROM academy.enrollments AS enrollment
			JOIN academy.seat_reservations AS reservation
			  ON reservation.application_id = enrollment.application_id
			 AND reservation.status = 'confirmed'
			 AND reservation.billing_event_id = $3::uuid
			WHERE enrollment.id = $1::uuid
			  AND enrollment.updated_at = $2
			FOR UPDATE OF enrollment`, enrollment.ID, expectedUpdatedAt, billingEventID,
		).Scan(&currentStatus)
		if errors.Is(lockErr, pgx.ErrNoRows) {
			return ErrConcurrentApplicationEnrollmentUpdate
		}
		if lockErr != nil {
			return lockErr
		}
		if EnrollmentStatus(currentStatus) != EnrollmentStatusPending {
			return ErrApplicationEnrollmentConflict
		}
		var updateErr error
		stored, updateErr = scanEnrollment(tx.QueryRow(ctx, `
			UPDATE academy.enrollments
			SET status = 'active', status_changed_at = $2,
			    activated_at = $2, updated_at = $2
			WHERE id = $1::uuid
			  AND application_id = $3::uuid
			  AND cohort_id = $4::uuid
			  AND course_id = $5::uuid
			  AND user_id = $6::uuid
			  AND status = 'pending'
			  AND updated_at = $7
			RETURNING `+enrollmentProjection,
			enrollment.ID, enrollment.UpdatedAt, enrollment.ApplicationID,
			enrollment.CohortID, enrollment.CourseID, enrollment.UserID, expectedUpdatedAt,
		))
		if errors.Is(updateErr, pgx.ErrNoRows) {
			return ErrConcurrentApplicationEnrollmentUpdate
		}
		if updateErr != nil {
			return updateErr
		}
		return enqueueApplicationEnrollmentEvent(ctx, tx, applicationEnrollmentEvent{
			Type: AcademyEnrollmentActivatedEventType, Subject: string(stored.ID), OccurredAt: stored.StatusChangedAt,
			Payload: applicationEnrollmentEventPayload{
				Operation: "enrollment_activated", ApplicationID: &stored.ApplicationID,
				EnrollmentID: &stored.ID, BillingEventID: &billingEventID,
				CohortID: &stored.CohortID, CourseID: &stored.CourseID,
				UserID: &stored.UserID, Status: stored.Status.String(),
			},
		})
	})
	if err != nil {
		return Enrollment{}, mapApplicationEnrollmentWriteError("activate academy enrollment from payment", err)
	}
	return stored, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) available() error {
	if store == nil || store.db == nil {
		return ErrAcademyRepositoryUnavailable
	}
	return nil
}

func updateApplicationRow(
	ctx context.Context,
	tx database.Transaction,
	application Application,
	expectedUpdatedAt time.Time,
) (Application, error) {
	stored, err := scanApplication(tx.QueryRow(ctx, `
		UPDATE academy.applications
		SET payment_plan = $2, status = $3, submitted_at = $4, abandoned_at = $5, payment_confirmed_at = $6, expired_at = $7,
		    withdrawn_at = $8, updated_at = $9
		WHERE id = $1::uuid
		  AND cohort_id = $10::uuid
		  AND course_id = $11::uuid
		  AND applicant_user_id = $12::uuid
		  AND started_at = $13
		  AND created_at = $14
		  AND updated_at = $15
		RETURNING `+applicationProjection,
		application.ID, application.PaymentPlan, application.Status, application.SubmittedAt, application.AbandonedAt, application.PaymentConfirmedAt,
		application.ExpiredAt, application.WithdrawnAt, application.UpdatedAt, application.CohortID,
		application.CourseID, application.ApplicantUserID,
		application.StartedAt, application.CreatedAt, expectedUpdatedAt,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Application{}, ErrConcurrentApplicationEnrollmentUpdate
	}
	return stored, err
}

func insertApplicationProfileRow(
	ctx context.Context,
	tx database.Transaction,
	profile ApplicationProfile,
) (ApplicationProfile, error) {
	return scanApplicationProfile(tx.QueryRow(ctx, `
		INSERT INTO academy.application_profiles (
		    id, application_id, first_name, last_name, phone, current_role_name,
		    learning_goal, experience_level, has_laptop, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING `+applicationProfileProjection,
		profile.ID, profile.ApplicationID, profile.FirstName, profile.LastName,
		profile.Phone, profile.CurrentRole, profile.LearningGoal,
		profile.ExperienceLevel, profile.HasLaptop, profile.CreatedAt, profile.UpdatedAt,
	))
}

func insertSeatReservationRow(
	ctx context.Context,
	tx database.Transaction,
	reservation SeatReservation,
) (SeatReservation, error) {
	return scanSeatReservation(tx.QueryRow(ctx, `
		INSERT INTO academy.seat_reservations (
		    id, application_id, cohort_id, course_id, user_id, status,
		    reserved_at, expires_at, confirmed_at, expired_at, released_at,
		    billing_event_id, created_at, updated_at
		) VALUES (
		    $1::uuid, $2::uuid, $3::uuid, $4::uuid, $5::uuid, $6,
		    $7, $8, $9, $10, $11, $12::uuid, $13, $14
		) RETURNING `+seatReservationProjection,
		reservation.ID, reservation.ApplicationID, reservation.CohortID,
		reservation.CourseID, reservation.UserID, reservation.Status,
		reservation.ReservedAt, reservation.ExpiresAt, reservation.ConfirmedAt,
		reservation.ExpiredAt, reservation.ReleasedAt,
		nullableBillingEventID(reservation.BillingEventID),
		reservation.CreatedAt, reservation.UpdatedAt,
	))
}

func updateSeatReservationRow(
	ctx context.Context,
	tx database.Transaction,
	reservation SeatReservation,
	expectedUpdatedAt time.Time,
) (SeatReservation, error) {
	stored, err := scanSeatReservation(tx.QueryRow(ctx, `
		UPDATE academy.seat_reservations
		SET status = $2, confirmed_at = $3, expired_at = $4,
		    released_at = $5, billing_event_id = $6::uuid, updated_at = $7
		WHERE id = $1::uuid AND application_id = $8::uuid
		  AND cohort_id = $9::uuid AND course_id = $10::uuid AND user_id = $11::uuid
		  AND reserved_at = $12 AND expires_at = $13 AND created_at = $14
		  AND updated_at = $15
		RETURNING `+seatReservationProjection,
		reservation.ID, reservation.Status, reservation.ConfirmedAt,
		reservation.ExpiredAt, reservation.ReleasedAt,
		nullableBillingEventID(reservation.BillingEventID), reservation.UpdatedAt,
		reservation.ApplicationID, reservation.CohortID, reservation.CourseID,
		reservation.UserID, reservation.ReservedAt, reservation.ExpiresAt,
		reservation.CreatedAt, expectedUpdatedAt,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return SeatReservation{}, ErrConcurrentApplicationEnrollmentUpdate
	}
	return stored, err
}

func insertEnrollmentRow(
	ctx context.Context,
	tx database.Transaction,
	enrollment Enrollment,
) (Enrollment, error) {
	return scanEnrollment(tx.QueryRow(ctx, `
		INSERT INTO academy.enrollments (
		    id, application_id, cohort_id, course_id, user_id, payment_lock_id, status,
		    status_changed_at, activated_at, suspended_at,
		    suspension_reason, completed_at, cancelled_at,
		    cancellation_reason, disqualified_at, disqualification_reason,
		    created_at, updated_at
		) VALUES (
		    $1::uuid, $2::uuid, $3::uuid, $4::uuid, $5::uuid, $6::uuid, $7,
		    $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18
		)
		RETURNING `+enrollmentProjection,
		enrollment.ID, enrollment.ApplicationID, enrollment.CohortID,
		enrollment.CourseID, enrollment.UserID, enrollment.PaymentLockID, enrollment.Status,
		enrollment.StatusChangedAt, enrollment.ActivatedAt,
		enrollment.SuspendedAt, enrollment.SuspensionReason,
		enrollment.CompletedAt, enrollment.CancelledAt,
		enrollment.CancellationReason, enrollment.DisqualifiedAt,
		enrollment.DisqualificationReason, enrollment.CreatedAt,
		enrollment.UpdatedAt,
	))
}

func scanApplication(row pgx.Row) (Application, error) {
	var id, cohortID, courseID, applicantID, paymentPlan, status string
	var application Application
	if err := row.Scan(
		&id, &cohortID, &courseID, &applicantID, &paymentPlan, &status,
		&application.StartedAt, &application.SubmittedAt, &application.AbandonedAt, &application.PaymentConfirmedAt,
		&application.ExpiredAt, &application.WithdrawnAt,
		&application.CreatedAt, &application.UpdatedAt,
	); err != nil {
		return Application{}, err
	}
	application.ID = ApplicationID(id)
	application.CohortID = CohortID(cohortID)
	application.CourseID = CourseID(courseID)
	application.ApplicantUserID = UserID(applicantID)
	application.PaymentPlan = PaymentPlan(paymentPlan)
	application.Status = ApplicationStatus(status)
	if err := application.Validate(); err != nil {
		return Application{}, fmt.Errorf("decode academy application: %w", err)
	}
	return application, nil
}

func scanApplicationProfile(row pgx.Row) (ApplicationProfile, error) {
	var id, applicationID string
	var profile ApplicationProfile
	if err := row.Scan(
		&id, &applicationID, &profile.FirstName, &profile.LastName, &profile.Phone,
		&profile.CurrentRole, &profile.LearningGoal, &profile.ExperienceLevel,
		&profile.HasLaptop, &profile.CreatedAt, &profile.UpdatedAt,
	); err != nil {
		return ApplicationProfile{}, err
	}
	profile.ID = ApplicationProfileID(id)
	profile.ApplicationID = ApplicationID(applicationID)
	if err := profile.Validate(); err != nil {
		return ApplicationProfile{}, fmt.Errorf("decode academy application profile: %w", err)
	}
	return profile, nil
}

func scanSeatReservation(row pgx.Row) (SeatReservation, error) {
	var id, applicationID, cohortID, courseID, userID, status string
	var billingEventID *string
	var reservation SeatReservation
	if err := row.Scan(
		&id, &applicationID, &cohortID, &courseID, &userID, &status,
		&reservation.ReservedAt, &reservation.ExpiresAt, &reservation.ConfirmedAt,
		&reservation.ExpiredAt, &reservation.ReleasedAt, &billingEventID,
		&reservation.CreatedAt, &reservation.UpdatedAt,
	); err != nil {
		return SeatReservation{}, err
	}
	reservation.ID = SeatReservationID(id)
	reservation.ApplicationID = ApplicationID(applicationID)
	reservation.CohortID = CohortID(cohortID)
	reservation.CourseID = CourseID(courseID)
	reservation.UserID = UserID(userID)
	reservation.Status = SeatReservationStatus(status)
	if billingEventID != nil {
		value := BillingEventID(*billingEventID)
		reservation.BillingEventID = &value
	}
	if err := reservation.Validate(); err != nil {
		return SeatReservation{}, fmt.Errorf("decode academy seat reservation: %w", err)
	}
	return reservation, nil
}

func scanEnrollment(row pgx.Row) (Enrollment, error) {
	var id, applicationID, cohortID, courseID, userID, status string
	var paymentLockID *string
	var enrollment Enrollment
	if err := row.Scan(
		&id, &applicationID, &cohortID, &courseID, &userID, &paymentLockID, &status,
		&enrollment.StatusChangedAt, &enrollment.ActivatedAt,
		&enrollment.SuspendedAt, &enrollment.SuspensionReason,
		&enrollment.CompletedAt, &enrollment.CancelledAt,
		&enrollment.CancellationReason, &enrollment.DisqualifiedAt,
		&enrollment.DisqualificationReason, &enrollment.CreatedAt,
		&enrollment.UpdatedAt,
	); err != nil {
		return Enrollment{}, err
	}
	enrollment.ID = EnrollmentID(id)
	enrollment.ApplicationID = ApplicationID(applicationID)
	enrollment.CohortID = CohortID(cohortID)
	enrollment.CourseID = CourseID(courseID)
	enrollment.UserID = UserID(userID)
	if paymentLockID != nil {
		value := EnrollmentPaymentLockID(*paymentLockID)
		enrollment.PaymentLockID = &value
	}
	enrollment.Status = EnrollmentStatus(status)
	if err := enrollment.Validate(); err != nil {
		return Enrollment{}, fmt.Errorf("decode academy enrollment: %w", err)
	}
	return enrollment, nil
}

func nullableBillingEventID(value *BillingEventID) any {
	if value == nil {
		return nil
	}
	return *value
}

func validateApplicationReservationMutation(
	application Application,
	reservation SeatReservation,
	expectedApplicationUpdatedAt time.Time,
	expectedReservationUpdatedAt time.Time,
) error {
	if err := application.Validate(); err != nil {
		return err
	}
	if err := reservation.Validate(); err != nil {
		return err
	}
	if err := validateAdministrationUpdate(application.UpdatedAt, expectedApplicationUpdatedAt); err != nil {
		return err
	}
	if err := validateAdministrationUpdate(reservation.UpdatedAt, expectedReservationUpdatedAt); err != nil {
		return err
	}
	if reservation.ApplicationID != application.ID || reservation.CohortID != application.CohortID ||
		reservation.CourseID != application.CourseID || reservation.UserID != application.ApplicantUserID {
		return ErrApplicationEnrollmentConflict
	}
	return nil
}

func enqueueApplicationStatusChanged(
	ctx context.Context,
	tx database.Transaction,
	application Application,
	actorID *UserID,
) error {
	return enqueueApplicationEnrollmentEvent(ctx, tx, applicationEnrollmentEvent{
		Type:    AcademyApplicationStatusChangedEventType,
		Subject: string(application.ID), OccurredAt: application.UpdatedAt,
		Payload: applicationEnrollmentEventPayload{
			Operation: "application_status_changed", ActorID: actorID,
			ApplicationID: &application.ID, CohortID: &application.CohortID,
			CourseID: &application.CourseID, UserID: &application.ApplicantUserID,
			Status: application.Status.String(),
		},
	})
}

func enqueueSeatReservationEvent(ctx context.Context, tx database.Transaction, reservation SeatReservation, operation string) error {
	eventType := AcademySeatReservationStatusChangedEventType
	if reservation.Status == SeatReservationStatusHeld {
		eventType = AcademySeatReservationHeldEventType
	}
	return enqueueApplicationEnrollmentEvent(ctx, tx, applicationEnrollmentEvent{
		Type: eventType, Subject: string(reservation.ID), OccurredAt: reservation.UpdatedAt,
		Payload: applicationEnrollmentEventPayload{
			Operation: operation, ApplicationID: &reservation.ApplicationID,
			SeatReservationID: &reservation.ID, CohortID: &reservation.CohortID,
			CourseID: &reservation.CourseID, UserID: &reservation.UserID,
			BillingEventID: reservation.BillingEventID, Status: reservation.Status.String(),
		},
	})
}

type applicationEnrollmentEvent struct {
	Type       string
	Subject    string
	OccurredAt time.Time
	Payload    applicationEnrollmentEventPayload
}

type applicationEnrollmentEventPayload struct {
	Operation         string             `json:"operation"`
	ActorID           *UserID            `json:"actorId,omitempty"`
	ApplicationID     *ApplicationID     `json:"applicationId,omitempty"`
	SeatReservationID *SeatReservationID `json:"seatReservationId,omitempty"`
	EnrollmentID      *EnrollmentID      `json:"enrollmentId,omitempty"`
	BillingEventID    *BillingEventID    `json:"billingEventId,omitempty"`
	CohortID          *CohortID          `json:"cohortId,omitempty"`
	CourseID          *CourseID          `json:"courseId,omitempty"`
	UserID            *UserID            `json:"userId,omitempty"`
	Status            string             `json:"status,omitempty"`
}

func enqueueApplicationEnrollmentEvent(
	ctx context.Context,
	tx database.Transaction,
	event applicationEnrollmentEvent,
) error {
	encoded, err := json.Marshal(event.Payload)
	if err != nil {
		return fmt.Errorf("encode academy application/enrollment event: %w", err)
	}
	if _, err := outbox.NewRepository(tx).Enqueue(ctx, outbox.Event{
		Type: event.Type, Version: 1,
		Source: "kybern-api/academy", Subject: event.Subject,
		Payload: encoded, OccurredAt: event.OccurredAt,
	}); err != nil {
		return fmt.Errorf("enqueue academy application/enrollment event: %w", err)
	}
	return nil
}

func mapApplicationEnrollmentReadError(operation string, err error) error {
	if err == nil {
		return nil
	}
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		return sanitizedAcademyPostgreSQLError(operation, pgError)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func mapApplicationEnrollmentWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrConcurrentApplicationEnrollmentUpdate) ||
		errors.Is(err, ErrCohortCapacityReached) ||
		errors.Is(err, ErrApplicationEnrollmentConflict) ||
		errors.Is(err, ErrCohortNotFound) || errors.Is(err, ErrCourseNotFound) ||
		errors.Is(err, ErrInvalidModel) || errors.Is(err, ErrInvalidTransition) {
		return err
	}
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) {
		return fmt.Errorf("%s: %w", operation, err)
	}
	if pgError.Code == "23505" {
		switch pgError.ConstraintName {
		case "applications_pkey", "applications_course_applicant_key":
			return fmt.Errorf("%s: %w", operation, ErrApplicationAlreadyExists)
		case "enrollments_pkey", "enrollments_application_key":
			return fmt.Errorf("%s: %w", operation, ErrEnrollmentAlreadyExists)
		case "application_profiles_pkey", "application_profiles_application_key",
			"seat_reservations_pkey", "idx_seat_reservations_active_application",
			"idx_seat_reservations_billing_event":
			return fmt.Errorf("%s: %w", operation, ErrApplicationEnrollmentConflict)
		}
	}
	if pgError.Code == "23503" {
		switch pgError.ConstraintName {
		case "applications_course_cohort_fk":
			return fmt.Errorf("%s: %w", operation, ErrCourseNotFound)
		case "application_profiles_application_fk",
			"seat_reservations_application_hierarchy_user_fk",
			"enrollments_application_hierarchy_user_fk":
			return fmt.Errorf("%s: %w", operation, ErrApplicationNotFound)
		}
	}
	if pgError.Code == "23514" || pgError.Code == "23503" || pgError.Code == "23505" {
		return fmt.Errorf(
			"%s: %w (PostgreSQL code %s)",
			operation, ErrApplicationEnrollmentConflict, pgError.Code,
		)
	}
	return sanitizedAcademyPostgreSQLError(operation, pgError)
}
