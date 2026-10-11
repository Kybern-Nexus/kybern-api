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
	AcademyLabCreatedEventType     = "academy.lab.created.v1"
	AcademyLabUpdatedEventType     = "academy.lab.updated.v1"
	AcademyLabPublishedEventType   = "academy.lab.published.v1"
	AcademyLabArchivedEventType    = "academy.lab.archived.v1"
	AcademyLabSubmittedEventType   = "academy.lab.submitted.v1"
	AcademyLabResubmittedEventType = "academy.lab.resubmitted.v1"
	AcademyLabReviewedEventType    = "academy.lab.reviewed.v1"
	AcademyLabWinnerEventType      = "academy.lab.winner_selected.v1"
)

const labProjection = `id::text,course_id::text,title,scenario,broken_artifact,official_solution,opens_at,closes_at,status,created_by_user_id::text,published_by_user_id::text,published_at,archived_by_user_id::text,archived_at,created_at,updated_at`
const labSubmissionProjection = `id::text,lab_id::text,enrollment_id::text,course_id::text,user_id::text,current_revision_id::text,current_review_id::text,status,revision_count,submitted_at,updated_at`

type PostgreSQLLabStore struct {
	db             AdministrationDatabase
	administration *PostgreSQLAdministrationStore
	attendance     *PostgreSQLAttendanceStore
}

func NewPostgreSQLLabStore(db AdministrationDatabase) *PostgreSQLLabStore {
	return &PostgreSQLLabStore{db: db, administration: NewPostgreSQLAdministrationStore(db), attendance: NewPostgreSQLAttendanceStore(db)}
}

func NewPostgreSQLLabService(db AdministrationDatabase, authorizer AdministrationAuthorizer) (*LabService, error) {
	if db == nil {
		return nil, ErrLabUnavailable
	}
	return NewLabService(NewPostgreSQLLabStore(db), authorizer, randomAcademyIDGenerator{}, utcAdministrationClock{})
}

func (store *PostgreSQLLabStore) FindCourse(ctx context.Context, id CourseID) (Course, error) {
	return store.administration.FindCourse(ctx, id)
}
func (store *PostgreSQLLabStore) FindCohort(ctx context.Context, id CohortID) (Cohort, error) {
	return store.administration.FindCohort(ctx, id)
}
func (store *PostgreSQLLabStore) FindActiveInstructorAssignment(ctx context.Context, course CourseID, user UserID, at time.Time) (CourseInstructorAssignment, error) {
	return store.administration.FindActiveInstructorAssignment(ctx, course, user, at)
}
func (store *PostgreSQLLabStore) FindLabEnrollment(ctx context.Context, user UserID, course CourseID) (Enrollment, error) {
	return store.attendance.FindAttendanceEnrollment(ctx, user, course)
}

func (store *PostgreSQLLabStore) CreateLab(ctx context.Context, lab BreakItLab, actor UserID, required bool) (BreakItLab, error) {
	if err := lab.Validate(); err != nil {
		return BreakItLab{}, err
	}
	var stored BreakItLab
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := revalidateLabManager(ctx, tx, lab.CourseID, actor, lab.CreatedAt, required); err != nil {
			return err
		}
		var err error
		stored, err = scanLab(tx.QueryRow(ctx, `INSERT INTO academy.break_it_labs (id,course_id,title,scenario,broken_artifact,official_solution,opens_at,closes_at,status,created_by_user_id,created_at,updated_at) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,'draft',$9::uuid,$10,$10) RETURNING `+labProjection, lab.ID, lab.CourseID, lab.Title, lab.Scenario, lab.BrokenArtifact, lab.OfficialSolution, lab.OpensAt, lab.ClosesAt, lab.CreatedByUserID, lab.CreatedAt))
		if err != nil {
			return err
		}
		return enqueueLabEvent(ctx, tx, AcademyLabCreatedEventType, "lab_created", stored, actor, nil, nil, nil, nil, stored.CreatedAt)
	})
	if err != nil {
		return BreakItLab{}, mapLabWriteError("create lab", err)
	}
	return stored, nil
}

