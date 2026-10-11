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
	AcademyAssignmentCreatedEventType     = "academy.assignment.created.v1"
	AcademyAssignmentUpdatedEventType     = "academy.assignment.updated.v1"
	AcademyAssignmentSubmittedEventType   = "academy.assignment.submitted.v1"
	AcademyAssignmentResubmittedEventType = "academy.assignment.resubmitted.v1"
	AcademyAssignmentGradedEventType      = "academy.assignment.graded.v1"
)

const assignmentProjection = `
    id::text, course_id::text, curriculum_version_id::text, curriculum_week_id::text,
    position, title, instructions, opens_at, due_at, maximum_score, passing_score,
    repository_required, files_allowed, maximum_files, created_by_user_id::text,
    created_at, updated_at`

const assignmentSubmissionProjection = `
    id::text, assignment_id::text, enrollment_id::text, course_id::text, user_id::text,
    current_revision_id::text, current_grade_id::text, status, revision_count,
    submitted_at, updated_at`

type PostgreSQLAssignmentStore struct {
	db             AdministrationDatabase
	administration *PostgreSQLAdministrationStore
	classSessions  *PostgreSQLClassSessionStore
	attendance     *PostgreSQLAttendanceStore
}

func NewPostgreSQLAssignmentStore(db AdministrationDatabase) *PostgreSQLAssignmentStore {
	return &PostgreSQLAssignmentStore{
		db: db, administration: NewPostgreSQLAdministrationStore(db),
		classSessions: NewPostgreSQLClassSessionStore(db), attendance: NewPostgreSQLAttendanceStore(db),
	}
}

func NewPostgreSQLAssignmentService(db AdministrationDatabase, authorizer AdministrationAuthorizer) (*AssignmentService, error) {
	if db == nil {
		return nil, ErrAssignmentUnavailable
	}
	return NewAssignmentService(NewPostgreSQLAssignmentStore(db), authorizer, randomAcademyIDGenerator{}, utcAdministrationClock{})
}

func (store *PostgreSQLAssignmentStore) FindCourse(ctx context.Context, id CourseID) (Course, error) {
	if err := store.available(); err != nil {
		return Course{}, err
	}
	return store.administration.FindCourse(ctx, id)
}

func (store *PostgreSQLAssignmentStore) FindCohort(ctx context.Context, id CohortID) (Cohort, error) {
	if err := store.available(); err != nil {
		return Cohort{}, err
	}
	return store.administration.FindCohort(ctx, id)
}

func (store *PostgreSQLAssignmentStore) FindPublishedCurriculumWeek(ctx context.Context, courseID CourseID, weekID CurriculumWeekID) (CurriculumWeek, error) {
	if err := store.available(); err != nil {
		return CurriculumWeek{}, err
	}
	return store.classSessions.FindPublishedCurriculumWeek(ctx, courseID, weekID)
}

func (store *PostgreSQLAssignmentStore) FindActiveInstructorAssignment(ctx context.Context, courseID CourseID, userID UserID, at time.Time) (CourseInstructorAssignment, error) {
	if err := store.available(); err != nil {
		return CourseInstructorAssignment{}, err
	}
	return store.administration.FindActiveInstructorAssignment(ctx, courseID, userID, at)
}

func (store *PostgreSQLAssignmentStore) FindAssignmentEnrollment(ctx context.Context, userID UserID, courseID CourseID) (Enrollment, error) {
	if err := store.available(); err != nil {
		return Enrollment{}, err
	}
	return store.attendance.FindAttendanceEnrollment(ctx, userID, courseID)
}

