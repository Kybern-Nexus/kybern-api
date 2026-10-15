package academy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	AcademyCohortCreatedEventType            = "academy.cohort.created.v1"
	AcademyCohortStatusChangedEventType      = "academy.cohort.status_changed.v1"
	AcademyCourseCreatedEventType            = "academy.course.created.v1"
	AcademyCourseStatusChangedEventType      = "academy.course.status_changed.v1"
	AcademyCourseInstructorAssignedEventType = "academy.course.instructor_assigned.v1"
	AcademyCourseLeadReplacedEventType       = "academy.course.lead_replaced.v1"
	AcademyCurriculumVersionCreatedEventType = "academy.curriculum.version_created.v1"
	AcademyCurriculumSubmittedEventType      = "academy.curriculum.submitted.v1"
	AcademyCurriculumReviewedEventType       = "academy.curriculum.reviewed.v1"

	academyAdministrationEventVersion = 1
	academyAdministrationEventSource  = "kybern-api/academy"
)

var (
	ErrAcademyRepositoryUnavailable       = errors.New("academy repository requires a database")
	ErrAcademyRepositoryFailure           = errors.New("academy repository operation failed")
	ErrCohortNotFound                     = errors.New("academy cohort not found")
	ErrCourseNotFound                     = errors.New("academy course not found")
	ErrInstructorAssignmentNotFound       = errors.New("academy instructor assignment not found")
	ErrActiveInstructorAssignmentNotFound = errors.New("active academy instructor assignment not found")
	ErrCurriculumVersionNotFound          = errors.New("academy curriculum version not found")
	ErrCurriculumReviewNotFound           = errors.New("academy curriculum review not found")
	ErrCohortAlreadyExists                = errors.New("academy cohort already exists")
	ErrCohortCodeAlreadyExists            = errors.New("academy cohort code already exists")
	ErrCourseAlreadyExists                = errors.New("academy course already exists")
	ErrCourseCodeAlreadyExists            = errors.New("academy course code already exists in cohort")
	ErrInstructorAssignmentAlreadyExists  = errors.New("academy instructor assignment already exists")
	ErrCurriculumVersionAlreadyExists     = errors.New("academy curriculum version already exists")
	ErrCurriculumVersionNumberExists      = errors.New("academy curriculum version number already exists")
	ErrCurriculumReviewAlreadyExists      = errors.New("academy curriculum review already exists")
	ErrConcurrentAdministrationUpdate     = errors.New("academy record changed or no longer exists")
)

const cohortProjection = `
    id::text,
    code,
    name,
    description,
    status,
    capacity,
    applications_open_at,
    applications_close_at,
    starts_at,
    ends_at,
    status_changed_at,
    completed_at,
    cancelled_at,
    created_at,
    updated_at`

const courseProjection = `
    id::text,
    cohort_id::text,
    lead_instructor_assignment_id::text,
    code,
    name,
    description,
    tuition_amount_minor,
    installment_enabled,
    installment_initial_amount_minor,
    installment_count,
    installment_interval_days,
    installment_grace_days,
    status,
    status_changed_at,
    published_curriculum_version_id::text,
    published_at,
    archived_at,
    created_at,
    updated_at,
    applications_open`

const instructorAssignmentProjection = `
    id::text,
    course_id::text,
    instructor_user_id::text,
    role,
    assigned_by_user_id::text,
    assigned_at,
    revoked_by_user_id::text,
    revocation_reason,
    revoked_at`

const curriculumVersionProjection = `
    id::text,
    course_id::text,
    version_number,
    source_version_id::text,
    created_by_user_id::text,
    status,
    status_changed_at,
    submitted_at,
    latest_review_id::text,
    approved_at,
    created_at,
    updated_at`

const curriculumReviewProjection = `
    id::text,
    curriculum_version_id::text,
    decision,
    reviewer_user_id::text,
    feedback,
    decided_at`

// AdministrationDatabase is the PostgreSQL capability required by Academy
// administration. The shared database pool satisfies it.
type AdministrationDatabase interface {
	database.DBTX
	WithinTransaction(
		ctx context.Context,
		fn func(tx database.Transaction) error,
	) error
}

type PostgreSQLAdministrationStore struct {
	db AdministrationDatabase
}

func NewPostgreSQLAdministrationStore(
	db AdministrationDatabase,
) *PostgreSQLAdministrationStore {
	return &PostgreSQLAdministrationStore{db: db}
}

func NewPostgreSQLAdministrationService(
	db AdministrationDatabase,
	authorizer AdministrationAuthorizer,
) (*AdministrationService, error) {
	if db == nil {
		return nil, ErrAdministrationUnavailable
	}
	return NewAdministrationService(
		NewPostgreSQLAdministrationStore(db),
		authorizer,
		randomAcademyIDGenerator{},
		utcAdministrationClock{},
	)
}

func (store *PostgreSQLAdministrationStore) CreateCohort(
	ctx context.Context,
	cohort Cohort,
	actorID UserID,
) (Cohort, error) {
	if err := store.available(); err != nil {
		return Cohort{}, err
	}
	if err := cohort.Validate(); err != nil {
		return Cohort{}, err
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return Cohort{}, err
	}
	var stored Cohort
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var insertErr error
		stored, insertErr = scanCohort(tx.QueryRow(ctx, `
			INSERT INTO academy.cohorts (
			    id, code, name, description, status, capacity,
			    applications_open_at, applications_close_at,
			    starts_at, ends_at, status_changed_at,
			    completed_at, cancelled_at, created_at, updated_at
			) VALUES (
			    $1::uuid, $2, $3, $4, $5, $6,
			    $7, $8, $9, $10, $11, $12, $13, $14, $15
			)
			RETURNING `+cohortProjection,
			cohort.ID, cohort.Code, cohort.Name, cohort.Description,
			cohort.Status, cohort.Capacity, cohort.ApplicationsOpenAt,
			cohort.ApplicationsCloseAt, cohort.StartsAt, cohort.EndsAt,
			cohort.StatusChangedAt, cohort.CompletedAt, cohort.CancelledAt,
			cohort.CreatedAt, cohort.UpdatedAt,
		))
		if insertErr != nil {
			return insertErr
		}
		return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{
			Type: AcademyCohortCreatedEventType, Subject: string(stored.ID),
			OccurredAt: stored.CreatedAt,
			Payload: administrationEventPayload{
				Operation: "cohort_created", ActorID: actorID,
				CohortID: &stored.ID, Status: stored.Status.String(),
			},
		})
	})
	if err != nil {
		return Cohort{}, mapAcademyWriteError("create academy cohort", err)
	}
	return stored, nil
}

func (store *PostgreSQLAdministrationStore) FindCohort(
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
		return Cohort{}, mapAcademyReadError("find academy cohort", err)
	}
	return cohort, nil
}

func (store *PostgreSQLAdministrationStore) ListCohorts(
	ctx context.Context,
	limit int,
) ([]Cohort, error) {
	if err := store.available(); err != nil {
		return nil, err
	}
	if err := validateAdministrationListLimit(limit); err != nil {
		return nil, err
	}
	rows, err := store.db.Query(ctx, `
		SELECT `+cohortProjection+`
		FROM academy.cohorts
		ORDER BY created_at, id
		LIMIT $1`, limit)
	if err != nil {
		return nil, mapAcademyReadError("list academy cohorts", err)
	}
	defer rows.Close()
	cohorts := make([]Cohort, 0)
	for rows.Next() {
		cohort, scanErr := scanCohort(rows)
		if scanErr != nil {
			return nil, mapAcademyReadError("decode academy cohort", scanErr)
		}
		cohorts = append(cohorts, cohort)
	}
	if err := rows.Err(); err != nil {
		return nil, mapAcademyReadError("iterate academy cohorts", err)
	}
	return cohorts, nil
}