func (store *PostgreSQLLabStore) UpdateLab(ctx context.Context, lab BreakItLab, expected time.Time, actor UserID, required bool) (BreakItLab, error) {
	var stored BreakItLab
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := scanLab(tx.QueryRow(ctx, `SELECT `+labProjection+` FROM academy.break_it_labs WHERE id=$1::uuid AND updated_at=$2 FOR UPDATE`, lab.ID, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLabConflict
		}
		if err != nil {
			return err
		}
		if err := revalidateLabManager(ctx, tx, current.CourseID, actor, lab.UpdatedAt, required); err != nil {
			return err
		}
		stored, err = scanLab(tx.QueryRow(ctx, `UPDATE academy.break_it_labs SET title=$2,scenario=$3,broken_artifact=$4,official_solution=$5,opens_at=$6,closes_at=$7,updated_at=$8 WHERE id=$1::uuid AND updated_at=$9 RETURNING `+labProjection, lab.ID, lab.Title, lab.Scenario, lab.BrokenArtifact, lab.OfficialSolution, lab.OpensAt, lab.ClosesAt, lab.UpdatedAt, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLabConflict
		}
		if err != nil {
			return err
		}
		return enqueueLabEvent(ctx, tx, AcademyLabUpdatedEventType, "lab_updated", stored, actor, nil, nil, nil, nil, stored.UpdatedAt)
	})
	if err != nil {
		return BreakItLab{}, mapLabWriteError("update lab", err)
	}
	return stored, nil
}

func (store *PostgreSQLLabStore) PublishLab(ctx context.Context, id BreakItLabID, expected, at time.Time, actor UserID, required bool) (BreakItLab, error) {
	var stored BreakItLab
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := scanLab(tx.QueryRow(ctx, `SELECT `+labProjection+` FROM academy.break_it_labs WHERE id=$1::uuid AND updated_at=$2 FOR UPDATE`, id, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLabConflict
		}
		if err != nil {
			return err
		}
		if err := revalidateLabManager(ctx, tx, current.CourseID, actor, at, required); err != nil {
			return err
		}
		stored, err = scanLab(tx.QueryRow(ctx, `UPDATE academy.break_it_labs SET status='published',published_by_user_id=$2::uuid,published_at=$3,updated_at=$3 WHERE id=$1::uuid AND status='draft' AND updated_at=$4 RETURNING `+labProjection, id, actor, at, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLabConflict
		}
		if err != nil {
			return err
		}
		return enqueueLabEvent(ctx, tx, AcademyLabPublishedEventType, "lab_published", stored, actor, nil, nil, nil, nil, at)
	})
	if err != nil {
		return BreakItLab{}, mapLabWriteError("publish lab", err)
	}
	return stored, nil
}

func (store *PostgreSQLLabStore) ArchiveLab(ctx context.Context, id BreakItLabID, expected, at time.Time, actor UserID, required bool) (BreakItLab, error) {
	var stored BreakItLab
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := scanLab(tx.QueryRow(ctx, `SELECT `+labProjection+` FROM academy.break_it_labs WHERE id=$1::uuid AND updated_at=$2 FOR UPDATE`, id, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLabConflict
		}
		if err != nil {
			return err
		}
		if err := revalidateLabManager(ctx, tx, current.CourseID, actor, at, required); err != nil {
			return err
		}
		stored, err = scanLab(tx.QueryRow(ctx, `UPDATE academy.break_it_labs SET status='archived',archived_by_user_id=$2::uuid,archived_at=$3,updated_at=$3 WHERE id=$1::uuid AND status='published' AND closes_at<=$3 AND updated_at=$4 RETURNING `+labProjection, id, actor, at, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLabConflict
		}
		if err != nil {
			return err
		}
		return enqueueLabEvent(ctx, tx, AcademyLabArchivedEventType, "lab_archived", stored, actor, nil, nil, nil, nil, at)
	})
	if err != nil {
		return BreakItLab{}, mapLabWriteError("archive lab", err)
	}
	return stored, nil
}