func (store *PostgreSQLAssignmentStore) CreateAssignment(ctx context.Context, assignment Assignment, actorID UserID, requireAssignment bool) (Assignment, error) {
	if err := store.available(); err != nil {
		return Assignment{}, err
	}
	if err := assignment.Validate(); err != nil {
		return Assignment{}, err
	}
	var stored Assignment
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := revalidateAssignmentManager(ctx, tx, assignment.CourseID, actorID, assignment.CreatedAt, requireAssignment); err != nil {
			return err
		}
		var err error
		stored, err = scanAssignment(tx.QueryRow(ctx, `INSERT INTO academy.assignments (
			id,course_id,curriculum_version_id,curriculum_week_id,position,title,instructions,
			opens_at,due_at,maximum_score,passing_score,repository_required,files_allowed,
			maximum_files,created_by_user_id,created_at,updated_at
		) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15::uuid,$16,$16)
		RETURNING `+assignmentProjection,
			assignment.ID, assignment.CourseID, assignment.CurriculumVersionID, assignment.CurriculumWeekID,
			assignment.Position, assignment.Title, assignment.Instructions, assignment.OpensAt, assignment.DueAt,
			assignment.MaximumScore, assignment.PassingScore, assignment.RepositoryRequired, assignment.FilesAllowed,
			assignment.MaximumFiles, assignment.CreatedByUserID, assignment.CreatedAt))
		if err != nil {
			return err
		}
		return enqueueAssignmentEvent(ctx, tx, AcademyAssignmentCreatedEventType, "assignment_created", stored, actorID, stored.CreatedAt, nil, nil, 0, nil)
	})
	if err != nil {
		return Assignment{}, mapAssignmentWriteError("create assignment", err)
	}
	return stored, nil
}

func (store *PostgreSQLAssignmentStore) UpdateAssignment(ctx context.Context, assignment Assignment, expected time.Time, actorID UserID, requireAssignment bool) (Assignment, error) {
	if err := store.available(); err != nil {
		return Assignment{}, err
	}
	if err := assignment.Validate(); err != nil {
		return Assignment{}, err
	}
	var stored Assignment
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := scanAssignment(tx.QueryRow(ctx, `SELECT `+assignmentProjection+` FROM academy.assignments WHERE id=$1::uuid AND updated_at=$2 FOR UPDATE`, assignment.ID, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAssignmentConflict
		}
		if err != nil {
			return err
		}
		if current.CourseID != assignment.CourseID {
			return ErrAssignmentConflict
		}
		if err := revalidateAssignmentManager(ctx, tx, current.CourseID, actorID, assignment.UpdatedAt, requireAssignment); err != nil {
			return err
		}
		stored, err = scanAssignment(tx.QueryRow(ctx, `UPDATE academy.assignments SET
			title=$2,instructions=$3,opens_at=$4,due_at=$5,maximum_score=$6,passing_score=$7,
			repository_required=$8,files_allowed=$9,maximum_files=$10,updated_at=$11
			WHERE id=$1::uuid AND updated_at=$12 RETURNING `+assignmentProjection,
			assignment.ID, assignment.Title, assignment.Instructions, assignment.OpensAt, assignment.DueAt,
			assignment.MaximumScore, assignment.PassingScore, assignment.RepositoryRequired, assignment.FilesAllowed,
			assignment.MaximumFiles, assignment.UpdatedAt, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAssignmentConflict
		}
		if err != nil {
			return err
		}
		return enqueueAssignmentEvent(ctx, tx, AcademyAssignmentUpdatedEventType, "assignment_updated", stored, actorID, stored.UpdatedAt, nil, nil, 0, nil)
	})
	if err != nil {
		return Assignment{}, mapAssignmentWriteError("update assignment", err)
	}
	return stored, nil
}

