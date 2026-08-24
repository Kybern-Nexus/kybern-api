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
	AcademyCapstoneSubmittedEventType        = "academy.capstone.submitted.v1"
	AcademyCapstoneReviewedEventType         = "academy.capstone.reviewed.v1"
	AcademyGraduationApprovedEventType       = "academy.graduation.approved.v1"
	AcademyAlumniProfileUnpublishedEventType = "academy.alumni.unpublished.v1"
)

const capstoneProjection = `id::text,enrollment_id::text,cohort_id::text,course_id::text,user_id::text,title,description,architecture_diagram_url,live_demo_url,repository_url,linkedin_url,github_url,status,revision_count,current_revision_id::text,submitted_at,reviewed_at,created_at,updated_at`
const alumniProjection = `id::text,graduation_id::text,enrollment_id::text,cohort_id::text,course_id::text,user_id::text,slug,display_name,cohort_name,course_name,capstone_title,capstone_description,architecture_diagram_url,live_demo_url,repository_url,linkedin_url,github_url,status,unpublished_reason,unpublished_by_user_id::text,unpublished_at,created_at,updated_at`
const graduationProjection = `id::text,capstone_id::text,revision_id::text,enrollment_id::text,cohort_id::text,course_id::text,user_id::text,approved_by_user_id::text,approved_at`

type PostgreSQLCapstoneStore struct {
	db          AdministrationDatabase
	enrollments *PostgreSQLApplicationEnrollmentStore
}

func NewPostgreSQLCapstoneStore(db AdministrationDatabase) *PostgreSQLCapstoneStore {
	return &PostgreSQLCapstoneStore{db: db, enrollments: NewPostgreSQLApplicationEnrollmentStore(db)}
}
func NewPostgreSQLCapstoneService(db AdministrationDatabase, authorizer AdministrationAuthorizer) (*CapstoneService, error) {
	if db == nil {
		return nil, ErrCapstoneUnavailable
	}
	return NewCapstoneService(NewPostgreSQLCapstoneStore(db), authorizer, randomAcademyIDGenerator{}, utcAdministrationClock{})
}

func (store *PostgreSQLCapstoneStore) FindEnrollment(ctx context.Context, id EnrollmentID) (Enrollment, error) {
	return store.enrollments.FindEnrollment(ctx, id)
}

