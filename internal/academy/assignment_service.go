package academy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/media"
)

const PermissionAssignmentManage = "academy.assignment.manage"

var (
	ErrAssignmentNotFound           = errors.New("academy assignment not found")
	ErrAssignmentSubmissionNotFound = errors.New("academy assignment submission not found")
	ErrAssignmentForbidden          = errors.New("academy assignment operation is forbidden")
	ErrAssignmentConflict           = errors.New("academy assignment conflicts with current state")
	ErrAssignmentUnavailable        = errors.New("academy assignment service is unavailable")
)

type AssignmentStore interface {
	FindCourse(context.Context, CourseID) (Course, error)
	FindCohort(context.Context, CohortID) (Cohort, error)
	FindPublishedCurriculumWeek(context.Context, CourseID, CurriculumWeekID) (CurriculumWeek, error)
	FindActiveInstructorAssignment(context.Context, CourseID, UserID, time.Time) (CourseInstructorAssignment, error)
	FindAssignmentEnrollment(context.Context, UserID, CourseID) (Enrollment, error)

	CreateAssignment(context.Context, Assignment, UserID, bool) (Assignment, error)
	UpdateAssignment(context.Context, Assignment, time.Time, UserID, bool) (Assignment, error)
	FindAssignment(context.Context, AssignmentID) (Assignment, error)
	ListAssignments(context.Context, CourseID, int, int) ([]Assignment, int, error)

	SubmitAssignmentRevision(
		context.Context,
		AssignmentID,
		EnrollmentID,
		AssignmentSubmissionID,
		AssignmentSubmissionRevisionID,
		[]AssignmentSubmissionFileID,
		string,
		string,
		[]AssignmentFileDraft,
		time.Time,
	) (AssignmentSubmission, bool, error)
	FindLearnerAssignmentSubmission(context.Context, AssignmentID, EnrollmentID) (AssignmentSubmission, error)
	FindAssignmentSubmission(context.Context, AssignmentSubmissionID) (AssignmentSubmission, Assignment, error)
	ListAssignmentSubmissions(context.Context, AssignmentID, int, int) ([]AssignmentSubmissionEntry, int, error)
	GradeAssignmentSubmission(
		context.Context,
		AssignmentGradeID,
		AssignmentSubmissionID,
		AssignmentSubmissionRevisionID,
		*AssignmentGradeID,
		UserID,
		int,
		string,
		time.Time,
		bool,
	) (AssignmentSubmission, AssignmentGrade, error)
}

type AssignmentService struct {
	store      AssignmentStore
	authorizer AdministrationAuthorizer
	ids        AcademyIDGenerator
	clock      AdministrationClock
	media      media.Storage
}

type CreateAssignmentInput struct {
	ActorID          UserID
	CourseID         CourseID
	CurriculumWeekID CurriculumWeekID
	Draft            AssignmentDraft
}

type UpdateAssignmentInput struct {
	ActorID           UserID
	AssignmentID      AssignmentID
	ExpectedUpdatedAt time.Time
	Draft             AssignmentDraft
}

type SubmitAssignmentInput struct {
	ActorID       UserID
	AssignmentID  AssignmentID
	RepositoryURL string
	Comment       string
	Files         []AssignmentFileDraft
}

type GradeAssignmentInput struct {
	ActorID                UserID
	SubmissionID           AssignmentSubmissionID
	ExpectedRevisionID     AssignmentSubmissionRevisionID
	ExpectedCurrentGradeID *AssignmentGradeID
	Score                  int
	Feedback               string
}

type AssignmentResult struct {
	Assignment Assignment
	Status     AssignmentStatus
	CanManage  bool
}

type AssignmentSubmissionResult struct {
	Assignment Assignment
	Submission AssignmentSubmission
	Created    bool
}

func NewAssignmentService(store AssignmentStore, authorizer AdministrationAuthorizer, ids AcademyIDGenerator, clock AdministrationClock) (*AssignmentService, error) {
	if store == nil || authorizer == nil || ids == nil || clock == nil {
		return nil, ErrAssignmentUnavailable
	}
	return &AssignmentService{store: store, authorizer: authorizer, ids: ids, clock: clock}, nil
}