func (store *PostgreSQLAssignmentStore) FindAssignment(ctx context.Context, id AssignmentID) (Assignment, error) {
	if err := store.available(); err != nil {
		return Assignment{}, err
	}
	if err := validateAssignmentID(id); err != nil {
		return Assignment{}, err
	}
	value, err := scanAssignment(store.db.QueryRow(ctx, `SELECT `+assignmentProjection+` FROM academy.assignments WHERE id=$1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Assignment{}, ErrAssignmentNotFound
	}
	if err != nil {
		return Assignment{}, mapAcademyReadError("find assignment", err)
	}
	return value, nil
}

func (store *PostgreSQLAssignmentStore) ListAssignments(ctx context.Context, courseID CourseID, limit, offset int) ([]Assignment, int, error) {
	if err := store.available(); err != nil {
		return nil, 0, err
	}
	if err := validateCourseID(courseID); err != nil {
		return nil, 0, err
	}
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.assignments WHERE course_id=$1::uuid`, courseID).Scan(&total); err != nil {
		return nil, 0, mapAcademyReadError("count assignments", err)
	}
	rows, err := store.db.Query(ctx, `SELECT `+assignmentProjection+` FROM academy.assignments WHERE course_id=$1::uuid ORDER BY opens_at,position,id LIMIT $2 OFFSET $3`, courseID, limit, offset)
	if err != nil {
		return nil, 0, mapAcademyReadError("list assignments", err)
	}
	defer rows.Close()
	items := make([]Assignment, 0)
	for rows.Next() {
		value, err := scanAssignment(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, value)
	}
	return items, total, rows.Err()
}

func (store *PostgreSQLAssignmentStore) SubmitAssignmentRevision(ctx context.Context, assignmentID AssignmentID, enrollmentID EnrollmentID, proposedSubmissionID AssignmentSubmissionID, revisionID AssignmentSubmissionRevisionID, fileIDs []AssignmentSubmissionFileID, repositoryURL, comment string, files []AssignmentFileDraft, at time.Time) (AssignmentSubmission, bool, error) {
	if err := store.available(); err != nil {
		return AssignmentSubmission{}, false, err
	}
	var result AssignmentSubmission
	created := false
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		assignment, err := scanAssignment(tx.QueryRow(ctx, `SELECT `+assignmentProjection+` FROM academy.assignments WHERE id=$1::uuid FOR SHARE`, assignmentID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAssignmentNotFound
		}
		if err != nil {
			return err
		}
		enrollment, err := scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentProjection+` FROM academy.enrollments WHERE id=$1::uuid FOR UPDATE`, enrollmentID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAssignmentForbidden
		}
		if err != nil {
			return err
		}
		if assignment.Status(at) != AssignmentStatusOpen || enrollment.CourseID != assignment.CourseID || !enrollment.CanAccess() {
			return ErrAssignmentConflict
		}
		current, findErr := scanAssignmentSubmission(tx.QueryRow(ctx, `SELECT `+assignmentSubmissionProjection+` FROM academy.assignment_submissions WHERE assignment_id=$1::uuid AND enrollment_id=$2::uuid FOR UPDATE`, assignment.ID, enrollment.ID))
		submissionID, number := proposedSubmissionID, 1
		if findErr == nil {
			if current.Status == AssignmentSubmissionPassed || current.RevisionCount >= MaximumAssignmentRevisions {
				return ErrAssignmentConflict
			}
			submissionID, number = current.ID, current.RevisionCount+1
		} else if !errors.Is(findErr, pgx.ErrNoRows) {
			return findErr
		} else {
			created = true
		}
		revision, err := NewAssignmentSubmissionRevision(revisionID, submissionID, number, repositoryURL, comment, fileIDs, files, assignment, enrollment.UserID, at)
		if err != nil {
			return err
		}
		if created {
			_, err = tx.Exec(ctx, `INSERT INTO academy.assignment_submissions (id,assignment_id,enrollment_id,course_id,user_id,current_revision_id,current_grade_id,status,revision_count,submitted_at,updated_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6::uuid,NULL,'pending',1,$7,$7)`, submissionID, assignment.ID, enrollment.ID, enrollment.CourseID, enrollment.UserID, revision.ID, at)
			if err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO academy.assignment_submission_revisions (id,submission_id,revision_number,repository_url,comment,submitted_at) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6)`, revision.ID, submissionID, number, revision.RepositoryURL, revision.Comment, at); err != nil {
			return err
		}
		for _, file := range revision.Files {
			if _, err = tx.Exec(ctx, `INSERT INTO academy.assignment_submission_files (id,revision_id,position,object_key,filename,content_type,size_bytes,sha256,created_at) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9)`, file.ID, file.RevisionID, file.Position, file.ObjectKey, file.Filename, file.ContentType, file.SizeBytes, file.SHA256, file.CreatedAt); err != nil {
				return err
			}
		}
		if !created {
			command, err := tx.Exec(ctx, `UPDATE academy.assignment_submissions SET current_revision_id=$2::uuid,current_grade_id=NULL,status='pending',revision_count=$3,updated_at=$4 WHERE id=$1::uuid AND current_revision_id=$5::uuid`, submissionID, revision.ID, number, at, current.CurrentRevisionID)
			if err != nil {
				return err
			}
			if command.RowsAffected() != 1 {
				return ErrAssignmentConflict
			}
		}
		eventType, operation := AcademyAssignmentSubmittedEventType, "assignment_submitted"
		if !created {
			eventType, operation = AcademyAssignmentResubmittedEventType, "assignment_resubmitted"
		}
		return enqueueAssignmentEvent(ctx, tx, eventType, operation, assignment, enrollment.UserID, revision.SubmittedAt, &submissionID, &revision.ID, number, nil)
	})
	if err != nil {
		return AssignmentSubmission{}, false, mapAssignmentWriteError("submit assignment revision", err)
	}
	result, err = loadAssignmentSubmission(ctx, store.db, proposedOrExistingSubmissionID(ctx, store.db, assignmentID, enrollmentID, proposedSubmissionID))
	if err != nil {
		return AssignmentSubmission{}, false, err
	}
	return result, created, nil
}

func proposedOrExistingSubmissionID(ctx context.Context, db database.DBTX, assignmentID AssignmentID, enrollmentID EnrollmentID, fallback AssignmentSubmissionID) AssignmentSubmissionID {
	var id string
	if err := db.QueryRow(ctx, `SELECT id::text FROM academy.assignment_submissions WHERE assignment_id=$1::uuid AND enrollment_id=$2::uuid`, assignmentID, enrollmentID).Scan(&id); err == nil {
		return AssignmentSubmissionID(id)
	}
	return fallback
}

func (store *PostgreSQLAssignmentStore) FindLearnerAssignmentSubmission(ctx context.Context, assignmentID AssignmentID, enrollmentID EnrollmentID) (AssignmentSubmission, error) {
	var id string
	err := store.db.QueryRow(ctx, `SELECT id::text FROM academy.assignment_submissions WHERE assignment_id=$1::uuid AND enrollment_id=$2::uuid`, assignmentID, enrollmentID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return AssignmentSubmission{}, ErrAssignmentSubmissionNotFound
	}
	if err != nil {
		return AssignmentSubmission{}, mapAcademyReadError("find learner assignment submission", err)
	}
	return loadAssignmentSubmission(ctx, store.db, AssignmentSubmissionID(id))
}

func (store *PostgreSQLAssignmentStore) FindAssignmentSubmission(ctx context.Context, id AssignmentSubmissionID) (AssignmentSubmission, Assignment, error) {
	submission, err := loadAssignmentSubmission(ctx, store.db, id)
	if err != nil {
		return AssignmentSubmission{}, Assignment{}, err
	}
	assignment, err := store.FindAssignment(ctx, submission.AssignmentID)
	return submission, assignment, err
}

func (store *PostgreSQLAssignmentStore) ListAssignmentSubmissions(ctx context.Context, assignmentID AssignmentID, limit, offset int) ([]AssignmentSubmissionEntry, int, error) {
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.assignment_submissions WHERE assignment_id=$1::uuid`, assignmentID).Scan(&total); err != nil {
		return nil, 0, mapAcademyReadError("count assignment submissions", err)
	}
	rows, err := store.db.Query(ctx, `SELECT submission.id::text, COALESCE(profile.first_name,''), COALESCE(profile.last_name,'') FROM academy.assignment_submissions submission JOIN academy.enrollments enrollment ON enrollment.id=submission.enrollment_id LEFT JOIN academy.application_profiles profile ON profile.application_id=enrollment.application_id WHERE submission.assignment_id=$1::uuid ORDER BY submission.updated_at DESC,submission.id LIMIT $2 OFFSET $3`, assignmentID, limit, offset)
	if err != nil {
		return nil, 0, mapAcademyReadError("list assignment submissions", err)
	}
	defer rows.Close()
	type rowValue struct {
		id          AssignmentSubmissionID
		first, last string
	}
	values := make([]rowValue, 0)
	for rows.Next() {
		var id string
		var first, last string
		if err := rows.Scan(&id, &first, &last); err != nil {
			return nil, 0, err
		}
		values = append(values, rowValue{AssignmentSubmissionID(id), first, last})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	items := make([]AssignmentSubmissionEntry, 0, len(values))
	for _, value := range values {
		submission, err := loadAssignmentSubmission(ctx, store.db, value.id)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, AssignmentSubmissionEntry{Submission: submission, FirstName: value.first, LastName: value.last})
	}
	return items, total, nil
}