func (store *PostgreSQLAdministrationStore) UpdateCohort(
	ctx context.Context,
	cohort Cohort,
	expectedUpdatedAt time.Time,
	actorID UserID,
) (Cohort, error) {
	if err := store.available(); err != nil {
		return Cohort{}, err
	}
	if err := cohort.Validate(); err != nil {
		return Cohort{}, err
	}
	if err := validateAdministrationUpdate(cohort.UpdatedAt, expectedUpdatedAt); err != nil {
		return Cohort{}, err
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return Cohort{}, err
	}
	var stored Cohort
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		currentStatus, lockErr := lockCohortStatusForUpdate(
			ctx, tx, cohort.ID, expectedUpdatedAt,
		)
		if lockErr != nil {
			return lockErr
		}
		if currentStatus.String() == cohort.Status.String() {
			return ErrConcurrentAdministrationUpdate
		}
		if cohort.Status == CohortStatusAcceptingApplications {
			var publishedCourseID string
			lockErr = tx.QueryRow(ctx, `
				SELECT id::text
				FROM academy.courses
				WHERE cohort_id = $1::uuid AND status = 'published'
				ORDER BY id
				LIMIT 1
				FOR SHARE`, cohort.ID).Scan(&publishedCourseID)
			if errors.Is(lockErr, pgx.ErrNoRows) {
				return fmt.Errorf(
					"%w: a cohort requires a published course before applications open",
					ErrAdministrationConflict,
				)
			}
			if lockErr != nil {
				return lockErr
			}
		}
		var updateErr error
		stored, updateErr = scanCohort(tx.QueryRow(ctx, `
			UPDATE academy.cohorts
			SET status = $2, status_changed_at = $3,
			    completed_at = $4, cancelled_at = $5, updated_at = $6
			WHERE id = $1::uuid
			  AND code = $7
			  AND created_at = $8
			  AND updated_at = $9
			RETURNING `+cohortProjection,
			cohort.ID, cohort.Status, cohort.StatusChangedAt,
			cohort.CompletedAt, cohort.CancelledAt, cohort.UpdatedAt,
			cohort.Code, cohort.CreatedAt, expectedUpdatedAt,
		))
		if errors.Is(updateErr, pgx.ErrNoRows) {
			return ErrConcurrentAdministrationUpdate
		}
		if updateErr != nil {
			return updateErr
		}
		if cohort.Status == CohortStatusAcceptingApplications {
			if _, err := tx.Exec(ctx, `UPDATE academy.courses SET applications_open = true, updated_at = $2 WHERE cohort_id = $1::uuid AND status = 'published' AND tuition_amount_minor > 0 AND NOT applications_open`, cohort.ID, cohort.UpdatedAt); err != nil {
				return err
			}
		}
		if cohort.Status != CohortStatusAcceptingApplications {
			if _, err := tx.Exec(ctx, `UPDATE academy.courses SET applications_open = false, updated_at = $2 WHERE cohort_id = $1::uuid AND applications_open`, cohort.ID, cohort.UpdatedAt); err != nil {
				return err
			}
		}
		return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{
			Type: AcademyCohortStatusChangedEventType, Subject: string(stored.ID),
			OccurredAt: stored.StatusChangedAt,
			Payload: administrationEventPayload{
				Operation: "cohort_status_changed", ActorID: actorID,
				CohortID: &stored.ID, Status: stored.Status.String(),
			},
		})
	})
	if err != nil {
		return Cohort{}, mapAcademyWriteError("update academy cohort", err)
	}
	return stored, nil
}

func (store *PostgreSQLAdministrationStore) CountPublishedCourses(
	ctx context.Context,
	cohortID CohortID,
) (int, error) {
	if err := store.available(); err != nil {
		return 0, err
	}
	if err := validateCohortID(cohortID); err != nil {
		return 0, err
	}
	var count int
	err := store.db.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM academy.courses
		WHERE cohort_id = $1::uuid AND status = 'published'`, cohortID).Scan(&count)
	if err != nil {
		return 0, mapAcademyReadError("count published academy courses", err)
	}
	return count, nil
}

func (store *PostgreSQLAdministrationStore) CreateCourse(
	ctx context.Context,
	course Course,
	lead CourseInstructorAssignment,
	actorID UserID,
) (Course, CourseInstructorAssignment, error) {
	if err := store.available(); err != nil {
		return Course{}, CourseInstructorAssignment{}, err
	}
	if err := course.Validate(); err != nil {
		return Course{}, CourseInstructorAssignment{}, err
	}
	if err := lead.Validate(); err != nil {
		return Course{}, CourseInstructorAssignment{}, err
	}
	if lead.ID != course.LeadInstructorAssignmentID || lead.CourseID != course.ID ||
		lead.Role != CourseInstructorRoleLead || lead.RevokedAt != nil {
		return Course{}, CourseInstructorAssignment{}, invalidField(
			"lead_instructor_assignment", "must be the course's active lead",
		)
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return Course{}, CourseInstructorAssignment{}, err
	}
	var storedCourse Course
	var storedLead CourseInstructorAssignment
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		cohortStatus, lockErr := lockCohortStatus(ctx, tx, course.CohortID)
		if lockErr != nil {
			return lockErr
		}
		if !cohortAllowsCourseChanges(cohortStatus) {
			return fmt.Errorf(
				"%w: courses can be created only before the cohort starts teaching",
				ErrAdministrationConflict,
			)
		}
		var insertErr error
		storedCourse, insertErr = insertCourse(ctx, tx, course)
		if insertErr != nil {
			return insertErr
		}
		storedLead, insertErr = insertInstructorAssignment(ctx, tx, lead)
		if insertErr != nil {
			return insertErr
		}
		if err := enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{
			Type: AcademyCourseCreatedEventType, Subject: string(storedCourse.ID),
			OccurredAt: storedCourse.CreatedAt,
			Payload: administrationEventPayload{
				Operation: "course_created", ActorID: actorID,
				CohortID: &storedCourse.CohortID, CourseID: &storedCourse.ID,
				Status: storedCourse.Status.String(),
			},
		}); err != nil {
			return err
		}
		return enqueueInstructorAssignedEvent(ctx, tx, storedLead, actorID)
	})
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, mapAcademyWriteError("create academy course", err)
	}
	return storedCourse, storedLead, nil
}

func (store *PostgreSQLAdministrationStore) FindCourse(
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
		return Course{}, mapAcademyReadError("find academy course", err)
	}
	return course, nil
}

func (store *PostgreSQLAdministrationStore) ListCoursesByCohort(
	ctx context.Context,
	cohortID CohortID,
	limit int,
) ([]Course, error) {
	if err := store.available(); err != nil {
		return nil, err
	}
	if err := validateCohortID(cohortID); err != nil {
		return nil, err
	}
	if err := validateAdministrationListLimit(limit); err != nil {
		return nil, err
	}
	rows, err := store.db.Query(ctx, `
		SELECT `+courseProjection+`
		FROM academy.courses
		WHERE cohort_id = $1::uuid
		ORDER BY created_at, id
		LIMIT $2`, cohortID, limit)
	if err != nil {
		return nil, mapAcademyReadError("list academy cohort courses", err)
	}
	defer rows.Close()
	courses := make([]Course, 0)
	for rows.Next() {
		course, scanErr := scanCourse(rows)
		if scanErr != nil {
			return nil, mapAcademyReadError("decode academy cohort course", scanErr)
		}
		courses = append(courses, course)
	}
	if err := rows.Err(); err != nil {
		return nil, mapAcademyReadError("iterate academy cohort courses", err)
	}
	return courses, nil
}

func (store *PostgreSQLAdministrationStore) UpdateCourse(
	ctx context.Context,
	course Course,
	expectedUpdatedAt time.Time,
	actorID UserID,
) (Course, error) {
	if err := store.available(); err != nil {
		return Course{}, err
	}
	if err := course.Validate(); err != nil {
		return Course{}, err
	}
	if err := validateAdministrationUpdate(course.UpdatedAt, expectedUpdatedAt); err != nil {
		return Course{}, err
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return Course{}, err
	}
	var stored Course
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		cohortStatus, lockErr := lockCohortStatus(ctx, tx, course.CohortID)
		if lockErr != nil {
			return lockErr
		}
		if course.Status == CourseStatusPublished && !cohortAllowsCourseChanges(cohortStatus) {
			return fmt.Errorf(
				"%w: courses can be published only before the cohort starts teaching",
				ErrAdministrationConflict,
			)
		}
		if course.Status == CourseStatusArchived &&
			cohortStatus == CohortStatusAcceptingApplications {
			var anotherPublishedCourse string
			lockErr = tx.QueryRow(ctx, `
				SELECT id::text
				FROM academy.courses
				WHERE cohort_id = $1::uuid
				  AND id <> $2::uuid
				  AND status = 'published'
				ORDER BY id
				LIMIT 1
				FOR SHARE`, course.CohortID, course.ID).Scan(&anotherPublishedCourse)
			if errors.Is(lockErr, pgx.ErrNoRows) {
				return fmt.Errorf(
					"%w: cannot archive the last published course while applications are open",
					ErrAdministrationConflict,
				)
			}
			if lockErr != nil {
				return lockErr
			}
		}
		var updateErr error
		stored, updateErr = updateCourse(ctx, tx, course, expectedUpdatedAt)
		if updateErr != nil {
			return updateErr
		}
		return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{
			Type: AcademyCourseStatusChangedEventType, Subject: string(stored.ID),
			OccurredAt: stored.StatusChangedAt,
			Payload: administrationEventPayload{
				Operation: "course_status_changed", ActorID: actorID,
				CohortID: &stored.CohortID, CourseID: &stored.ID,
				Status:              stored.Status.String(),
				CurriculumVersionID: stored.PublishedCurriculumVersionID,
			},
		})
	})
	if err != nil {
		return Course{}, mapAcademyWriteError("update academy course", err)
	}
	return stored, nil
}

func (store *PostgreSQLAdministrationStore) FindInstructorAssignment(
	ctx context.Context,
	id CourseInstructorAssignmentID,
) (CourseInstructorAssignment, error) {
	if err := store.available(); err != nil {
		return CourseInstructorAssignment{}, err
	}
	if err := validateCourseInstructorAssignmentID(id); err != nil {
		return CourseInstructorAssignment{}, err
	}
	assignment, err := scanInstructorAssignment(store.db.QueryRow(ctx, `
		SELECT `+instructorAssignmentProjection+`
		FROM academy.course_instructor_assignments
		WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return CourseInstructorAssignment{}, ErrInstructorAssignmentNotFound
	}
	if err != nil {
		return CourseInstructorAssignment{}, mapAcademyReadError("find academy instructor assignment", err)
	}
	return assignment, nil
}