func (store *PostgreSQLCapstoneStore) FindCapstoneByEnrollment(ctx context.Context, id EnrollmentID) (Capstone, error) {
	value, err := scanCapstone(store.db.QueryRow(ctx, `SELECT `+capstoneProjection+` FROM academy.capstones WHERE enrollment_id=$1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Capstone{}, ErrCapstoneNotFound
	}
	if err != nil {
		return Capstone{}, mapCapstoneError("find capstone by enrollment", err)
	}
	return store.withHistory(ctx, value)
}

func (store *PostgreSQLCapstoneStore) FindCapstone(ctx context.Context, id CapstoneID) (Capstone, error) {
	value, err := scanCapstone(store.db.QueryRow(ctx, `SELECT `+capstoneProjection+` FROM academy.capstones WHERE id=$1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Capstone{}, ErrCapstoneNotFound
	}
	if err != nil {
		return Capstone{}, mapCapstoneError("find capstone", err)
	}
	return store.withHistory(ctx, value)
}

func (store *PostgreSQLCapstoneStore) CreateCapstone(ctx context.Context, value Capstone) (Capstone, error) {
	if err := value.Validate(); err != nil {
		return Capstone{}, err
	}
	stored, err := scanCapstone(store.db.QueryRow(ctx, `INSERT INTO academy.capstones (id,enrollment_id,cohort_id,course_id,user_id,title,description,architecture_diagram_url,live_demo_url,repository_url,linkedin_url,github_url,status,revision_count,current_revision_id,submitted_at,reviewed_at,created_at,updated_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15::uuid,$16,$17,$18,$19) RETURNING `+capstoneProjection, capstoneArgs(value)...))
	if err != nil {
		return Capstone{}, mapCapstoneWriteError("create capstone", err)
	}
	return stored, nil
}

func (store *PostgreSQLCapstoneStore) UpdateCapstoneDraft(ctx context.Context, value Capstone, expected time.Time) (Capstone, error) {
	stored, err := scanCapstone(store.db.QueryRow(ctx, `UPDATE academy.capstones SET title=$2,description=$3,architecture_diagram_url=$4,live_demo_url=$5,repository_url=$6,linkedin_url=$7,github_url=$8,updated_at=$9 WHERE id=$1::uuid AND updated_at=$10 AND status IN ('draft','changes_requested') RETURNING `+capstoneProjection, value.ID, value.Title, value.Description, value.ArchitectureDiagramURL, value.LiveDemoURL, value.RepositoryURL, value.LinkedInURL, value.GitHubURL, value.UpdatedAt, expected))
	if errors.Is(err, pgx.ErrNoRows) {
		return Capstone{}, ErrConcurrentCapstoneUpdate
	}
	if err != nil {
		return Capstone{}, mapCapstoneWriteError("update capstone draft", err)
	}
	return stored, nil
}

func (store *PostgreSQLCapstoneStore) SubmitCapstone(ctx context.Context, value Capstone, revision CapstoneRevision, expected time.Time) (Capstone, error) {
	var stored Capstone
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `INSERT INTO academy.capstone_revisions (id,capstone_id,revision_number,title,description,architecture_diagram_url,live_demo_url,repository_url,linkedin_url,github_url,submitted_at) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, revision.ID, revision.CapstoneID, revision.RevisionNumber, revision.Title, revision.Description, revision.ArchitectureDiagramURL, revision.LiveDemoURL, revision.RepositoryURL, revision.LinkedInURL, revision.GitHubURL, revision.SubmittedAt); err != nil {
			return err
		}
		var err error
		stored, err = scanCapstone(tx.QueryRow(ctx, `UPDATE academy.capstones SET status=$2,revision_count=$3,current_revision_id=$4::uuid,submitted_at=$5,reviewed_at=NULL,updated_at=$5 WHERE id=$1::uuid AND updated_at=$6 AND status IN ('draft','changes_requested') RETURNING `+capstoneProjection, value.ID, value.Status, value.RevisionCount, value.CurrentRevisionID, value.UpdatedAt, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentCapstoneUpdate
		}
		if err != nil {
			return err
		}
		return enqueueCapstoneEvent(ctx, tx, stored, AcademyCapstoneSubmittedEventType, "capstone_submitted", stored.UserID, nil, stored.UpdatedAt)
	})
	if err != nil {
		return Capstone{}, mapCapstoneWriteError("submit capstone", err)
	}
	stored.Revisions = []CapstoneRevision{revision}
	return stored, nil
}

func (store *PostgreSQLCapstoneStore) ListSubmittedCapstones(ctx context.Context, limit, offset int) ([]Capstone, int, error) {
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.capstones WHERE status='submitted'`).Scan(&total); err != nil {
		return nil, 0, mapCapstoneError("count submitted capstones", err)
	}
	rows, err := store.db.Query(ctx, `SELECT `+capstoneProjection+` FROM academy.capstones WHERE status='submitted' ORDER BY submitted_at,id LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, 0, mapCapstoneError("list submitted capstones", err)
	}
	defer rows.Close()
	items := make([]Capstone, 0, limit)
	for rows.Next() {
		value, scanErr := scanCapstone(rows)
		if scanErr != nil {
			return nil, 0, mapCapstoneError("decode capstone", scanErr)
		}
		items = append(items, value)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, mapCapstoneError("iterate capstones", err)
	}
	return items, total, nil
}

func (store *PostgreSQLCapstoneStore) ReviewCapstone(ctx context.Context, value Capstone, review CapstoneReview, expected time.Time) (Capstone, error) {
	var stored Capstone
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `INSERT INTO academy.capstone_reviews (id,capstone_id,revision_id,reviewer_user_id,decision,feedback,decided_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7)`, review.ID, review.CapstoneID, review.RevisionID, review.ReviewerUserID, review.Decision, review.Feedback, review.DecidedAt); err != nil {
			return err
		}
		var err error
		stored, err = scanCapstone(tx.QueryRow(ctx, `UPDATE academy.capstones SET status=$2,reviewed_at=$3,updated_at=$3 WHERE id=$1::uuid AND updated_at=$4 AND status='submitted' AND current_revision_id=$5::uuid RETURNING `+capstoneProjection, value.ID, value.Status, value.UpdatedAt, expected, review.RevisionID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentCapstoneUpdate
		}
		if err != nil {
			return err
		}
		return enqueueCapstoneEvent(ctx, tx, stored, AcademyCapstoneReviewedEventType, "capstone_reviewed", review.ReviewerUserID, &review, review.DecidedAt)
	})
	if err != nil {
		return Capstone{}, mapCapstoneWriteError("review capstone", err)
	}
	stored.Reviews = []CapstoneReview{review}
	return stored, nil
}

func (store *PostgreSQLCapstoneStore) GraduationProfileContext(ctx context.Context, id EnrollmentID) (GraduationProfileContext, error) {
	var value GraduationProfileContext
	err := store.db.QueryRow(ctx, `SELECT profile.first_name||' '||profile.last_name,cohort.name,course.name FROM academy.enrollments enrollment JOIN academy.applications application ON application.id=enrollment.application_id JOIN academy.application_profiles profile ON profile.application_id=application.id JOIN academy.cohorts cohort ON cohort.id=enrollment.cohort_id JOIN academy.courses course ON course.id=enrollment.course_id WHERE enrollment.id=$1::uuid`, id).Scan(&value.DisplayName, &value.CohortName, &value.CourseName)
	if errors.Is(err, pgx.ErrNoRows) {
		return GraduationProfileContext{}, ErrEnrollmentNotFound
	}
	return value, mapCapstoneError("load graduation profile context", err)
}

func (store *PostgreSQLCapstoneStore) ApproveGraduation(ctx context.Context, value Capstone, review CapstoneReview, enrollment Enrollment, graduation Graduation, alumni AlumniProfile, expectedCapstone, expectedEnrollment time.Time) (Capstone, Graduation, AlumniProfile, error) {
	var stored Capstone
	var storedGraduation Graduation
	var storedAlumni AlumniProfile
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var status string
		var lockID *string
		if err := tx.QueryRow(ctx, `SELECT status,payment_lock_id::text FROM academy.enrollments WHERE id=$1::uuid AND updated_at=$2 FOR UPDATE`, enrollment.ID, expectedEnrollment).Scan(&status, &lockID); errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentCapstoneUpdate
		} else if err != nil {
			return err
		}
		if EnrollmentStatus(status) != EnrollmentStatusActive || lockID != nil {
			return ErrCapstoneConflict
		}
		if _, err := tx.Exec(ctx, `INSERT INTO academy.capstone_reviews (id,capstone_id,revision_id,reviewer_user_id,decision,feedback,decided_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7)`, review.ID, review.CapstoneID, review.RevisionID, review.ReviewerUserID, review.Decision, review.Feedback, review.DecidedAt); err != nil {
			return err
		}
		var err error
		stored, err = scanCapstone(tx.QueryRow(ctx, `UPDATE academy.capstones SET status='approved',reviewed_at=$2,updated_at=$2 WHERE id=$1::uuid AND updated_at=$3 AND status='submitted' AND current_revision_id=$4::uuid RETURNING `+capstoneProjection, value.ID, value.UpdatedAt, expectedCapstone, review.RevisionID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentCapstoneUpdate
		}
		if err != nil {
			return err
		}
		if _, err := updateDisciplineEnrollment(ctx, tx, enrollment, expectedEnrollment); err != nil {
			return err
		}
		storedGraduation, err = scanGraduation(tx.QueryRow(ctx, `INSERT INTO academy.graduations (id,capstone_id,revision_id,enrollment_id,cohort_id,course_id,user_id,approved_by_user_id,approved_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6::uuid,$7::uuid,$8::uuid,$9) RETURNING `+graduationProjection, graduation.ID, graduation.CapstoneID, graduation.RevisionID, graduation.EnrollmentID, graduation.CohortID, graduation.CourseID, graduation.UserID, graduation.ApprovedByUserID, graduation.ApprovedAt))
		if err != nil {
			return err
		}
		storedAlumni, err = scanAlumni(tx.QueryRow(ctx, `INSERT INTO academy.alumni_profiles (id,graduation_id,enrollment_id,cohort_id,course_id,user_id,slug,display_name,cohort_name,course_name,capstone_title,capstone_description,architecture_diagram_url,live_demo_url,repository_url,linkedin_url,github_url,status,unpublished_reason,unpublished_by_user_id,unpublished_at,created_at,updated_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6::uuid,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,'',NULL,NULL,$19,$19) RETURNING `+alumniProjection, alumni.ID, alumni.GraduationID, alumni.EnrollmentID, alumni.CohortID, alumni.CourseID, alumni.UserID, alumni.Slug, alumni.DisplayName, alumni.CohortName, alumni.CourseName, alumni.CapstoneTitle, alumni.CapstoneDescription, alumni.ArchitectureDiagramURL, alumni.LiveDemoURL, alumni.RepositoryURL, alumni.LinkedInURL, alumni.GitHubURL, alumni.Status, alumni.CreatedAt))
		if err != nil {
			return err
		}
		if err := enqueueDisciplineEnrollmentStatus(ctx, tx, enrollment, graduation.ApprovedByUserID); err != nil {
			return err
		}
		if err := enqueueCapstoneEvent(ctx, tx, stored, AcademyCapstoneReviewedEventType, "capstone_reviewed", review.ReviewerUserID, &review, review.DecidedAt); err != nil {
			return err
		}
		return enqueueGraduationEvent(ctx, tx, storedGraduation, storedAlumni)
	})
	if err != nil {
		return Capstone{}, Graduation{}, AlumniProfile{}, mapCapstoneWriteError("approve graduation", err)
	}
	return stored, storedGraduation, storedAlumni, nil
}

func (store *PostgreSQLCapstoneStore) ListPublishedAlumni(ctx context.Context, limit, offset int) ([]AlumniProfile, int, error) {
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.alumni_profiles WHERE status='published'`).Scan(&total); err != nil {
		return nil, 0, mapCapstoneError("count alumni", err)
	}
	rows, err := store.db.Query(ctx, `SELECT `+alumniProjection+` FROM academy.alumni_profiles WHERE status='published' ORDER BY created_at DESC,id DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, 0, mapCapstoneError("list alumni", err)
	}
	defer rows.Close()
	items := make([]AlumniProfile, 0, limit)
	for rows.Next() {
		value, scanErr := scanAlumni(rows)
		if scanErr != nil {
			return nil, 0, mapCapstoneError("decode alumni", scanErr)
		}
		items = append(items, value)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, mapCapstoneError("iterate alumni", err)
	}
	return items, total, nil
}

func (store *PostgreSQLCapstoneStore) FindPublishedAlumniBySlug(ctx context.Context, slug string) (AlumniProfile, error) {
	value, err := scanAlumni(store.db.QueryRow(ctx, `SELECT `+alumniProjection+` FROM academy.alumni_profiles WHERE slug=$1 AND status='published'`, slug))
	if errors.Is(err, pgx.ErrNoRows) {
		return AlumniProfile{}, ErrAlumniProfileNotFound
	}
	if err != nil {
		return AlumniProfile{}, mapCapstoneError("find public alumni", err)
	}
	return value, nil
}
func (store *PostgreSQLCapstoneStore) FindAlumni(ctx context.Context, id AlumniProfileID) (AlumniProfile, error) {
	value, err := scanAlumni(store.db.QueryRow(ctx, `SELECT `+alumniProjection+` FROM academy.alumni_profiles WHERE id=$1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return AlumniProfile{}, ErrAlumniProfileNotFound
	}
	if err != nil {
		return AlumniProfile{}, mapCapstoneError("find alumni", err)
	}
	return value, nil
}