func (store *PostgreSQLLabStore) FindLab(ctx context.Context, id BreakItLabID) (BreakItLab, error) {
	if err := validateBreakItLabID(id); err != nil {
		return BreakItLab{}, err
	}
	value, err := scanLab(store.db.QueryRow(ctx, `SELECT `+labProjection+` FROM academy.break_it_labs WHERE id=$1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return BreakItLab{}, ErrLabNotFound
	}
	if err != nil {
		return BreakItLab{}, mapAcademyReadError("find lab", err)
	}
	return value, nil
}

func (store *PostgreSQLLabStore) ListLabs(ctx context.Context, course CourseID, includeDraft bool, limit, offset int) ([]BreakItLab, int, error) {
	condition := "course_id=$1::uuid AND status<>'draft'"
	if includeDraft {
		condition = "course_id=$1::uuid"
	}
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.break_it_labs WHERE `+condition, course).Scan(&total); err != nil {
		return nil, 0, mapAcademyReadError("count labs", err)
	}
	rows, err := store.db.Query(ctx, `SELECT `+labProjection+` FROM academy.break_it_labs WHERE `+condition+` ORDER BY opens_at,id LIMIT $2 OFFSET $3`, course, limit, offset)
	if err != nil {
		return nil, 0, mapAcademyReadError("list labs", err)
	}
	defer rows.Close()
	items := []BreakItLab{}
	for rows.Next() {
		value, err := scanLab(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, value)
	}
	return items, total, rows.Err()
}

func (store *PostgreSQLLabStore) ListPublicLabs(ctx context.Context, at time.Time, limit, offset int) ([]BreakItLab, int, error) {
	condition := "status IN ('published','archived') AND closes_at<=$1"
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.break_it_labs WHERE `+condition, at).Scan(&total); err != nil {
		return nil, 0, mapAcademyReadError("count public labs", err)
	}
	rows, err := store.db.Query(ctx, `SELECT `+labProjection+` FROM academy.break_it_labs WHERE `+condition+` ORDER BY closes_at DESC,id LIMIT $2 OFFSET $3`, at, limit, offset)
	if err != nil {
		return nil, 0, mapAcademyReadError("list public labs", err)
	}
	defer rows.Close()
	items := []BreakItLab{}
	for rows.Next() {
		v, e := scanLab(rows)
		if e != nil {
			return nil, 0, e
		}
		items = append(items, v)
	}
	return items, total, rows.Err()
}

func (store *PostgreSQLLabStore) FindPublicLab(ctx context.Context, id BreakItLabID, at time.Time) (PublicLabDetail, error) {
	lab, err := scanLab(store.db.QueryRow(ctx, `SELECT `+labProjection+` FROM academy.break_it_labs WHERE id=$1::uuid AND status IN ('published','archived') AND closes_at<=$2`, id, at))
	if errors.Is(err, pgx.ErrNoRows) {
		return PublicLabDetail{}, ErrLabNotFound
	}
	if err != nil {
		return PublicLabDetail{}, mapAcademyReadError("find public lab", err)
	}
	rows, err := store.db.Query(ctx, `SELECT winner.id::text,winner.lab_id::text,winner.submission_id::text,winner.review_id::text,winner.selected_by_user_id::text,winner.citation,winner.selected_at,revision.proposed_fix,COALESCE(profile.first_name,''),COALESCE(profile.last_name,'') FROM academy.lab_winners winner JOIN academy.lab_submissions submission ON submission.id=winner.submission_id JOIN academy.lab_submission_revisions revision ON revision.id=submission.current_revision_id JOIN academy.enrollments enrollment ON enrollment.id=submission.enrollment_id LEFT JOIN academy.application_profiles profile ON profile.application_id=enrollment.application_id WHERE winner.lab_id=$1::uuid ORDER BY winner.selected_at,winner.id`, id)
	if err != nil {
		return PublicLabDetail{}, mapAcademyReadError("list public lab winners", err)
	}
	defer rows.Close()
	winners := []PublicLabWinner{}
	for rows.Next() {
		var w LabWinner
		var wid, lid, sid, rid, uid, fix, first, last string
		if err := rows.Scan(&wid, &lid, &sid, &rid, &uid, &w.Citation, &w.SelectedAt, &fix, &first, &last); err != nil {
			return PublicLabDetail{}, err
		}
		w.ID = LabWinnerID(wid)
		w.LabID = BreakItLabID(lid)
		w.SubmissionID = LabSubmissionID(sid)
		w.ReviewID = LabSubmissionReviewID(rid)
		w.SelectedByUserID = UserID(uid)
		winners = append(winners, PublicLabWinner{Winner: w, ProposedFix: fix, FirstName: first, LastName: last})
	}
	return PublicLabDetail{Lab: lab, Winners: winners}, rows.Err()
}

func (store *PostgreSQLLabStore) SubmitLabRevision(ctx context.Context, labID BreakItLabID, enrollmentID EnrollmentID, proposedSubmission LabSubmissionID, revisionID LabSubmissionRevisionID, fix string, at time.Time) (LabSubmission, bool, error) {
	created := false
	var actualID LabSubmissionID
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		lab, err := scanLab(tx.QueryRow(ctx, `SELECT `+labProjection+` FROM academy.break_it_labs WHERE id=$1::uuid FOR SHARE`, labID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLabNotFound
		}
		if err != nil {
			return err
		}
		enrollment, err := scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentProjection+` FROM academy.enrollments WHERE id=$1::uuid FOR UPDATE`, enrollmentID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLabForbidden
		}
		if err != nil {
			return err
		}
		if lab.Phase(at) != BreakItLabPhaseOpen || enrollment.CourseID != lab.CourseID || !enrollment.CanAccess() {
			return ErrLabConflict
		}
		current, findErr := scanLabSubmission(tx.QueryRow(ctx, `SELECT `+labSubmissionProjection+` FROM academy.lab_submissions WHERE lab_id=$1::uuid AND enrollment_id=$2::uuid FOR UPDATE`, labID, enrollmentID))
		number := 1
		actualID = proposedSubmission
		if findErr == nil {
			if current.Status == LabSubmissionAccepted || current.RevisionCount >= MaximumLabRevisions {
				return ErrLabConflict
			}
			actualID = current.ID
			number = current.RevisionCount + 1
		} else if !errors.Is(findErr, pgx.ErrNoRows) {
			return findErr
		} else {
			created = true
		}
		revision, err := NewLabSubmissionRevision(revisionID, actualID, number, fix, at)
		if err != nil {
			return err
		}
		if created {
			if _, err = tx.Exec(ctx, `INSERT INTO academy.lab_submissions (id,lab_id,enrollment_id,course_id,user_id,current_revision_id,current_review_id,status,revision_count,submitted_at,updated_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6::uuid,NULL,'pending',1,$7,$7)`, actualID, lab.ID, enrollment.ID, enrollment.CourseID, enrollment.UserID, revision.ID, at); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO academy.lab_submission_revisions (id,submission_id,revision_number,proposed_fix,submitted_at) VALUES ($1::uuid,$2::uuid,$3,$4,$5)`, revision.ID, actualID, number, revision.ProposedFix, at); err != nil {
			return err
		}
		if !created {
			command, err := tx.Exec(ctx, `UPDATE academy.lab_submissions SET current_revision_id=$2::uuid,current_review_id=NULL,status='pending',revision_count=$3,updated_at=$4 WHERE id=$1::uuid AND current_revision_id=$5::uuid`, actualID, revision.ID, number, at, current.CurrentRevisionID)
			if err != nil {
				return err
			}
			if command.RowsAffected() != 1 {
				return ErrLabConflict
			}
		}
		typeName, operation := AcademyLabSubmittedEventType, "lab_submitted"
		if !created {
			typeName, operation = AcademyLabResubmittedEventType, "lab_resubmitted"
		}
		return enqueueLabEvent(ctx, tx, typeName, operation, lab, enrollment.UserID, &actualID, &revision.ID, nil, nil, at)
	})
	if err != nil {
		return LabSubmission{}, false, mapLabWriteError("submit lab revision", err)
	}
	result, err := loadLabSubmission(ctx, store.db, actualID)
	return result, created, err
}