func (store *PostgreSQLAdministrationStore) FindActiveInstructorAssignment(
	ctx context.Context,
	courseID CourseID,
	userID UserID,
	at time.Time,
) (CourseInstructorAssignment, error) {
	if err := store.available(); err != nil {
		return CourseInstructorAssignment{}, err
	}
	if err := validateCourseID(courseID); err != nil {
		return CourseInstructorAssignment{}, err
	}
	if err := validateUserID("instructor_user_id", userID); err != nil {
		return CourseInstructorAssignment{}, err
	}
	if at.IsZero() {
		return CourseInstructorAssignment{}, invalidField("evaluated_at", "is required")
	}
	assignment, err := scanInstructorAssignment(store.db.QueryRow(ctx, `
		SELECT `+instructorAssignmentProjection+`
		FROM academy.course_instructor_assignments
		WHERE course_id = $1::uuid
		  AND instructor_user_id = $2::uuid
		  AND assigned_at <= $3
		  AND (revoked_at IS NULL OR revoked_at > $3)
		ORDER BY CASE role WHEN 'lead' THEN 0 ELSE 1 END, assigned_at DESC
		LIMIT 1`, courseID, userID, at))
	if errors.Is(err, pgx.ErrNoRows) {
		return CourseInstructorAssignment{}, ErrActiveInstructorAssignmentNotFound
	}
	if err != nil {
		return CourseInstructorAssignment{}, mapAcademyReadError("find active academy instructor assignment", err)
	}
	return assignment, nil
}

func (store *PostgreSQLAdministrationStore) ListInstructorAssignmentsByCourse(
	ctx context.Context,
	courseID CourseID,
	limit int,
) ([]CourseInstructorAssignment, error) {
	if err := store.available(); err != nil {
		return nil, err
	}
	if err := validateCourseID(courseID); err != nil {
		return nil, err
	}
	if err := validateAdministrationListLimit(limit); err != nil {
		return nil, err
	}
	rows, err := store.db.Query(ctx, `
		SELECT `+instructorAssignmentProjection+`
		FROM academy.course_instructor_assignments
		WHERE course_id = $1::uuid
		ORDER BY assigned_at, id
		LIMIT $2`, courseID, limit)
	if err != nil {
		return nil, mapAcademyReadError("list academy course instructor assignments", err)
	}
	defer rows.Close()
	assignments := make([]CourseInstructorAssignment, 0)
	for rows.Next() {
		assignment, scanErr := scanInstructorAssignment(rows)
		if scanErr != nil {
			return nil, mapAcademyReadError("decode academy course instructor assignment", scanErr)
		}
		assignments = append(assignments, assignment)
	}
	if err := rows.Err(); err != nil {
		return nil, mapAcademyReadError("iterate academy course instructor assignments", err)
	}
	return assignments, nil
}

func (store *PostgreSQLAdministrationStore) CreateInstructorAssignment(
	ctx context.Context,
	assignment CourseInstructorAssignment,
	actorID UserID,
) (CourseInstructorAssignment, error) {
	if err := store.available(); err != nil {
		return CourseInstructorAssignment{}, err
	}
	if err := assignment.Validate(); err != nil {
		return CourseInstructorAssignment{}, err
	}
	if assignment.Role != CourseInstructorRoleAssistant || assignment.RevokedAt != nil {
		return CourseInstructorAssignment{}, invalidField(
			"instructor_assignment", "must be a new active assistant assignment",
		)
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return CourseInstructorAssignment{}, err
	}
	var stored CourseInstructorAssignment
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var lockedCourseID string
		lockErr := tx.QueryRow(ctx, `
			SELECT id::text
			FROM academy.courses
			WHERE id = $1::uuid
			FOR UPDATE`, assignment.CourseID).Scan(&lockedCourseID)
		if errors.Is(lockErr, pgx.ErrNoRows) {
			return ErrCourseNotFound
		}
		if lockErr != nil {
			return lockErr
		}
		var existingAssignmentID string
		lockErr = tx.QueryRow(ctx, `
			SELECT id::text
			FROM academy.course_instructor_assignments
			WHERE course_id = $1::uuid
			  AND instructor_user_id = $2::uuid
			  AND revoked_at IS NULL
			ORDER BY assigned_at, id
			LIMIT 1`, assignment.CourseID, assignment.InstructorUserID).Scan(
			&existingAssignmentID,
		)
		if lockErr == nil {
			return ErrInstructorAssignmentAlreadyExists
		}
		if !errors.Is(lockErr, pgx.ErrNoRows) {
			return lockErr
		}
		var insertErr error
		stored, insertErr = insertInstructorAssignment(ctx, tx, assignment)
		if insertErr != nil {
			return insertErr
		}
		return enqueueInstructorAssignedEvent(ctx, tx, stored, actorID)
	})
	if err != nil {
		return CourseInstructorAssignment{}, mapAcademyWriteError("create academy instructor assignment", err)
	}
	return stored, nil
}