func (store *PostgreSQLCapstoneStore) UnpublishAlumni(ctx context.Context, value AlumniProfile, expected time.Time) (AlumniProfile, error) {
	var stored AlumniProfile
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var err error
		stored, err = scanAlumni(tx.QueryRow(ctx, `UPDATE academy.alumni_profiles SET status=$2,unpublished_reason=$3,unpublished_by_user_id=$4::uuid,unpublished_at=$5,updated_at=$5 WHERE id=$1::uuid AND updated_at=$6 AND status='published' RETURNING `+alumniProjection, value.ID, value.Status, value.UnpublishedReason, value.UnpublishedByUserID, value.UpdatedAt, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentCapstoneUpdate
		}
		if err != nil {
			return err
		}
		return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{Type: AcademyAlumniProfileUnpublishedEventType, Subject: string(stored.ID), OccurredAt: stored.UpdatedAt, Payload: administrationEventPayload{Operation: "alumni_profile_unpublished", ActorID: *stored.UnpublishedByUserID, CohortID: &stored.CohortID, CourseID: &stored.CourseID, EnrollmentID: &stored.EnrollmentID, UserID: &stored.UserID, GraduationID: &stored.GraduationID, AlumniProfileID: &stored.ID, Status: stored.Status.String()}})
	})
	if err != nil {
		return AlumniProfile{}, mapCapstoneWriteError("unpublish alumni", err)
	}
	return stored, nil
}