func (store *PostgreSQLLabStore) FindLearnerLabSubmission(ctx context.Context, lab BreakItLabID, enrollment EnrollmentID) (LabSubmission, error) {
	var id string
	err := store.db.QueryRow(ctx, `SELECT id::text FROM academy.lab_submissions WHERE lab_id=$1::uuid AND enrollment_id=$2::uuid`, lab, enrollment).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return LabSubmission{}, ErrLabSubmissionNotFound
	}
	if err != nil {
		return LabSubmission{}, mapAcademyReadError("find learner lab submission", err)
	}
	return loadLabSubmission(ctx, store.db, LabSubmissionID(id))
}
func (store *PostgreSQLLabStore) FindLabSubmission(ctx context.Context, id LabSubmissionID) (LabSubmission, BreakItLab, error) {
	submission, err := loadLabSubmission(ctx, store.db, id)
	if err != nil {
		return LabSubmission{}, BreakItLab{}, err
	}
	lab, err := store.FindLab(ctx, submission.LabID)
	return submission, lab, err
}

func (store *PostgreSQLLabStore) ListLabSubmissions(ctx context.Context, lab BreakItLabID, limit, offset int) ([]LabSubmissionEntry, int, error) {
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.lab_submissions WHERE lab_id=$1::uuid`, lab).Scan(&total); err != nil {
		return nil, 0, mapAcademyReadError("count lab submissions", err)
	}
	rows, err := store.db.Query(ctx, `SELECT submission.id::text,COALESCE(profile.first_name,''),COALESCE(profile.last_name,'') FROM academy.lab_submissions submission JOIN academy.enrollments enrollment ON enrollment.id=submission.enrollment_id LEFT JOIN academy.application_profiles profile ON profile.application_id=enrollment.application_id WHERE submission.lab_id=$1::uuid ORDER BY submission.updated_at DESC,submission.id LIMIT $2 OFFSET $3`, lab, limit, offset)
	if err != nil {
		return nil, 0, mapAcademyReadError("list lab submissions", err)
	}
	defer rows.Close()
	type raw struct {
		id          LabSubmissionID
		first, last string
	}
	values := []raw{}
	for rows.Next() {
		var id, first, last string
		if err := rows.Scan(&id, &first, &last); err != nil {
			return nil, 0, err
		}
		values = append(values, raw{LabSubmissionID(id), first, last})
	}
	items := []LabSubmissionEntry{}
	for _, v := range values {
		sub, err := loadLabSubmission(ctx, store.db, v.id)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, LabSubmissionEntry{Submission: sub, FirstName: v.first, LastName: v.last})
	}
	return items, total, rows.Err()
}

func (store *PostgreSQLLabStore) ReviewLabSubmission(ctx context.Context, id LabSubmissionReviewID, submissionID LabSubmissionID, revisionID LabSubmissionRevisionID, expected *LabSubmissionReviewID, actor UserID, decision LabReviewDecision, feedback string, at time.Time, required bool) (LabSubmission, LabSubmissionReview, error) {
	var review LabSubmissionReview
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		sub, err := scanLabSubmission(tx.QueryRow(ctx, `SELECT `+labSubmissionProjection+` FROM academy.lab_submissions WHERE id=$1::uuid FOR UPDATE`, submissionID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLabSubmissionNotFound
		}
		if err != nil {
			return err
		}
		lab, err := scanLab(tx.QueryRow(ctx, `SELECT `+labProjection+` FROM academy.break_it_labs WHERE id=$1::uuid FOR SHARE`, sub.LabID))
		if err != nil {
			return err
		}
		if err := revalidateLabManager(ctx, tx, lab.CourseID, actor, at, required); err != nil {
			return err
		}
		review, err = NewLabSubmissionReview(id, sub, revisionID, actor, decision, feedback, expected, at)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO academy.lab_submission_reviews (id,submission_id,revision_id,reviewer_user_id,decision,feedback,supersedes_review_id,reviewed_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7::uuid,$8)`, review.ID, review.SubmissionID, review.RevisionID, review.ReviewerUserID, review.Decision, review.Feedback, nullableLabReviewID(expected), review.ReviewedAt); err != nil {
			return err
		}
		command, err := tx.Exec(ctx, `UPDATE academy.lab_submissions SET current_review_id=$2::uuid,status=$3,updated_at=$4 WHERE id=$1::uuid AND current_revision_id=$5::uuid AND current_review_id IS NOT DISTINCT FROM $6::uuid`, sub.ID, review.ID, review.Decision, at, revisionID, nullableLabReviewID(expected))
		if err != nil {
			return err
		}
		if command.RowsAffected() != 1 {
			return ErrLabConflict
		}
		return enqueueLabEvent(ctx, tx, AcademyLabReviewedEventType, "lab_reviewed", lab, actor, &sub.ID, &revisionID, &review.ID, nil, at)
	})
	if err != nil {
		return LabSubmission{}, LabSubmissionReview{}, mapLabWriteError("review lab submission", err)
	}
	sub, err := loadLabSubmission(ctx, store.db, submissionID)
	return sub, review, err
}