func (store *PostgreSQLAssignmentStore) GradeAssignmentSubmission(ctx context.Context, gradeID AssignmentGradeID, submissionID AssignmentSubmissionID, revisionID AssignmentSubmissionRevisionID, expectedGradeID *AssignmentGradeID, graderID UserID, score int, feedback string, at time.Time, requireAssignment bool) (AssignmentSubmission, AssignmentGrade, error) {
	var grade AssignmentGrade
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		submission, err := scanAssignmentSubmission(tx.QueryRow(ctx, `SELECT `+assignmentSubmissionProjection+` FROM academy.assignment_submissions WHERE id=$1::uuid FOR UPDATE`, submissionID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAssignmentSubmissionNotFound
		}
		if err != nil {
			return err
		}
		assignment, err := scanAssignment(tx.QueryRow(ctx, `SELECT `+assignmentProjection+` FROM academy.assignments WHERE id=$1::uuid FOR SHARE`, submission.AssignmentID))
		if err != nil {
			return err
		}
		if submission.CurrentRevisionID != revisionID || !sameAssignmentGradeID(submission.CurrentGradeID, expectedGradeID) {
			return ErrAssignmentConflict
		}
		if err := revalidateAssignmentManager(ctx, tx, assignment.CourseID, graderID, at, requireAssignment); err != nil {
			return err
		}
		grade, err = NewAssignmentGrade(gradeID, submission, revisionID, graderID, score, feedback, expectedGradeID, assignment, at)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO academy.assignment_grades (id,submission_id,revision_id,grader_user_id,score,outcome,feedback,supersedes_grade_id,graded_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7,$8::uuid,$9)`, grade.ID, grade.SubmissionID, grade.RevisionID, grade.GraderUserID, grade.Score, grade.Outcome, grade.Feedback, nullableAssignmentGradeID(grade.SupersedesGradeID), grade.GradedAt); err != nil {
			return err
		}
		command, err := tx.Exec(ctx, `UPDATE academy.assignment_submissions SET current_grade_id=$2::uuid,status=$3,updated_at=$4 WHERE id=$1::uuid AND current_revision_id=$5::uuid AND current_grade_id IS NOT DISTINCT FROM $6::uuid`, submission.ID, grade.ID, grade.Outcome, at, revisionID, nullableAssignmentGradeID(expectedGradeID))
		if err != nil {
			return err
		}
		if command.RowsAffected() != 1 {
			return ErrAssignmentConflict
		}
		return enqueueAssignmentEvent(ctx, tx, AcademyAssignmentGradedEventType, "assignment_graded", assignment, graderID, grade.GradedAt, &submission.ID, &revisionID, submission.RevisionCount, &grade)
	})
	if err != nil {
		return AssignmentSubmission{}, AssignmentGrade{}, mapAssignmentWriteError("grade assignment submission", err)
	}
	result, err := loadAssignmentSubmission(ctx, store.db, submissionID)
	return result, grade, err
}

func loadAssignmentSubmission(ctx context.Context, db database.DBTX, id AssignmentSubmissionID) (AssignmentSubmission, error) {
	submission, err := scanAssignmentSubmission(db.QueryRow(ctx, `SELECT `+assignmentSubmissionProjection+` FROM academy.assignment_submissions WHERE id=$1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return AssignmentSubmission{}, ErrAssignmentSubmissionNotFound
	}
	if err != nil {
		return AssignmentSubmission{}, mapAcademyReadError("find assignment submission", err)
	}
	revisionRows, err := db.Query(ctx, `SELECT id::text,submission_id::text,revision_number,repository_url,comment,submitted_at FROM academy.assignment_submission_revisions WHERE submission_id=$1::uuid ORDER BY revision_number`, id)
	if err != nil {
		return AssignmentSubmission{}, err
	}
	defer revisionRows.Close()
	for revisionRows.Next() {
		var rid, sid string
		var revision AssignmentSubmissionRevision
		if err := revisionRows.Scan(&rid, &sid, &revision.RevisionNumber, &revision.RepositoryURL, &revision.Comment, &revision.SubmittedAt); err != nil {
			return AssignmentSubmission{}, err
		}
		revision.ID, revision.SubmissionID = AssignmentSubmissionRevisionID(rid), AssignmentSubmissionID(sid)
		files, err := loadAssignmentFiles(ctx, db, revision.ID)
		if err != nil {
			return AssignmentSubmission{}, err
		}
		revision.Files = files
		if err := revision.Validate(); err != nil {
			return AssignmentSubmission{}, fmt.Errorf("decode assignment revision: %w", err)
		}
		submission.Revisions = append(submission.Revisions, revision)
	}
	if err := revisionRows.Err(); err != nil {
		return AssignmentSubmission{}, err
	}
	gradeRows, err := db.Query(ctx, `SELECT id::text,submission_id::text,revision_id::text,grader_user_id::text,score,outcome,feedback,supersedes_grade_id::text,graded_at FROM academy.assignment_grades WHERE submission_id=$1::uuid ORDER BY graded_at,id`, id)
	if err != nil {
		return AssignmentSubmission{}, err
	}
	defer gradeRows.Close()
	for gradeRows.Next() {
		var gid, sid, rid, grader string
		var supersedes *string
		var grade AssignmentGrade
		if err := gradeRows.Scan(&gid, &sid, &rid, &grader, &grade.Score, &grade.Outcome, &grade.Feedback, &supersedes, &grade.GradedAt); err != nil {
			return AssignmentSubmission{}, err
		}
		grade.ID, grade.SubmissionID, grade.RevisionID, grade.GraderUserID = AssignmentGradeID(gid), AssignmentSubmissionID(sid), AssignmentSubmissionRevisionID(rid), UserID(grader)
		if supersedes != nil {
			v := AssignmentGradeID(*supersedes)
			grade.SupersedesGradeID = &v
		}
		submission.Grades = append(submission.Grades, grade)
	}
	if err := gradeRows.Err(); err != nil {
		return AssignmentSubmission{}, err
	}
	if submission.Revisions == nil {
		submission.Revisions = []AssignmentSubmissionRevision{}
	}
	if submission.Grades == nil {
		submission.Grades = []AssignmentGrade{}
	}
	if err := submission.Validate(); err != nil {
		return AssignmentSubmission{}, fmt.Errorf("decode assignment submission: %w", err)
	}
	return submission, nil
}