func (store *PostgreSQLCapstoneStore) withHistory(ctx context.Context, value Capstone) (Capstone, error) {
	rows, err := store.db.Query(ctx, `SELECT id::text,capstone_id::text,revision_number,title,description,architecture_diagram_url,live_demo_url,repository_url,linkedin_url,github_url,submitted_at FROM academy.capstone_revisions WHERE capstone_id=$1::uuid ORDER BY revision_number`, value.ID)
	if err != nil {
		return Capstone{}, mapCapstoneError("list capstone revisions", err)
	}
	defer rows.Close()
	for rows.Next() {
		var revision CapstoneRevision
		var id, capstoneID string
		if err := rows.Scan(&id, &capstoneID, &revision.RevisionNumber, &revision.Title, &revision.Description, &revision.ArchitectureDiagramURL, &revision.LiveDemoURL, &revision.RepositoryURL, &revision.LinkedInURL, &revision.GitHubURL, &revision.SubmittedAt); err != nil {
			return Capstone{}, err
		}
		revision.ID, revision.CapstoneID = CapstoneRevisionID(id), CapstoneID(capstoneID)
		value.Revisions = append(value.Revisions, revision)
	}
	if err := rows.Err(); err != nil {
		return Capstone{}, err
	}
	reviewRows, err := store.db.Query(ctx, `SELECT id::text,capstone_id::text,revision_id::text,reviewer_user_id::text,decision,feedback,decided_at FROM academy.capstone_reviews WHERE capstone_id=$1::uuid ORDER BY decided_at,id`, value.ID)
	if err != nil {
		return Capstone{}, mapCapstoneError("list capstone reviews", err)
	}
	defer reviewRows.Close()
	for reviewRows.Next() {
		var review CapstoneReview
		var id, capstoneID, revisionID, reviewer string
		if err := reviewRows.Scan(&id, &capstoneID, &revisionID, &reviewer, &review.Decision, &review.Feedback, &review.DecidedAt); err != nil {
			return Capstone{}, err
		}
		review.ID, review.CapstoneID, review.RevisionID, review.ReviewerUserID = CapstoneReviewID(id), CapstoneID(capstoneID), CapstoneRevisionID(revisionID), UserID(reviewer)
		value.Reviews = append(value.Reviews, review)
	}
	return value, reviewRows.Err()
}