func (store *PostgreSQLLabStore) SelectLabWinner(ctx context.Context, id LabWinnerID, submissionID LabSubmissionID, actor UserID, citation string, at time.Time, required bool) (LabSubmission, LabWinner, error) {
	var winner LabWinner
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		sub, err := scanLabSubmission(tx.QueryRow(ctx, `SELECT `+labSubmissionProjection+` FROM academy.lab_submissions WHERE id=$1::uuid FOR UPDATE`, submissionID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLabSubmissionNotFound
		}
		if err != nil {
			return err
		}
		lab, err := scanLab(tx.QueryRow(ctx, `SELECT `+labProjection+` FROM academy.break_it_labs WHERE id=$1::uuid FOR SHARE`, sub.LabID))
		if err != nil {
			return err
		}
		if err := revalidateLabManager(ctx, tx, lab.CourseID, actor, at, required); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.lab_winners WHERE submission_id=$1::uuid)`, sub.ID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrLabConflict
		}
		winner, err = NewLabWinner(id, lab, sub, actor, citation, at)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO academy.lab_winners (id,lab_id,submission_id,review_id,selected_by_user_id,citation,selected_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6,$7)`, winner.ID, winner.LabID, winner.SubmissionID, winner.ReviewID, winner.SelectedByUserID, winner.Citation, winner.SelectedAt); err != nil {
			return err
		}
		return enqueueLabEvent(ctx, tx, AcademyLabWinnerEventType, "lab_winner_selected", lab, actor, &sub.ID, &sub.CurrentRevisionID, sub.CurrentReviewID, &winner.ID, at)
	})
	if err != nil {
		return LabSubmission{}, LabWinner{}, mapLabWriteError("select lab winner", err)
	}
	sub, err := loadLabSubmission(ctx, store.db, submissionID)
	return sub, winner, err
}