func (store *PostgreSQLAdministrationStore) ReplaceLeadInstructor(
	ctx context.Context,
	course Course,
	previous CourseInstructorAssignment,
	replacement CourseInstructorAssignment,
	expectedCourseUpdatedAt time.Time,
	actorID UserID,
) (Course, CourseInstructorAssignment, CourseInstructorAssignment, error) {
	if err := store.available(); err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	if err := course.Validate(); err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	if err := previous.Validate(); err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	if err := replacement.Validate(); err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	if previous.RevokedAt == nil || replacement.RevokedAt != nil ||
		previous.CourseID != course.ID || replacement.CourseID != course.ID ||
		previous.Role != CourseInstructorRoleLead || replacement.Role != CourseInstructorRoleLead ||
		course.LeadInstructorAssignmentID != replacement.ID {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, invalidField(
			"lead_replacement", "contains inconsistent state",
		)
	}
	if err := validateAdministrationUpdate(course.UpdatedAt, expectedCourseUpdatedAt); err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	var storedCourse Course
	var storedPrevious CourseInstructorAssignment
	var storedReplacement CourseInstructorAssignment
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var updateErr error
		storedPrevious, updateErr = scanInstructorAssignment(tx.QueryRow(ctx, `
			UPDATE academy.course_instructor_assignments
			SET revoked_by_user_id = $2::uuid,
			    revocation_reason = $3,
			    revoked_at = $4
			WHERE id = $1::uuid
			  AND course_id = $5::uuid
			  AND role = 'lead'
			  AND revoked_at IS NULL
			RETURNING `+instructorAssignmentProjection,
			previous.ID, previous.RevokedByUserID, previous.RevocationReason,
			previous.RevokedAt, previous.CourseID,
		))
		if errors.Is(updateErr, pgx.ErrNoRows) {
			return ErrConcurrentAdministrationUpdate
		}
		if updateErr != nil {
			return updateErr
		}
		storedReplacement, updateErr = insertInstructorAssignment(ctx, tx, replacement)
		if updateErr != nil {
			return updateErr
		}
		storedCourse, updateErr = scanCourse(tx.QueryRow(ctx, `
			UPDATE academy.courses
			SET lead_instructor_assignment_id = $2::uuid,
			    updated_at = $3
			WHERE id = $1::uuid
			  AND lead_instructor_assignment_id = $4::uuid
			  AND updated_at = $5
			RETURNING `+courseProjection,
			course.ID, replacement.ID, course.UpdatedAt,
			previous.ID, expectedCourseUpdatedAt,
		))
		if errors.Is(updateErr, pgx.ErrNoRows) {
			return ErrConcurrentAdministrationUpdate
		}
		if updateErr != nil {
			return updateErr
		}
		return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{
			Type: AcademyCourseLeadReplacedEventType, Subject: string(course.ID),
			OccurredAt: replacement.AssignedAt,
			Payload: administrationEventPayload{
				Operation: "course_lead_replaced", ActorID: actorID,
				CohortID: &course.CohortID, CourseID: &course.ID,
				AssignmentID:         &replacement.ID,
				PreviousAssignmentID: &previous.ID,
				InstructorUserID:     &replacement.InstructorUserID,
			},
		})
	})
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, mapAcademyWriteError("replace academy course lead", err)
	}
	return storedCourse, storedPrevious, storedReplacement, nil
}

func (store *PostgreSQLAdministrationStore) NextCurriculumVersionNumber(
	ctx context.Context,
	courseID CourseID,
) (int, error) {
	if err := store.available(); err != nil {
		return 0, err
	}
	if err := validateCourseID(courseID); err != nil {
		return 0, err
	}
	var number int
	err := store.db.QueryRow(ctx, `
		SELECT COALESCE(MAX(version.version_number), 0) + 1
		FROM academy.courses AS course
		LEFT JOIN academy.curriculum_versions AS version
		  ON version.course_id = course.id
		WHERE course.id = $1::uuid
		GROUP BY course.id`, courseID).Scan(&number)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrCourseNotFound
	}
	if err != nil {
		return 0, mapAcademyReadError("allocate academy curriculum version number", err)
	}
	return number, nil
}

func (store *PostgreSQLAdministrationStore) CreateCurriculumVersion(
	ctx context.Context,
	version CurriculumVersion,
	actorID UserID,
) (CurriculumVersion, error) {
	if err := store.available(); err != nil {
		return CurriculumVersion{}, err
	}
	if err := version.Validate(); err != nil {
		return CurriculumVersion{}, err
	}
	if version.Status != CurriculumVersionStatusDraft || version.CreatedByUserID != actorID {
		return CurriculumVersion{}, invalidField(
			"curriculum_version", "must be a draft owned by the actor",
		)
	}
	var stored CurriculumVersion
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var insertErr error
		stored, insertErr = insertCurriculumVersion(ctx, tx, version)
		if insertErr != nil {
			return insertErr
		}
		if stored.SourceVersionID != nil {
			if cloneErr := cloneCurriculumContent(
				ctx, tx, *stored.SourceVersionID, stored.ID, stored.CreatedAt,
			); cloneErr != nil {
				return cloneErr
			}
		}
		return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{
			Type:    AcademyCurriculumVersionCreatedEventType,
			Subject: string(stored.ID), OccurredAt: stored.CreatedAt,
			Payload: administrationEventPayload{
				Operation: "curriculum_version_created", ActorID: actorID,
				CourseID: &stored.CourseID, CurriculumVersionID: &stored.ID,
				SourceCurriculumVersionID: stored.SourceVersionID,
				Status:                    stored.Status.String(),
			},
		})
	})
	if err != nil {
		return CurriculumVersion{}, mapAcademyWriteError("create academy curriculum version", err)
	}
	return stored, nil
}