func (service *AssignmentService) Create(ctx context.Context, input CreateAssignmentInput) (AssignmentResult, error) {
	now, err := service.now()
	if err != nil {
		return AssignmentResult{}, err
	}
	requireAssignment, err := service.authorizeManagement(ctx, input.ActorID, input.CourseID, now)
	if err != nil {
		return AssignmentResult{}, err
	}
	course, cohort, week, err := service.deliveryScope(ctx, input.CourseID, input.CurriculumWeekID)
	if err != nil {
		return AssignmentResult{}, err
	}
	if input.Draft.OpensAt.Before(cohort.StartsAt) || input.Draft.DueAt.After(cohort.EndsAt) {
		return AssignmentResult{}, invalidField("assignment_window", "must fit within the cohort schedule")
	}
	id, err := service.newID("assignment")
	if err != nil {
		return AssignmentResult{}, err
	}
	assignment, err := NewAssignment(AssignmentID(id), course, week, input.Draft, input.ActorID, now)
	if err != nil {
		return AssignmentResult{}, err
	}
	stored, err := service.store.CreateAssignment(ctx, assignment, input.ActorID, requireAssignment)
	if err != nil {
		return AssignmentResult{}, service.storeFailure("create assignment", err)
	}
	return AssignmentResult{Assignment: stored, Status: stored.Status(now), CanManage: true}, nil
}

func (service *AssignmentService) Update(ctx context.Context, input UpdateAssignmentInput) (AssignmentResult, error) {
	now, err := service.now()
	if err != nil {
		return AssignmentResult{}, err
	}
	current, err := service.store.FindAssignment(ctx, input.AssignmentID)
	if err != nil {
		return AssignmentResult{}, service.storeFailure("find assignment", err)
	}
	requireAssignment, err := service.authorizeManagement(ctx, input.ActorID, current.CourseID, now)
	if err != nil {
		return AssignmentResult{}, err
	}
	course, err := service.store.FindCourse(ctx, current.CourseID)
	if err != nil {
		return AssignmentResult{}, service.storeFailure("find assignment course", err)
	}
	cohort, err := service.store.FindCohort(ctx, course.CohortID)
	if err != nil {
		return AssignmentResult{}, service.storeFailure("find assignment cohort", err)
	}
	if input.Draft.OpensAt.Before(cohort.StartsAt) || input.Draft.DueAt.After(cohort.EndsAt) {
		return AssignmentResult{}, invalidField("assignment_window", "must fit within the cohort schedule")
	}
	candidate, err := current.Update(input.Draft, input.ExpectedUpdatedAt, now)
	if err != nil {
		return AssignmentResult{}, err
	}
	stored, err := service.store.UpdateAssignment(ctx, candidate, input.ExpectedUpdatedAt.UTC(), input.ActorID, requireAssignment)
	if err != nil {
		return AssignmentResult{}, service.storeFailure("update assignment", err)
	}
	return AssignmentResult{Assignment: stored, Status: stored.Status(now), CanManage: true}, nil
}

func (service *AssignmentService) List(ctx context.Context, actorID UserID, courseID CourseID, limit, offset int) (AssignmentPage, bool, error) {
	if err := validateAdministrationListLimit(limit); err != nil || offset < 0 || offset > 1_000_000 {
		if err != nil {
			return AssignmentPage{}, false, err
		}
		return AssignmentPage{}, false, invalidField("list_offset", "must be between 0 and 1000000")
	}
	now, err := service.now()
	if err != nil {
		return AssignmentPage{}, false, err
	}
	canManage, err := service.authorizeRead(ctx, actorID, courseID, now)
	if err != nil {
		return AssignmentPage{}, false, err
	}
	items, total, err := service.store.ListAssignments(ctx, courseID, limit, offset)
	if err != nil {
		return AssignmentPage{}, false, service.storeFailure("list assignments", err)
	}
	return AssignmentPage{Items: items, Total: total, Limit: limit, Offset: offset}, canManage, nil
}