func loadLabSubmission(ctx context.Context, db database.DBTX, id LabSubmissionID) (LabSubmission, error) {
	sub, err := scanLabSubmission(db.QueryRow(ctx, `SELECT `+labSubmissionProjection+` FROM academy.lab_submissions WHERE id=$1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return LabSubmission{}, ErrLabSubmissionNotFound
	}
	if err != nil {
		return LabSubmission{}, mapAcademyReadError("load lab submission", err)
	}
	rows, err := db.Query(ctx, `SELECT id::text,submission_id::text,revision_number,proposed_fix,submitted_at FROM academy.lab_submission_revisions WHERE submission_id=$1::uuid ORDER BY revision_number`, id)
	if err != nil {
		return LabSubmission{}, err
	}
	for rows.Next() {
		var r LabSubmissionRevision
		var rid, sid string
		if err := rows.Scan(&rid, &sid, &r.RevisionNumber, &r.ProposedFix, &r.SubmittedAt); err != nil {
			rows.Close()
			return LabSubmission{}, err
		}
		r.ID = LabSubmissionRevisionID(rid)
		r.SubmissionID = LabSubmissionID(sid)
		sub.Revisions = append(sub.Revisions, r)
	}
	rows.Close()
	reviewRows, err := db.Query(ctx, `SELECT id::text,submission_id::text,revision_id::text,reviewer_user_id::text,decision,feedback,supersedes_review_id::text,reviewed_at FROM academy.lab_submission_reviews WHERE submission_id=$1::uuid ORDER BY reviewed_at,id`, id)
	if err != nil {
		return LabSubmission{}, err
	}
	for reviewRows.Next() {
		var r LabSubmissionReview
		var rid, sid, revid, uid string
		var supersedes *string
		if err := reviewRows.Scan(&rid, &sid, &revid, &uid, &r.Decision, &r.Feedback, &supersedes, &r.ReviewedAt); err != nil {
			reviewRows.Close()
			return LabSubmission{}, err
		}
		r.ID = LabSubmissionReviewID(rid)
		r.SubmissionID = LabSubmissionID(sid)
		r.RevisionID = LabSubmissionRevisionID(revid)
		r.ReviewerUserID = UserID(uid)
		if supersedes != nil {
			v := LabSubmissionReviewID(*supersedes)
			r.SupersedesReviewID = &v
		}
		sub.Reviews = append(sub.Reviews, r)
	}
	reviewRows.Close()
	var w LabWinner
	var wid, lid, sid, rid, uid string
	err = db.QueryRow(ctx, `SELECT id::text,lab_id::text,submission_id::text,review_id::text,selected_by_user_id::text,citation,selected_at FROM academy.lab_winners WHERE submission_id=$1::uuid`, id).Scan(&wid, &lid, &sid, &rid, &uid, &w.Citation, &w.SelectedAt)
	if err == nil {
		w.ID = LabWinnerID(wid)
		w.LabID = BreakItLabID(lid)
		w.SubmissionID = LabSubmissionID(sid)
		w.ReviewID = LabSubmissionReviewID(rid)
		w.SelectedByUserID = UserID(uid)
		sub.Winner = &w
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return LabSubmission{}, err
	}
	return sub, nil
}

type labScanner interface{ Scan(...any) error }

func scanLab(row labScanner) (BreakItLab, error) {
	var v BreakItLab
	var id, course, created string
	var pubBy, archBy *string
	var status string
	if err := row.Scan(&id, &course, &v.Title, &v.Scenario, &v.BrokenArtifact, &v.OfficialSolution, &v.OpensAt, &v.ClosesAt, &status, &created, &pubBy, &v.PublishedAt, &archBy, &v.ArchivedAt, &v.CreatedAt, &v.UpdatedAt); err != nil {
		return BreakItLab{}, err
	}
	v.ID = BreakItLabID(id)
	v.CourseID = CourseID(course)
	v.Status = BreakItLabStatus(status)
	v.CreatedByUserID = UserID(created)
	if pubBy != nil {
		x := UserID(*pubBy)
		v.PublishedByUserID = &x
	}
	if archBy != nil {
		x := UserID(*archBy)
		v.ArchivedByUserID = &x
	}
	return v, nil
}
func scanLabSubmission(row labScanner) (LabSubmission, error) {
	var v LabSubmission
	var id, lab, enrollment, course, user, revision, status string
	var review *string
	if err := row.Scan(&id, &lab, &enrollment, &course, &user, &revision, &review, &status, &v.RevisionCount, &v.SubmittedAt, &v.UpdatedAt); err != nil {
		return LabSubmission{}, err
	}
	v.ID = LabSubmissionID(id)
	v.LabID = BreakItLabID(lab)
	v.EnrollmentID = EnrollmentID(enrollment)
	v.CourseID = CourseID(course)
	v.UserID = UserID(user)
	v.CurrentRevisionID = LabSubmissionRevisionID(revision)
	v.Status = LabSubmissionStatus(status)
	if review != nil {
		x := LabSubmissionReviewID(*review)
		v.CurrentReviewID = &x
	}
	return v, nil
}

func revalidateLabManager(ctx context.Context, tx database.Transaction, course CourseID, actor UserID, at time.Time, required bool) error {
	if !required {
		return nil
	}
	active, err := hasActiveInstructorAssignment(ctx, tx, course, actor, at)
	if err != nil {
		return err
	}
	if !active {
		return ErrLabForbidden
	}
	return nil
}
func enqueueLabEvent(ctx context.Context, tx database.Transaction, eventType, operation string, lab BreakItLab, actor UserID, submission *LabSubmissionID, revision *LabSubmissionRevisionID, review *LabSubmissionReviewID, winner *LabWinnerID, at time.Time) error {
	payload := administrationEventPayload{Operation: operation, ActorID: actor, CourseID: &lab.CourseID, BreakItLabID: &lab.ID, LabSubmissionID: submission, LabRevisionID: revision, LabReviewID: review, LabWinnerID: winner, Status: string(lab.Phase(at))}
	return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{Type: eventType, Subject: string(lab.ID), OccurredAt: at, Payload: payload})
}
func nullableLabReviewID(id *LabSubmissionReviewID) any {
	if id == nil {
		return nil
	}
	return *id
}
func mapLabWriteError(operation string, err error) error {
	if errors.Is(err, ErrLabNotFound) || errors.Is(err, ErrLabSubmissionNotFound) || errors.Is(err, ErrLabForbidden) || errors.Is(err, ErrLabConflict) || errors.Is(err, ErrInvalidModel) {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.Code == "23503" || pgErr.Code == "23505" || pgErr.Code == "23514" || pgErr.Code == "P0001" {
			return fmt.Errorf("%s: %w", operation, ErrLabConflict)
		}
		return sanitizedAcademyPostgreSQLError(operation, pgErr)
	}
	return fmt.Errorf("%s: %w", operation, err)
}