func (store *PostgreSQLAdministrationStore) FindCurriculumVersion(
	ctx context.Context,
	id CurriculumVersionID,
) (CurriculumVersion, error) {
	if err := store.available(); err != nil {
		return CurriculumVersion{}, err
	}
	if err := validateCurriculumVersionID(id); err != nil {
		return CurriculumVersion{}, err
	}
	version, err := scanCurriculumVersion(store.db.QueryRow(ctx, `
		SELECT `+curriculumVersionProjection+`
		FROM academy.curriculum_versions
		WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return CurriculumVersion{}, ErrCurriculumVersionNotFound
	}
	if err != nil {
		return CurriculumVersion{}, mapAcademyReadError("find academy curriculum version", err)
	}
	return version, nil
}

func (store *PostgreSQLAdministrationStore) HasCurriculumContent(
	ctx context.Context,
	versionID CurriculumVersionID,
) (bool, error) {
	if err := store.available(); err != nil {
		return false, err
	}
	if err := validateCurriculumVersionID(versionID); err != nil {
		return false, err
	}
	var exists bool
	if err := store.db.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1
		    FROM academy.curriculum_weeks
		    WHERE curriculum_version_id = $1::uuid
		)`, versionID).Scan(&exists); err != nil {
		return false, mapAcademyReadError("check academy curriculum content", err)
	}
	return exists, nil
}

func (store *PostgreSQLAdministrationStore) ListCurriculumVersionsByCourse(
	ctx context.Context,
	courseID CourseID,
	limit int,
) ([]CurriculumVersion, error) {
	if err := store.available(); err != nil {
		return nil, err
	}
	if err := validateCourseID(courseID); err != nil {
		return nil, err
	}
	if err := validateAdministrationListLimit(limit); err != nil {
		return nil, err
	}
	rows, err := store.db.Query(ctx, `
		SELECT `+curriculumVersionProjection+`
		FROM academy.curriculum_versions
		WHERE course_id = $1::uuid
		ORDER BY version_number, id
		LIMIT $2`, courseID, limit)
	if err != nil {
		return nil, mapAcademyReadError("list academy course curriculum versions", err)
	}
	defer rows.Close()
	versions := make([]CurriculumVersion, 0)
	for rows.Next() {
		version, scanErr := scanCurriculumVersion(rows)
		if scanErr != nil {
			return nil, mapAcademyReadError("decode academy curriculum version", scanErr)
		}
		versions = append(versions, version)
	}
	if err := rows.Err(); err != nil {
		return nil, mapAcademyReadError("iterate academy curriculum versions", err)
	}
	return versions, nil
}

func (store *PostgreSQLAdministrationStore) UpdateCurriculumVersion(
	ctx context.Context,
	version CurriculumVersion,
	expectedUpdatedAt time.Time,
	actorID UserID,
) (CurriculumVersion, error) {
	if err := store.available(); err != nil {
		return CurriculumVersion{}, err
	}
	if err := version.Validate(); err != nil {
		return CurriculumVersion{}, err
	}
	if err := validateAdministrationUpdate(version.UpdatedAt, expectedUpdatedAt); err != nil {
		return CurriculumVersion{}, err
	}
	if actorID != version.CreatedByUserID {
		return CurriculumVersion{}, invalidField("actor_id", "must own the curriculum version")
	}
	var stored CurriculumVersion
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var updateErr error
		stored, updateErr = updateCurriculumVersion(ctx, tx, version, expectedUpdatedAt)
		if updateErr != nil {
			return updateErr
		}
		return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{
			Type:    AcademyCurriculumSubmittedEventType,
			Subject: string(stored.ID), OccurredAt: stored.StatusChangedAt,
			Payload: administrationEventPayload{
				Operation: "curriculum_submitted", ActorID: actorID,
				CourseID: &stored.CourseID, CurriculumVersionID: &stored.ID,
				Status: stored.Status.String(),
			},
		})
	})
	if err != nil {
		return CurriculumVersion{}, mapAcademyWriteError("update academy curriculum version", err)
	}
	return stored, nil
}

func (store *PostgreSQLAdministrationStore) ReviewCurriculumVersion(
	ctx context.Context,
	version CurriculumVersion,
	review CurriculumReview,
	expectedUpdatedAt time.Time,
	actorID UserID,
) (CurriculumVersion, CurriculumReview, error) {
	if err := store.available(); err != nil {
		return CurriculumVersion{}, CurriculumReview{}, err
	}
	if err := version.Validate(); err != nil {
		return CurriculumVersion{}, CurriculumReview{}, err
	}
	if err := review.Validate(); err != nil {
		return CurriculumVersion{}, CurriculumReview{}, err
	}
	if err := validateAdministrationUpdate(version.UpdatedAt, expectedUpdatedAt); err != nil {
		return CurriculumVersion{}, CurriculumReview{}, err
	}
	if review.CurriculumVersionID != version.ID || review.ReviewerUserID != actorID ||
		version.LatestReviewID == nil || *version.LatestReviewID != review.ID {
		return CurriculumVersion{}, CurriculumReview{}, invalidField(
			"curriculum_review", "must be the version's latest review by the actor",
		)
	}
	var storedVersion CurriculumVersion
	var storedReview CurriculumReview
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var insertErr error
		storedReview, insertErr = insertCurriculumReview(ctx, tx, review)
		if insertErr != nil {
			return insertErr
		}
		storedVersion, insertErr = updateCurriculumVersion(
			ctx, tx, version, expectedUpdatedAt,
		)
		if insertErr != nil {
			return insertErr
		}
		return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{
			Type:    AcademyCurriculumReviewedEventType,
			Subject: string(storedVersion.ID), OccurredAt: storedReview.DecidedAt,
			Payload: administrationEventPayload{
				Operation: "curriculum_reviewed", ActorID: actorID,
				CourseID:            &storedVersion.CourseID,
				CurriculumVersionID: &storedVersion.ID,
				CurriculumReviewID:  &storedReview.ID,
				Status:              storedVersion.Status.String(),
				Decision:            string(storedReview.Decision),
			},
		})
	})
	if err != nil {
		return CurriculumVersion{}, CurriculumReview{}, mapAcademyWriteError("review academy curriculum version", err)
	}
	return storedVersion, storedReview, nil
}