func (service *AssignmentService) Submit(ctx context.Context, input SubmitAssignmentInput) (AssignmentSubmissionResult, error) {
	now, err := service.now()
	if err != nil {
		return AssignmentSubmissionResult{}, err
	}
	if err := validateUserID("actor_id", input.ActorID); err != nil {
		return AssignmentSubmissionResult{}, err
	}
	assignment, err := service.store.FindAssignment(ctx, input.AssignmentID)
	if err != nil {
		return AssignmentSubmissionResult{}, service.storeFailure("find assignment", err)
	}
	if assignment.Status(now) != AssignmentStatusOpen {
		return AssignmentSubmissionResult{}, ErrAssignmentConflict
	}
	enrollment, err := service.store.FindAssignmentEnrollment(ctx, input.ActorID, assignment.CourseID)
	if err != nil {
		if errors.Is(err, ErrEnrollmentNotFound) {
			return AssignmentSubmissionResult{}, ErrAssignmentForbidden
		}
		return AssignmentSubmissionResult{}, service.storeFailure("find assignment enrollment", err)
	}
	if !enrollment.CanAccess() || enrollment.ActivatedAt == nil || enrollment.CourseID != assignment.CourseID {
		return AssignmentSubmissionResult{}, ErrAssignmentForbidden
	}
	existing, findErr := service.store.FindLearnerAssignmentSubmission(ctx, assignment.ID, enrollment.ID)
	if findErr == nil && (existing.Status == AssignmentSubmissionPassed || existing.RevisionCount >= MaximumAssignmentRevisions) {
		return AssignmentSubmissionResult{}, ErrAssignmentConflict
	}
	if findErr != nil && !errors.Is(findErr, ErrAssignmentSubmissionNotFound) {
		return AssignmentSubmissionResult{}, service.storeFailure("find existing assignment submission", findErr)
	}
	submissionID, err := service.newID("assignment submission")
	if err != nil {
		return AssignmentSubmissionResult{}, err
	}
	revisionID, err := service.newID("assignment submission revision")
	if err != nil {
		return AssignmentSubmissionResult{}, err
	}
	fileIDs := make([]AssignmentSubmissionFileID, len(input.Files))
	for index := range input.Files {
		id, idErr := service.newID("assignment submission file")
		if idErr != nil {
			return AssignmentSubmissionResult{}, idErr
		}
		fileIDs[index] = AssignmentSubmissionFileID(id)
	}
	// Validate the request before entering the transaction; the repository repeats
	// the validation after it knows the authoritative revision number.
	if _, err := NewAssignmentSubmissionRevision(
		AssignmentSubmissionRevisionID(revisionID), AssignmentSubmissionID(submissionID), 1,
		input.RepositoryURL, input.Comment, fileIDs, input.Files, assignment, input.ActorID, now,
	); err != nil {
		return AssignmentSubmissionResult{}, err
	}
	// Files must exist in private storage with server-verified metadata. Reused
	// references must belong to this learner AND this exact assignment.
	for _, file := range input.Files {
		if service.media == nil {
			return AssignmentSubmissionResult{}, ErrAssignmentUnavailable
		}
		if !strings.HasPrefix(file.ObjectKey, assignmentUploadPrefix(input.ActorID, assignment.ID)) {
			return AssignmentSubmissionResult{}, ErrAssignmentForbidden
		}
		if err := service.media.Verify(ctx, file.ObjectKey, assignmentFileMetadata(file)); err != nil {
			if errors.Is(err, media.ErrMismatch) {
				return AssignmentSubmissionResult{}, invalidField("assignment_files", "must match uploaded content")
			}
			return AssignmentSubmissionResult{}, ErrAssignmentUnavailable
		}
	}
	submission, created, err := service.store.SubmitAssignmentRevision(
		ctx, assignment.ID, enrollment.ID, AssignmentSubmissionID(submissionID),
		AssignmentSubmissionRevisionID(revisionID), fileIDs,
		input.RepositoryURL, input.Comment, input.Files, now,
	)
	if err != nil {
		return AssignmentSubmissionResult{}, service.storeFailure("submit assignment revision", err)
	}
	return AssignmentSubmissionResult{Assignment: assignment, Submission: submission, Created: created}, nil
}

func (service *AssignmentService) MySubmission(ctx context.Context, actorID UserID, assignmentID AssignmentID) (AssignmentSubmissionResult, error) {
	if _, err := service.now(); err != nil {
		return AssignmentSubmissionResult{}, err
	}
	assignment, err := service.store.FindAssignment(ctx, assignmentID)
	if err != nil {
		return AssignmentSubmissionResult{}, service.storeFailure("find assignment", err)
	}
	enrollment, err := service.store.FindAssignmentEnrollment(ctx, actorID, assignment.CourseID)
	if err != nil || (enrollment.Status != EnrollmentStatusActive && enrollment.Status != EnrollmentStatusCompleted) ||
		(enrollment.Status == EnrollmentStatusActive && !enrollment.CanAccess()) {
		if err != nil && !errors.Is(err, ErrEnrollmentNotFound) {
			return AssignmentSubmissionResult{}, service.storeFailure("find assignment enrollment", err)
		}
		return AssignmentSubmissionResult{}, ErrAssignmentForbidden
	}
	submission, err := service.store.FindLearnerAssignmentSubmission(ctx, assignment.ID, enrollment.ID)
	if err != nil {
		return AssignmentSubmissionResult{}, service.storeFailure("find learner assignment submission", err)
	}
	return AssignmentSubmissionResult{Assignment: assignment, Submission: submission}, nil
}