func loadAssignmentFiles(ctx context.Context, db database.DBTX, revisionID AssignmentSubmissionRevisionID) ([]AssignmentSubmissionFile, error) {
	rows, err := db.Query(ctx, `SELECT id::text,revision_id::text,position,object_key,filename,content_type,size_bytes,sha256,created_at FROM academy.assignment_submission_files WHERE revision_id=$1::uuid ORDER BY position`, revisionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := make([]AssignmentSubmissionFile, 0)
	for rows.Next() {
		var id, rid string
		var file AssignmentSubmissionFile
		if err := rows.Scan(&id, &rid, &file.Position, &file.ObjectKey, &file.Filename, &file.ContentType, &file.SizeBytes, &file.SHA256, &file.CreatedAt); err != nil {
			return nil, err
		}
		file.ID, file.RevisionID = AssignmentSubmissionFileID(id), AssignmentSubmissionRevisionID(rid)
		files = append(files, file)
	}
	return files, rows.Err()
}

func scanAssignment(row pgx.Row) (Assignment, error) {
	var id, course, version, week, creator string
	var value Assignment
	err := row.Scan(&id, &course, &version, &week, &value.Position, &value.Title, &value.Instructions, &value.OpensAt, &value.DueAt, &value.MaximumScore, &value.PassingScore, &value.RepositoryRequired, &value.FilesAllowed, &value.MaximumFiles, &creator, &value.CreatedAt, &value.UpdatedAt)
	if err != nil {
		return Assignment{}, err
	}
	value.ID, value.CourseID, value.CurriculumVersionID, value.CurriculumWeekID, value.CreatedByUserID = AssignmentID(id), CourseID(course), CurriculumVersionID(version), CurriculumWeekID(week), UserID(creator)
	if err := value.Validate(); err != nil {
		return Assignment{}, fmt.Errorf("decode assignment: %w", err)
	}
	return value, nil
}

func scanAssignmentSubmission(row pgx.Row) (AssignmentSubmission, error) {
	var id, assignment, enrollment, course, user, revision, status string
	var grade *string
	var value AssignmentSubmission
	err := row.Scan(&id, &assignment, &enrollment, &course, &user, &revision, &grade, &status, &value.RevisionCount, &value.SubmittedAt, &value.UpdatedAt)
	if err != nil {
		return AssignmentSubmission{}, err
	}
	value.ID, value.AssignmentID, value.EnrollmentID, value.CourseID, value.UserID, value.CurrentRevisionID, value.Status = AssignmentSubmissionID(id), AssignmentID(assignment), EnrollmentID(enrollment), CourseID(course), UserID(user), AssignmentSubmissionRevisionID(revision), AssignmentSubmissionStatus(status)
	if grade != nil {
		v := AssignmentGradeID(*grade)
		value.CurrentGradeID = &v
	}
	return value, nil
}

func revalidateAssignmentManager(ctx context.Context, tx database.Transaction, courseID CourseID, actorID UserID, at time.Time, required bool) error {
	if !required {
		return nil
	}
	active, err := hasActiveInstructorAssignment(ctx, tx, courseID, actorID, at)
	if err != nil {
		return err
	}
	if !active {
		return ErrAssignmentForbidden
	}
	return nil
}

func enqueueAssignmentEvent(ctx context.Context, tx database.Transaction, eventType, operation string, assignment Assignment, actorID UserID, occurredAt time.Time, submissionID *AssignmentSubmissionID, revisionID *AssignmentSubmissionRevisionID, revisionNumber int, grade *AssignmentGrade) error {
	payload := administrationEventPayload{Operation: operation, ActorID: actorID, CourseID: &assignment.CourseID, CurriculumVersionID: &assignment.CurriculumVersionID, CurriculumWeekID: &assignment.CurriculumWeekID, AcademyAssignmentID: &assignment.ID, AssignmentSubmissionID: submissionID, AssignmentRevisionID: revisionID, RevisionNumber: revisionNumber}
	var gradeID *AssignmentGradeID
	if grade != nil {
		payload.Status = string(grade.Outcome)
		payload.Score = &grade.Score
		gradeID = &grade.ID
		payload.AssignmentGradeID = gradeID
	}
	return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{Type: eventType, Subject: string(assignment.ID), OccurredAt: occurredAt, Payload: payload})
}

func nullableAssignmentGradeID(id *AssignmentGradeID) any {
	if id == nil {
		return nil
	}
	return *id
}
func sameAssignmentGradeID(left, right *AssignmentGradeID) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func mapAssignmentWriteError(operation string, err error) error {
	if errors.Is(err, ErrAssignmentNotFound) || errors.Is(err, ErrAssignmentSubmissionNotFound) || errors.Is(err, ErrAssignmentForbidden) || errors.Is(err, ErrAssignmentConflict) || errors.Is(err, ErrInvalidModel) {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.Code == "23503" || pgErr.Code == "23505" || pgErr.Code == "23514" || pgErr.Code == "P0001" {
			return fmt.Errorf("%s: %w", operation, ErrAssignmentConflict)
		}
		return sanitizedAcademyPostgreSQLError(operation, pgErr)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func (store *PostgreSQLAssignmentStore) available() error {
	if store == nil || store.db == nil || store.administration == nil || store.classSessions == nil || store.attendance == nil {
		return ErrAcademyRepositoryUnavailable
	}
	return nil
}