func scanCapstone(row pgx.Row) (Capstone, error) {
	var value Capstone
	var id, enrollmentID, cohortID, courseID, userID, status string
	var revisionID *string
	if err := row.Scan(&id, &enrollmentID, &cohortID, &courseID, &userID, &value.Title, &value.Description, &value.ArchitectureDiagramURL, &value.LiveDemoURL, &value.RepositoryURL, &value.LinkedInURL, &value.GitHubURL, &status, &value.RevisionCount, &revisionID, &value.SubmittedAt, &value.ReviewedAt, &value.CreatedAt, &value.UpdatedAt); err != nil {
		return Capstone{}, err
	}
	value.ID, value.EnrollmentID, value.CohortID, value.CourseID, value.UserID, value.Status = CapstoneID(id), EnrollmentID(enrollmentID), CohortID(cohortID), CourseID(courseID), UserID(userID), CapstoneStatus(status)
	if revisionID != nil {
		id := CapstoneRevisionID(*revisionID)
		value.CurrentRevisionID = &id
	}
	if err := value.Validate(); err != nil {
		return Capstone{}, fmt.Errorf("decode capstone: %w", err)
	}
	return value, nil
}
func scanAlumni(row pgx.Row) (AlumniProfile, error) {
	var value AlumniProfile
	var id, graduationID, enrollmentID, cohortID, courseID, userID, status string
	var unpublishedBy *string
	if err := row.Scan(&id, &graduationID, &enrollmentID, &cohortID, &courseID, &userID, &value.Slug, &value.DisplayName, &value.CohortName, &value.CourseName, &value.CapstoneTitle, &value.CapstoneDescription, &value.ArchitectureDiagramURL, &value.LiveDemoURL, &value.RepositoryURL, &value.LinkedInURL, &value.GitHubURL, &status, &value.UnpublishedReason, &unpublishedBy, &value.UnpublishedAt, &value.CreatedAt, &value.UpdatedAt); err != nil {
		return AlumniProfile{}, err
	}
	value.ID, value.GraduationID, value.EnrollmentID, value.CohortID, value.CourseID, value.UserID, value.Status = AlumniProfileID(id), GraduationID(graduationID), EnrollmentID(enrollmentID), CohortID(cohortID), CourseID(courseID), UserID(userID), AlumniProfileStatus(status)
	if unpublishedBy != nil {
		id := UserID(*unpublishedBy)
		value.UnpublishedByUserID = &id
	}
	return value, nil
}