func (service *AssignmentService) ListSubmissions(ctx context.Context, actorID UserID, assignmentID AssignmentID, limit, offset int) (AssignmentSubmissionPage, error) {
	if err := validateAdministrationListLimit(limit); err != nil || offset < 0 || offset > 1_000_000 {
		if err != nil {
			return AssignmentSubmissionPage{}, err
		}
		return AssignmentSubmissionPage{}, invalidField("list_offset", "must be between 0 and 1000000")
	}
	now, err := service.now()
	if err != nil {
		return AssignmentSubmissionPage{}, err
	}
	assignment, err := service.store.FindAssignment(ctx, assignmentID)
	if err != nil {
		return AssignmentSubmissionPage{}, service.storeFailure("find assignment", err)
	}
	if _, err := service.authorizeManagement(ctx, actorID, assignment.CourseID, now); err != nil {
		return AssignmentSubmissionPage{}, err
	}
	items, total, err := service.store.ListAssignmentSubmissions(ctx, assignment.ID, limit, offset)
	if err != nil {
		return AssignmentSubmissionPage{}, service.storeFailure("list assignment submissions", err)
	}
	return AssignmentSubmissionPage{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func (service *AssignmentService) Grade(ctx context.Context, input GradeAssignmentInput) (AssignmentSubmissionResult, AssignmentGrade, error) {
	now, err := service.now()
	if err != nil {
		return AssignmentSubmissionResult{}, AssignmentGrade{}, err
	}
	submission, assignment, err := service.store.FindAssignmentSubmission(ctx, input.SubmissionID)
	if err != nil {
		return AssignmentSubmissionResult{}, AssignmentGrade{}, service.storeFailure("find assignment submission", err)
	}
	requireAssignment, err := service.authorizeManagement(ctx, input.ActorID, assignment.CourseID, now)
	if err != nil {
		return AssignmentSubmissionResult{}, AssignmentGrade{}, err
	}
	if submission.CurrentRevisionID != input.ExpectedRevisionID {
		return AssignmentSubmissionResult{}, AssignmentGrade{}, ErrAssignmentConflict
	}
	gradeID, err := service.newID("assignment grade")
	if err != nil {
		return AssignmentSubmissionResult{}, AssignmentGrade{}, err
	}
	if _, err := NewAssignmentGrade(
		AssignmentGradeID(gradeID), submission, input.ExpectedRevisionID,
		input.ActorID, input.Score, input.Feedback, input.ExpectedCurrentGradeID,
		assignment, now,
	); err != nil {
		return AssignmentSubmissionResult{}, AssignmentGrade{}, err
	}
	stored, grade, err := service.store.GradeAssignmentSubmission(
		ctx, AssignmentGradeID(gradeID), submission.ID, input.ExpectedRevisionID,
		input.ExpectedCurrentGradeID, input.ActorID, input.Score, input.Feedback,
		now, requireAssignment,
	)
	if err != nil {
		return AssignmentSubmissionResult{}, AssignmentGrade{}, service.storeFailure("grade assignment submission", err)
	}
	return AssignmentSubmissionResult{Assignment: assignment, Submission: stored}, grade, nil
}

func (service *AssignmentService) deliveryScope(ctx context.Context, courseID CourseID, weekID CurriculumWeekID) (Course, Cohort, CurriculumWeek, error) {
	course, err := service.store.FindCourse(ctx, courseID)
	if err != nil {
		return Course{}, Cohort{}, CurriculumWeek{}, service.storeFailure("find assignment course", err)
	}
	if course.Status != CourseStatusPublished || course.PublishedCurriculumVersionID == nil {
		return Course{}, Cohort{}, CurriculumWeek{}, ErrAssignmentConflict
	}
	cohort, err := service.store.FindCohort(ctx, course.CohortID)
	if err != nil {
		return Course{}, Cohort{}, CurriculumWeek{}, service.storeFailure("find assignment cohort", err)
	}
	if cohort.Status == CohortStatusCompleted || cohort.Status == CohortStatusCancelled {
		return Course{}, Cohort{}, CurriculumWeek{}, ErrAssignmentConflict
	}
	week, err := service.store.FindPublishedCurriculumWeek(ctx, course.ID, weekID)
	if err != nil {
		return Course{}, Cohort{}, CurriculumWeek{}, service.storeFailure("find published assignment week", err)
	}
	return course, cohort, week, nil
}

func (service *AssignmentService) authorizeManagement(ctx context.Context, actorID UserID, courseID CourseID, at time.Time) (bool, error) {
	if err := validateUserID("actor_id", actorID); err != nil {
		return false, err
	}
	if err := validateCourseID(courseID); err != nil {
		return false, err
	}
	admin, err := service.authorizer.HasPermission(ctx, actorID, PermissionCourseAdminister)
	if err != nil {
		return false, fmt.Errorf("%w: authorize assignment administration: %v", ErrAssignmentUnavailable, err)
	}
	if admin {
		return false, nil
	}
	manager, err := service.authorizer.HasPermission(ctx, actorID, PermissionAssignmentManage)
	if err != nil {
		return false, fmt.Errorf("%w: authorize assignment management: %v", ErrAssignmentUnavailable, err)
	}
	if !manager {
		return false, ErrAssignmentForbidden
	}
	assignment, err := service.store.FindActiveInstructorAssignment(ctx, courseID, actorID, at)
	if err != nil {
		if errors.Is(err, ErrActiveInstructorAssignmentNotFound) {
			return false, ErrAssignmentForbidden
		}
		return false, service.storeFailure("find assignment course instructor", err)
	}
	if !assignment.CanManage(courseID, actorID, at) {
		return false, ErrAssignmentForbidden
	}
	return true, nil
}

func (service *AssignmentService) authorizeRead(ctx context.Context, actorID UserID, courseID CourseID, at time.Time) (bool, error) {
	if _, err := service.authorizeManagement(ctx, actorID, courseID, at); err == nil {
		return true, nil
	} else if !errors.Is(err, ErrAssignmentForbidden) {
		return false, err
	}
	enrollment, err := service.store.FindAssignmentEnrollment(ctx, actorID, courseID)
	if err != nil {
		if errors.Is(err, ErrEnrollmentNotFound) {
			return false, ErrAssignmentForbidden
		}
		return false, service.storeFailure("find assignment read enrollment", err)
	}
	if (enrollment.Status != EnrollmentStatusActive && enrollment.Status != EnrollmentStatusCompleted) ||
		(enrollment.Status == EnrollmentStatusActive && !enrollment.CanAccess()) {
		return false, ErrAssignmentForbidden
	}
	return false, nil
}

func (service *AssignmentService) now() (time.Time, error) {
	if service == nil || service.store == nil || service.authorizer == nil || service.ids == nil || service.clock == nil {
		return time.Time{}, ErrAssignmentUnavailable
	}
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return time.Time{}, ErrAssignmentUnavailable
	}
	return now, nil
}

func (service *AssignmentService) newID(label string) (string, error) {
	id, err := service.ids.NewID()
	if err != nil || !isCanonicalUUID(id) {
		return "", fmt.Errorf("%w: %s", ErrAcademyIDGenerationFailed, label)
	}
	return id, nil
}

func (service *AssignmentService) storeFailure(operation string, err error) error {
	if errors.Is(err, ErrAssignmentNotFound) || errors.Is(err, ErrAssignmentSubmissionNotFound) ||
		errors.Is(err, ErrCurriculumWeekNotFound) || errors.Is(err, ErrCourseNotFound) ||
		errors.Is(err, ErrCohortNotFound) || errors.Is(err, ErrEnrollmentNotFound) ||
		errors.Is(err, ErrAssignmentForbidden) || errors.Is(err, ErrAssignmentConflict) ||
		errors.Is(err, ErrConcurrentAdministrationUpdate) || errors.Is(err, ErrInvalidModel) {
		return err
	}
	return fmt.Errorf("%w: %s: %v", ErrAssignmentUnavailable, operation, err)
}