func (store *PostgreSQLAdministrationStore) FindCurriculumReview(
	ctx context.Context,
	id CurriculumReviewID,
) (CurriculumReview, error) {
	if err := store.available(); err != nil {
		return CurriculumReview{}, err
	}
	if err := validateCurriculumReviewID(id); err != nil {
		return CurriculumReview{}, err
	}
	review, err := scanCurriculumReview(store.db.QueryRow(ctx, `
		SELECT `+curriculumReviewProjection+`
		FROM academy.curriculum_reviews
		WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return CurriculumReview{}, ErrCurriculumReviewNotFound
	}
	if err != nil {
		return CurriculumReview{}, mapAcademyReadError("find academy curriculum review", err)
	}
	return review, nil
}

func (store *PostgreSQLAdministrationStore) ListCurriculumReviewsByVersion(
	ctx context.Context,
	versionID CurriculumVersionID,
	limit int,
) ([]CurriculumReview, error) {
	if err := store.available(); err != nil {
		return nil, err
	}
	if err := validateCurriculumVersionID(versionID); err != nil {
		return nil, err
	}
	if err := validateAdministrationListLimit(limit); err != nil {
		return nil, err
	}
	rows, err := store.db.Query(ctx, `
		SELECT `+curriculumReviewProjection+`
		FROM academy.curriculum_reviews
		WHERE curriculum_version_id = $1::uuid
		ORDER BY decided_at, id
		LIMIT $2`, versionID, limit)
	if err != nil {
		return nil, mapAcademyReadError("list academy curriculum reviews", err)
	}
	defer rows.Close()
	reviews := make([]CurriculumReview, 0)
	for rows.Next() {
		review, scanErr := scanCurriculumReview(rows)
		if scanErr != nil {
			return nil, mapAcademyReadError("decode academy curriculum review", scanErr)
		}
		reviews = append(reviews, review)
	}
	if err := rows.Err(); err != nil {
		return nil, mapAcademyReadError("iterate academy curriculum reviews", err)
	}
	return reviews, nil
}

func (store *PostgreSQLAdministrationStore) available() error {
	if store == nil || store.db == nil {
		return ErrAcademyRepositoryUnavailable
	}
	return nil
}

func insertCourse(
	ctx context.Context,
	tx database.Transaction,
	course Course,
) (Course, error) {
	return scanCourse(tx.QueryRow(ctx, `
		INSERT INTO academy.courses (
		    id, cohort_id, lead_instructor_assignment_id,
		    code, name, description, tuition_amount_minor,
		    installment_enabled, installment_initial_amount_minor, installment_count,
		    installment_interval_days, installment_grace_days,
		    status, status_changed_at,
		    published_curriculum_version_id, published_at, archived_at,
		    created_at, updated_at
		) VALUES (
		    $1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7,
		    $8, $9, $10, $11, $12,
		    $13, $14, $15::uuid, $16, $17, $18, $19
		)
		RETURNING `+courseProjection,
		course.ID, course.CohortID, course.LeadInstructorAssignmentID,
		course.Code, course.Name, course.Description, course.TuitionAmountMinor,
		course.InstallmentTerms.Enabled, nullableInstallmentAmount(course.InstallmentTerms),
		nullableInstallmentCount(course.InstallmentTerms), nullableInstallmentInterval(course.InstallmentTerms),
		nullableInstallmentGrace(course.InstallmentTerms), course.Status,
		course.StatusChangedAt, course.PublishedCurriculumVersionID,
		course.PublishedAt, course.ArchivedAt, course.CreatedAt, course.UpdatedAt,
	))
}

func nullableInstallmentAmount(terms CourseInstallmentTerms) any {
	if !terms.Enabled {
		return nil
	}
	return terms.InitialAmountMinor
}

func nullableInstallmentCount(terms CourseInstallmentTerms) any {
	if !terms.Enabled {
		return nil
	}
	return terms.Count
}

func nullableInstallmentInterval(terms CourseInstallmentTerms) any {
	if !terms.Enabled {
		return nil
	}
	return terms.IntervalDays
}

func nullableInstallmentGrace(terms CourseInstallmentTerms) any {
	if !terms.Enabled {
		return nil
	}
	return terms.GraceDays
}

func lockCohortStatus(
	ctx context.Context,
	tx database.Transaction,
	cohortID CohortID,
) (CohortStatus, error) {
	var status string
	err := tx.QueryRow(ctx, `
		SELECT status
		FROM academy.cohorts
		WHERE id = $1::uuid
		FOR UPDATE`, cohortID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrCohortNotFound
	}
	if err != nil {
		return "", err
	}
	candidate := CohortStatus(status)
	if !candidate.valid() {
		return "", fmt.Errorf("decode academy cohort status: %w", ErrInvalidModel)
	}
	return candidate, nil
}

func lockCohortStatusForUpdate(
	ctx context.Context,
	tx database.Transaction,
	cohortID CohortID,
	expectedUpdatedAt time.Time,
) (CohortStatus, error) {
	var status string
	err := tx.QueryRow(ctx, `
		SELECT status
		FROM academy.cohorts
		WHERE id = $1::uuid AND updated_at = $2
		FOR UPDATE`, cohortID, expectedUpdatedAt).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrConcurrentAdministrationUpdate
	}
	if err != nil {
		return "", err
	}
	candidate := CohortStatus(status)
	if !candidate.valid() {
		return "", fmt.Errorf("decode academy cohort status: %w", ErrInvalidModel)
	}
	return candidate, nil
}

func updateCourse(
	ctx context.Context,
	tx database.Transaction,
	course Course,
	expectedUpdatedAt time.Time,
) (Course, error) {
	stored, err := scanCourse(tx.QueryRow(ctx, `
		UPDATE academy.courses
		SET status = $2, status_changed_at = $3,
		    published_curriculum_version_id = $4::uuid,
		    published_at = $5, archived_at = $6, updated_at = $7, applications_open = $13
		WHERE id = $1::uuid
		  AND cohort_id = $8::uuid
		  AND lead_instructor_assignment_id = $9::uuid
		  AND code = $10
		  AND created_at = $11
		  AND updated_at = $12
		RETURNING `+courseProjection,
		course.ID, course.Status, course.StatusChangedAt,
		course.PublishedCurriculumVersionID, course.PublishedAt,
		course.ArchivedAt, course.UpdatedAt, course.CohortID,
		course.LeadInstructorAssignmentID, course.Code, course.CreatedAt,
		expectedUpdatedAt, course.ApplicationsOpen,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Course{}, ErrConcurrentAdministrationUpdate
	}
	return stored, err
}

func insertInstructorAssignment(
	ctx context.Context,
	tx database.Transaction,
	assignment CourseInstructorAssignment,
) (CourseInstructorAssignment, error) {
	return scanInstructorAssignment(tx.QueryRow(ctx, `
		INSERT INTO academy.course_instructor_assignments (
		    id, course_id, instructor_user_id, role,
		    assigned_by_user_id, assigned_at,
		    revoked_by_user_id, revocation_reason, revoked_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5::uuid, $6, $7::uuid, $8, $9)
		RETURNING `+instructorAssignmentProjection,
		assignment.ID, assignment.CourseID, assignment.InstructorUserID,
		assignment.Role, assignment.AssignedByUserID, assignment.AssignedAt,
		assignment.RevokedByUserID, nullableReason(assignment.RevocationReason),
		assignment.RevokedAt,
	))
}

func insertCurriculumVersion(
	ctx context.Context,
	tx database.Transaction,
	version CurriculumVersion,
) (CurriculumVersion, error) {
	return scanCurriculumVersion(tx.QueryRow(ctx, `
		INSERT INTO academy.curriculum_versions (
		    id, course_id, version_number, source_version_id,
		    created_by_user_id, status, status_changed_at,
		    submitted_at, latest_review_id, approved_at, created_at, updated_at
		) VALUES (
		    $1::uuid, $2::uuid, $3, $4::uuid, $5::uuid, $6, $7,
		    $8, $9::uuid, $10, $11, $12
		)
		RETURNING `+curriculumVersionProjection,
		version.ID, version.CourseID, version.VersionNumber,
		version.SourceVersionID, version.CreatedByUserID, version.Status,
		version.StatusChangedAt, version.SubmittedAt, version.LatestReviewID,
		version.ApprovedAt, version.CreatedAt, version.UpdatedAt,
	))
}

func cloneCurriculumContent(
	ctx context.Context,
	tx database.Transaction,
	sourceVersionID CurriculumVersionID,
	targetVersionID CurriculumVersionID,
	createdAt time.Time,
) error {
	source, err := findCurriculumContent(ctx, tx, sourceVersionID)
	if err != nil {
		return err
	}
	weeks := make([]CurriculumWeek, 0, len(source.Weeks))
	for _, sourceWeek := range source.Weeks {
		weekID := CurriculumWeekID(uuid.NewString())
		materials := make([]CurriculumMaterial, 0, len(sourceWeek.Materials))
		for _, sourceMaterial := range sourceWeek.Materials {
			material, materialErr := NewCurriculumMaterial(
				CurriculumMaterialID(uuid.NewString()), weekID,
				sourceMaterial.Position,
				CurriculumMaterialDraft{
					Kind: sourceMaterial.Kind, Title: sourceMaterial.Title,
					URL: sourceMaterial.URL, Description: sourceMaterial.Description,
				},
				createdAt,
			)
			if materialErr != nil {
				return materialErr
			}
			materials = append(materials, material)
		}
		week, weekErr := NewCurriculumWeek(
			weekID, targetVersionID, sourceWeek.Position,
			sourceWeek.Title, sourceWeek.Summary, materials, createdAt,
		)
		if weekErr != nil {
			return weekErr
		}
		weeks = append(weeks, week)
	}
	cloned, err := NewCurriculumContent(targetVersionID, weeks, createdAt)
	if err != nil {
		return err
	}
	return insertCurriculumContent(ctx, tx, cloned)
}

func updateCurriculumVersion(
	ctx context.Context,
	tx database.Transaction,
	version CurriculumVersion,
	expectedUpdatedAt time.Time,
) (CurriculumVersion, error) {
	stored, err := scanCurriculumVersion(tx.QueryRow(ctx, `
		UPDATE academy.curriculum_versions
		SET status = $2, status_changed_at = $3, submitted_at = $4,
		    latest_review_id = $5::uuid, approved_at = $6, updated_at = $7
		WHERE id = $1::uuid
		  AND course_id = $8::uuid
		  AND version_number = $9
		  AND source_version_id IS NOT DISTINCT FROM $10::uuid
		  AND created_by_user_id = $11::uuid
		  AND created_at = $12
		  AND updated_at = $13
		RETURNING `+curriculumVersionProjection,
		version.ID, version.Status, version.StatusChangedAt,
		version.SubmittedAt, version.LatestReviewID, version.ApprovedAt,
		version.UpdatedAt, version.CourseID, version.VersionNumber,
		version.SourceVersionID, version.CreatedByUserID, version.CreatedAt,
		expectedUpdatedAt,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return CurriculumVersion{}, ErrConcurrentAdministrationUpdate
	}
	return stored, err
}

func insertCurriculumReview(
	ctx context.Context,
	tx database.Transaction,
	review CurriculumReview,
) (CurriculumReview, error) {
	return scanCurriculumReview(tx.QueryRow(ctx, `
		INSERT INTO academy.curriculum_reviews (
		    id, curriculum_version_id, decision,
		    reviewer_user_id, feedback, decided_at
		) VALUES ($1::uuid, $2::uuid, $3, $4::uuid, $5, $6)
		RETURNING `+curriculumReviewProjection,
		review.ID, review.CurriculumVersionID, review.Decision,
		review.ReviewerUserID, review.Feedback, review.DecidedAt,
	))
}

func scanCohort(row pgx.Row) (Cohort, error) {
	var id, status string
	var cohort Cohort
	if err := row.Scan(
		&id, &cohort.Code, &cohort.Name, &cohort.Description, &status,
		&cohort.Capacity, &cohort.ApplicationsOpenAt,
		&cohort.ApplicationsCloseAt, &cohort.StartsAt, &cohort.EndsAt,
		&cohort.StatusChangedAt, &cohort.CompletedAt, &cohort.CancelledAt,
		&cohort.CreatedAt, &cohort.UpdatedAt,
	); err != nil {
		return Cohort{}, err
	}
	cohort.ID = CohortID(id)
	cohort.Status = CohortStatus(status)
	if err := cohort.Validate(); err != nil {
		return Cohort{}, fmt.Errorf("decode academy cohort: %w", err)
	}
	return cohort, nil
}

func scanCourse(row pgx.Row) (Course, error) {
	var id, cohortID, leadID, status string
	var publishedCurriculumID *string
	var initialAmount *int64
	var count, interval, grace *int
	var course Course
	if err := row.Scan(
		&id, &cohortID, &leadID, &course.Code, &course.Name,
		&course.Description, &course.TuitionAmountMinor, &course.InstallmentTerms.Enabled,
		&initialAmount, &count, &interval, &grace, &status, &course.StatusChangedAt,
		&publishedCurriculumID, &course.PublishedAt, &course.ArchivedAt,
		&course.CreatedAt, &course.UpdatedAt, &course.ApplicationsOpen,
	); err != nil {
		return Course{}, err
	}
	course.ID = CourseID(id)
	course.CohortID = CohortID(cohortID)
	course.LeadInstructorAssignmentID = CourseInstructorAssignmentID(leadID)
	course.Status = CourseStatus(status)
	if course.InstallmentTerms.Enabled && initialAmount != nil && count != nil && interval != nil && grace != nil {
		course.InstallmentTerms.InitialAmountMinor = *initialAmount
		course.InstallmentTerms.Count = *count
		course.InstallmentTerms.IntervalDays = *interval
		course.InstallmentTerms.GraceDays = *grace
	}
	if publishedCurriculumID != nil {
		value := CurriculumVersionID(*publishedCurriculumID)
		course.PublishedCurriculumVersionID = &value
	}
	if err := course.Validate(); err != nil {
		return Course{}, fmt.Errorf("decode academy course: %w", err)
	}
	return course, nil
}

func scanInstructorAssignment(row pgx.Row) (CourseInstructorAssignment, error) {
	var id, courseID, instructorID, role, assignedBy string
	var revokedBy, revocationReason *string
	var assignment CourseInstructorAssignment
	if err := row.Scan(
		&id, &courseID, &instructorID, &role, &assignedBy,
		&assignment.AssignedAt, &revokedBy, &revocationReason,
		&assignment.RevokedAt,
	); err != nil {
		return CourseInstructorAssignment{}, err
	}
	assignment.ID = CourseInstructorAssignmentID(id)
	assignment.CourseID = CourseID(courseID)
	assignment.InstructorUserID = UserID(instructorID)
	assignment.Role = CourseInstructorRole(role)
	assignment.AssignedByUserID = UserID(assignedBy)
	if revokedBy != nil {
		value := UserID(*revokedBy)
		assignment.RevokedByUserID = &value
	}
	if revocationReason != nil {
		assignment.RevocationReason = *revocationReason
	}
	if err := assignment.Validate(); err != nil {
		return CourseInstructorAssignment{}, fmt.Errorf("decode academy instructor assignment: %w", err)
	}
	return assignment, nil
}

func scanCurriculumVersion(row pgx.Row) (CurriculumVersion, error) {
	var id, courseID, createdBy, status string
	var sourceID, latestReviewID *string
	var version CurriculumVersion
	if err := row.Scan(
		&id, &courseID, &version.VersionNumber, &sourceID, &createdBy,
		&status, &version.StatusChangedAt, &version.SubmittedAt,
		&latestReviewID, &version.ApprovedAt, &version.CreatedAt,
		&version.UpdatedAt,
	); err != nil {
		return CurriculumVersion{}, err
	}
	version.ID = CurriculumVersionID(id)
	version.CourseID = CourseID(courseID)
	version.CreatedByUserID = UserID(createdBy)
	version.Status = CurriculumVersionStatus(status)
	if sourceID != nil {
		value := CurriculumVersionID(*sourceID)
		version.SourceVersionID = &value
	}
	if latestReviewID != nil {
		value := CurriculumReviewID(*latestReviewID)
		version.LatestReviewID = &value
	}
	if err := version.Validate(); err != nil {
		return CurriculumVersion{}, fmt.Errorf("decode academy curriculum version: %w", err)
	}
	return version, nil
}

func scanCurriculumReview(row pgx.Row) (CurriculumReview, error) {
	var id, versionID, decision, reviewerID string
	var review CurriculumReview
	if err := row.Scan(
		&id, &versionID, &decision, &reviewerID,
		&review.Feedback, &review.DecidedAt,
	); err != nil {
		return CurriculumReview{}, err
	}
	review.ID = CurriculumReviewID(id)
	review.CurriculumVersionID = CurriculumVersionID(versionID)
	review.Decision = CurriculumReviewDecision(decision)
	review.ReviewerUserID = UserID(reviewerID)
	if err := review.Validate(); err != nil {
		return CurriculumReview{}, fmt.Errorf("decode academy curriculum review: %w", err)
	}
	return review, nil
}

func validateAdministrationUpdate(updatedAt, expectedUpdatedAt time.Time) error {
	if expectedUpdatedAt.IsZero() {
		return invalidField("expected_updated_at", "is required")
	}
	if !updatedAt.After(expectedUpdatedAt) {
		return invalidField("updated_at", "must follow expected_updated_at")
	}
	return nil
}

func validateAdministrationListLimit(limit int) error {
	if limit < 1 || limit > 100 {
		return invalidField("list_limit", "must be between 1 and 100")
	}
	return nil
}

func mapAcademyReadError(operation string, err error) error {
	if err == nil {
		return nil
	}
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		return sanitizedAcademyPostgreSQLError(operation, pgError)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func mapAcademyWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrConcurrentAdministrationUpdate) ||
		errors.Is(err, ErrInvalidModel) || errors.Is(err, ErrInvalidTransition) {
		return err
	}
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) {
		return fmt.Errorf("%s: %w", operation, err)
	}
	if pgError.Code == "23505" {
		switch pgError.ConstraintName {
		case "cohorts_pkey":
			return fmt.Errorf("%s: %w", operation, ErrCohortAlreadyExists)
		case "cohorts_code_key":
			return fmt.Errorf("%s: %w", operation, ErrCohortCodeAlreadyExists)
		case "courses_pkey":
			return fmt.Errorf("%s: %w", operation, ErrCourseAlreadyExists)
		case "courses_cohort_code_key":
			return fmt.Errorf("%s: %w", operation, ErrCourseCodeAlreadyExists)
		case "course_instructor_assignments_pkey", "uq_course_instructors_active_lead":
			return fmt.Errorf("%s: %w", operation, ErrInstructorAssignmentAlreadyExists)
		case "curriculum_versions_pkey":
			return fmt.Errorf("%s: %w", operation, ErrCurriculumVersionAlreadyExists)
		case "curriculum_versions_course_number_key":
			return fmt.Errorf("%s: %w", operation, ErrCurriculumVersionNumberExists)
		case "curriculum_reviews_pkey":
			return fmt.Errorf("%s: %w", operation, ErrCurriculumReviewAlreadyExists)
		}
	}
	if pgError.Code == "23503" {
		switch pgError.ConstraintName {
		case "courses_cohort_fk":
			return fmt.Errorf("%s: %w", operation, ErrCohortNotFound)
		case "course_instructor_assignments_course_fk", "curriculum_versions_course_fk":
			return fmt.Errorf("%s: %w", operation, ErrCourseNotFound)
		case "curriculum_versions_source_fk":
			return fmt.Errorf("%s: %w", operation, ErrCurriculumVersionNotFound)
		}
	}
	if pgError.Code == "23514" || pgError.Code == "23503" || pgError.Code == "23505" {
		return fmt.Errorf("%s: %w (PostgreSQL code %s)", operation, ErrAdministrationConflict, pgError.Code)
	}
	return sanitizedAcademyPostgreSQLError(operation, pgError)
}

func sanitizedAcademyPostgreSQLError(
	operation string,
	err *pgconn.PgError,
) error {
	return fmt.Errorf(
		"%s: %w (PostgreSQL code %s)",
		operation,
		ErrAcademyRepositoryFailure,
		err.Code,
	)
}

type administrationEvent struct {
	Type       string
	Subject    string
	OccurredAt time.Time
	Payload    administrationEventPayload
}

type administrationEventPayload struct {
	Operation                 string                          `json:"operation"`
	ActorID                   UserID                          `json:"actorId"`
	CohortID                  *CohortID                       `json:"cohortId,omitempty"`
	CourseID                  *CourseID                       `json:"courseId,omitempty"`
	AssignmentID              *CourseInstructorAssignmentID   `json:"assignmentId,omitempty"`
	PreviousAssignmentID      *CourseInstructorAssignmentID   `json:"previousAssignmentId,omitempty"`
	InstructorUserID          *UserID                         `json:"instructorUserId,omitempty"`
	CurriculumVersionID       *CurriculumVersionID            `json:"curriculumVersionId,omitempty"`
	SourceCurriculumVersionID *CurriculumVersionID            `json:"sourceCurriculumVersionId,omitempty"`
	CurriculumReviewID        *CurriculumReviewID             `json:"curriculumReviewId,omitempty"`
	Status                    string                          `json:"status,omitempty"`
	Role                      string                          `json:"role,omitempty"`
	Decision                  string                          `json:"decision,omitempty"`
	WeekCount                 int                             `json:"weekCount,omitempty"`
	MaterialCount             int                             `json:"materialCount,omitempty"`
	ClassSessionID            *ClassSessionID                 `json:"classSessionId,omitempty"`
	CurriculumWeekID          *CurriculumWeekID               `json:"curriculumWeekId,omitempty"`
	SessionRecordingID        *SessionRecordingID             `json:"sessionRecordingId,omitempty"`
	AttendanceRecordID        *AttendanceRecordID             `json:"attendanceRecordId,omitempty"`
	EnrollmentID              *EnrollmentID                   `json:"enrollmentId,omitempty"`
	UserID                    *UserID                         `json:"userId,omitempty"`
	AcademyAssignmentID       *AssignmentID                   `json:"academyAssignmentId,omitempty"`
	AssignmentSubmissionID    *AssignmentSubmissionID         `json:"assignmentSubmissionId,omitempty"`
	AssignmentRevisionID      *AssignmentSubmissionRevisionID `json:"assignmentRevisionId,omitempty"`
	AssignmentGradeID         *AssignmentGradeID              `json:"assignmentGradeId,omitempty"`
	RevisionNumber            int                             `json:"revisionNumber,omitempty"`
	Score                     *int                            `json:"score,omitempty"`
	BreakItLabID              *BreakItLabID                   `json:"labId,omitempty"`
	LabSubmissionID           *LabSubmissionID                `json:"labSubmissionId,omitempty"`
	LabRevisionID             *LabSubmissionRevisionID        `json:"labRevisionId,omitempty"`
	LabReviewID               *LabSubmissionReviewID          `json:"labReviewId,omitempty"`
	LabWinnerID               *LabWinnerID                    `json:"labWinnerId,omitempty"`
	DiscussionThreadID        *DiscussionThreadID             `json:"discussionThreadId,omitempty"`
	DiscussionReplyID         *DiscussionReplyID              `json:"discussionReplyId,omitempty"`
	DiscussionReactionID      *DiscussionReactionID           `json:"discussionReactionId,omitempty"`
	DiscussionEndorsementID   *DiscussionEndorsementID        `json:"discussionEndorsementId,omitempty"`
	DisciplinaryActionID      *DisciplinaryActionID           `json:"disciplinaryActionId,omitempty"`
	DisciplinaryActionType    string                          `json:"disciplinaryActionType,omitempty"`
	CapstoneID                *CapstoneID                     `json:"capstoneId,omitempty"`
	CapstoneRevisionID        *CapstoneRevisionID             `json:"capstoneRevisionId,omitempty"`
	CapstoneReviewID          *CapstoneReviewID               `json:"capstoneReviewId,omitempty"`
	GraduationID              *GraduationID                   `json:"graduationId,omitempty"`
	AlumniProfileID           *AlumniProfileID                `json:"alumniProfileId,omitempty"`
}

func enqueueAcademyAdministrationEvent(
	ctx context.Context,
	tx database.Transaction,
	event administrationEvent,
) error {
	encoded, err := json.Marshal(event.Payload)
	if err != nil {
		return fmt.Errorf("encode academy administration event: %w", err)
	}
	if _, err := outbox.NewRepository(tx).Enqueue(ctx, outbox.Event{
		Type: event.Type, Version: academyAdministrationEventVersion,
		Source: academyAdministrationEventSource, Subject: event.Subject,
		Payload: encoded, OccurredAt: event.OccurredAt,
	}); err != nil {
		return fmt.Errorf("enqueue academy administration event: %w", err)
	}
	return nil
}

func enqueueInstructorAssignedEvent(
	ctx context.Context,
	tx database.Transaction,
	assignment CourseInstructorAssignment,
	actorID UserID,
) error {
	return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{
		Type:    AcademyCourseInstructorAssignedEventType,
		Subject: string(assignment.CourseID), OccurredAt: assignment.AssignedAt,
		Payload: administrationEventPayload{
			Operation: "course_instructor_assigned", ActorID: actorID,
			CourseID: &assignment.CourseID, AssignmentID: &assignment.ID,
			InstructorUserID: &assignment.InstructorUserID,
			Role:             string(assignment.Role),
		},
	})
}

func nullableReason(value string) any {
	if value == "" {
		return nil
	}
	return value
}