func scanGraduation(row pgx.Row) (Graduation, error) {
	var value Graduation
	var id, capstoneID, revisionID, enrollmentID, cohortID, courseID, userID, approverID string
	if err := row.Scan(&id, &capstoneID, &revisionID, &enrollmentID, &cohortID, &courseID, &userID, &approverID, &value.ApprovedAt); err != nil {
		return Graduation{}, err
	}
	value.ID, value.CapstoneID, value.RevisionID = GraduationID(id), CapstoneID(capstoneID), CapstoneRevisionID(revisionID)
	value.EnrollmentID, value.CohortID, value.CourseID = EnrollmentID(enrollmentID), CohortID(cohortID), CourseID(courseID)
	value.UserID, value.ApprovedByUserID = UserID(userID), UserID(approverID)
	return value, nil
}
func capstoneArgs(value Capstone) []any {
	return []any{value.ID, value.EnrollmentID, value.CohortID, value.CourseID, value.UserID, value.Title, value.Description, value.ArchitectureDiagramURL, value.LiveDemoURL, value.RepositoryURL, value.LinkedInURL, value.GitHubURL, value.Status, value.RevisionCount, value.CurrentRevisionID, value.SubmittedAt, value.ReviewedAt, value.CreatedAt, value.UpdatedAt}
}

func enqueueCapstoneEvent(ctx context.Context, tx database.Transaction, value Capstone, eventType, operation string, actor UserID, review *CapstoneReview, at time.Time) error {
	payload := administrationEventPayload{Operation: operation, ActorID: actor, CohortID: &value.CohortID, CourseID: &value.CourseID, EnrollmentID: &value.EnrollmentID, UserID: &value.UserID, CapstoneID: &value.ID, CapstoneRevisionID: value.CurrentRevisionID, Status: value.Status.String(), RevisionNumber: value.RevisionCount}
	if review != nil {
		payload.CapstoneReviewID = &review.ID
		payload.Decision = review.Decision.String()
	}
	return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{Type: eventType, Subject: string(value.ID), OccurredAt: at, Payload: payload})
}
func enqueueGraduationEvent(ctx context.Context, tx database.Transaction, graduation Graduation, alumni AlumniProfile) error {
	return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{Type: AcademyGraduationApprovedEventType, Subject: string(graduation.ID), OccurredAt: graduation.ApprovedAt, Payload: administrationEventPayload{Operation: "graduation_approved", ActorID: graduation.ApprovedByUserID, CohortID: &graduation.CohortID, CourseID: &graduation.CourseID, EnrollmentID: &graduation.EnrollmentID, UserID: &graduation.UserID, CapstoneID: &graduation.CapstoneID, CapstoneRevisionID: &graduation.RevisionID, GraduationID: &graduation.ID, AlumniProfileID: &alumni.ID, Status: alumni.Status.String()}})
}
func mapCapstoneWriteError(operation string, err error) error {
	if errors.Is(err, ErrConcurrentCapstoneUpdate) || errors.Is(err, ErrCapstoneConflict) || errors.Is(err, ErrInvalidModel) || errors.Is(err, ErrInvalidTransition) {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrCapstoneConflict
	}
	return mapCapstoneError(operation, err)
}
func mapCapstoneError(operation string, err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return sanitizedAcademyPostgreSQLError(operation, pgErr)
	}
	return fmt.Errorf("%s: %w", operation, err)
}
