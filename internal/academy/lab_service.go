package academy

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const PermissionLabManage = "academy.lab.manage"

var (
	ErrLabNotFound           = errors.New("academy lab not found")
	ErrLabSubmissionNotFound = errors.New("academy lab submission not found")
	ErrLabForbidden          = errors.New("academy lab operation is forbidden")
	ErrLabConflict           = errors.New("academy lab conflicts with current state")
	ErrLabUnavailable        = errors.New("academy lab service is unavailable")
)

type LabSubmissionEntry struct {
	Submission          LabSubmission
	FirstName, LastName string
}
type LabPage struct {
	Items                []BreakItLab
	Total, Limit, Offset int
}
type LabSubmissionPage struct {
	Items                []LabSubmissionEntry
	Total, Limit, Offset int
}
type PublicLabWinner struct {
	Winner                           LabWinner
	ProposedFix, FirstName, LastName string
}
type PublicLabDetail struct {
	Lab     BreakItLab
	Winners []PublicLabWinner
}

type LabStore interface {
	FindCourse(context.Context, CourseID) (Course, error)
	FindCohort(context.Context, CohortID) (Cohort, error)
	FindActiveInstructorAssignment(context.Context, CourseID, UserID, time.Time) (CourseInstructorAssignment, error)
	FindLabEnrollment(context.Context, UserID, CourseID) (Enrollment, error)
	CreateLab(context.Context, BreakItLab, UserID, bool) (BreakItLab, error)
	UpdateLab(context.Context, BreakItLab, time.Time, UserID, bool) (BreakItLab, error)
	PublishLab(context.Context, BreakItLabID, time.Time, time.Time, UserID, bool) (BreakItLab, error)
	ArchiveLab(context.Context, BreakItLabID, time.Time, time.Time, UserID, bool) (BreakItLab, error)
	FindLab(context.Context, BreakItLabID) (BreakItLab, error)
	ListLabs(context.Context, CourseID, bool, int, int) ([]BreakItLab, int, error)
	ListPublicLabs(context.Context, time.Time, int, int) ([]BreakItLab, int, error)
	FindPublicLab(context.Context, BreakItLabID, time.Time) (PublicLabDetail, error)
	SubmitLabRevision(context.Context, BreakItLabID, EnrollmentID, LabSubmissionID, LabSubmissionRevisionID, string, time.Time) (LabSubmission, bool, error)
	FindLearnerLabSubmission(context.Context, BreakItLabID, EnrollmentID) (LabSubmission, error)
	FindLabSubmission(context.Context, LabSubmissionID) (LabSubmission, BreakItLab, error)
	ListLabSubmissions(context.Context, BreakItLabID, int, int) ([]LabSubmissionEntry, int, error)
	ReviewLabSubmission(context.Context, LabSubmissionReviewID, LabSubmissionID, LabSubmissionRevisionID, *LabSubmissionReviewID, UserID, LabReviewDecision, string, time.Time, bool) (LabSubmission, LabSubmissionReview, error)
	SelectLabWinner(context.Context, LabWinnerID, LabSubmissionID, UserID, string, time.Time, bool) (LabSubmission, LabWinner, error)
}

type LabService struct {
	store      LabStore
	authorizer AdministrationAuthorizer
	ids        AcademyIDGenerator
	clock      AdministrationClock
}

type CreateLabInput struct {
	ActorID  UserID
	CourseID CourseID
	Draft    BreakItLabDraft
}
type UpdateLabInput struct {
	ActorID           UserID
	LabID             BreakItLabID
	ExpectedUpdatedAt time.Time
	Draft             BreakItLabDraft
}
type SubmitLabInput struct {
	ActorID     UserID
	LabID       BreakItLabID
	ProposedFix string
}
type ReviewLabInput struct {
	ActorID                 UserID
	SubmissionID            LabSubmissionID
	ExpectedRevisionID      LabSubmissionRevisionID
	ExpectedCurrentReviewID *LabSubmissionReviewID
	Decision                LabReviewDecision
	Feedback                string
}
type SelectLabWinnerInput struct {
	ActorID      UserID
	SubmissionID LabSubmissionID
	Citation     string
}
type LabResult struct {
	Lab       BreakItLab
	Phase     BreakItLabPhase
	CanManage bool
}
type LabSubmissionResult struct {
	Lab        BreakItLab
	Submission LabSubmission
	Created    bool
}

func NewLabService(store LabStore, authorizer AdministrationAuthorizer, ids AcademyIDGenerator, clock AdministrationClock) (*LabService, error) {
	if store == nil || authorizer == nil || ids == nil || clock == nil {
		return nil, ErrLabUnavailable
	}
	return &LabService{store: store, authorizer: authorizer, ids: ids, clock: clock}, nil
}

func (service *LabService) Create(ctx context.Context, input CreateLabInput) (LabResult, error) {
	now, err := service.now()
	if err != nil {
		return LabResult{}, err
	}
	requireAssignment, err := service.authorizeManagement(ctx, input.ActorID, input.CourseID, now)
	if err != nil {
		return LabResult{}, err
	}
	course, err := service.store.FindCourse(ctx, input.CourseID)
	if err != nil {
		return LabResult{}, service.storeFailure("find lab course", err)
	}
	cohort, err := service.store.FindCohort(ctx, course.CohortID)
	if err != nil {
		return LabResult{}, service.storeFailure("find lab cohort", err)
	}
	if course.Status != CourseStatusPublished || input.Draft.OpensAt.Before(cohort.StartsAt) || input.Draft.ClosesAt.After(cohort.EndsAt) {
		return LabResult{}, ErrLabConflict
	}
	id, err := service.newID("lab")
	if err != nil {
		return LabResult{}, err
	}
	lab, err := NewBreakItLab(BreakItLabID(id), input.CourseID, input.Draft, input.ActorID, now)
	if err != nil {
		return LabResult{}, err
	}
	stored, err := service.store.CreateLab(ctx, lab, input.ActorID, requireAssignment)
	if err != nil {
		return LabResult{}, service.storeFailure("create lab", err)
	}
	return LabResult{Lab: stored, Phase: stored.Phase(now), CanManage: true}, nil
}

func (service *LabService) Update(ctx context.Context, input UpdateLabInput) (LabResult, error) {
	now, err := service.now()
	if err != nil {
		return LabResult{}, err
	}
	current, err := service.store.FindLab(ctx, input.LabID)
	if err != nil {
		return LabResult{}, service.storeFailure("find lab", err)
	}
	requireAssignment, err := service.authorizeManagement(ctx, input.ActorID, current.CourseID, now)
	if err != nil {
		return LabResult{}, err
	}
	course, err := service.store.FindCourse(ctx, current.CourseID)
	if err != nil {
		return LabResult{}, service.storeFailure("find lab course", err)
	}
	cohort, err := service.store.FindCohort(ctx, course.CohortID)
	if err != nil {
		return LabResult{}, service.storeFailure("find lab cohort", err)
	}
	if input.Draft.OpensAt.Before(cohort.StartsAt) || input.Draft.ClosesAt.After(cohort.EndsAt) {
		return LabResult{}, ErrLabConflict
	}
	candidate, err := current.Update(input.Draft, input.ExpectedUpdatedAt, now)
	if err != nil {
		return LabResult{}, err
	}
	stored, err := service.store.UpdateLab(ctx, candidate, input.ExpectedUpdatedAt, input.ActorID, requireAssignment)
	if err != nil {
		return LabResult{}, service.storeFailure("update lab", err)
	}
	return LabResult{Lab: stored, Phase: stored.Phase(now), CanManage: true}, nil
}

func (service *LabService) Publish(ctx context.Context, actor UserID, id BreakItLabID) (LabResult, error) {
	now, err := service.now()
	if err != nil {
		return LabResult{}, err
	}
	lab, err := service.store.FindLab(ctx, id)
	if err != nil {
		return LabResult{}, service.storeFailure("find lab", err)
	}
	requireAssignment, err := service.authorizeManagement(ctx, actor, lab.CourseID, now)
	if err != nil {
		return LabResult{}, err
	}
	if lab.Status != BreakItLabStatusDraft || !now.Before(lab.ClosesAt) {
		return LabResult{}, ErrLabConflict
	}
	stored, err := service.store.PublishLab(ctx, id, lab.UpdatedAt, now, actor, requireAssignment)
	if err != nil {
		return LabResult{}, service.storeFailure("publish lab", err)
	}
	return LabResult{Lab: stored, Phase: stored.Phase(now), CanManage: true}, nil
}

func (service *LabService) Archive(ctx context.Context, actor UserID, id BreakItLabID) (LabResult, error) {
	now, err := service.now()
	if err != nil {
		return LabResult{}, err
	}
	lab, err := service.store.FindLab(ctx, id)
	if err != nil {
		return LabResult{}, service.storeFailure("find lab", err)
	}
	requireAssignment, err := service.authorizeManagement(ctx, actor, lab.CourseID, now)
	if err != nil {
		return LabResult{}, err
	}
	if lab.Phase(now) != BreakItLabPhaseClosed {
		return LabResult{}, ErrLabConflict
	}
	stored, err := service.store.ArchiveLab(ctx, id, lab.UpdatedAt, now, actor, requireAssignment)
	if err != nil {
		return LabResult{}, service.storeFailure("archive lab", err)
	}
	return LabResult{Lab: stored, Phase: stored.Phase(now), CanManage: true}, nil
}

func (service *LabService) List(ctx context.Context, actor UserID, courseID CourseID, limit, offset int) (LabPage, bool, error) {
	if err := validateList(limit, offset); err != nil {
		return LabPage{}, false, err
	}
	now, err := service.now()
	if err != nil {
		return LabPage{}, false, err
	}
	manager, err := service.authorizeRead(ctx, actor, courseID, now)
	if err != nil {
		return LabPage{}, false, err
	}
	items, total, err := service.store.ListLabs(ctx, courseID, manager, limit, offset)
	if err != nil {
		return LabPage{}, false, service.storeFailure("list labs", err)
	}
	return LabPage{Items: items, Total: total, Limit: limit, Offset: offset}, manager, nil
}

func (service *LabService) ListPublic(ctx context.Context, limit, offset int) (LabPage, error) {
	if err := validateList(limit, offset); err != nil {
		return LabPage{}, err
	}
	now, err := service.now()
	if err != nil {
		return LabPage{}, err
	}
	items, total, err := service.store.ListPublicLabs(ctx, now, limit, offset)
	if err != nil {
		return LabPage{}, service.storeFailure("list public labs", err)
	}
	return LabPage{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func (service *LabService) PublicDetail(ctx context.Context, id BreakItLabID) (PublicLabDetail, error) {
	now, err := service.now()
	if err != nil {
		return PublicLabDetail{}, err
	}
	value, err := service.store.FindPublicLab(ctx, id, now)
	if err != nil {
		return PublicLabDetail{}, service.storeFailure("find public lab", err)
	}
	return value, nil
}

func (service *LabService) Submit(ctx context.Context, input SubmitLabInput) (LabSubmissionResult, error) {
	now, err := service.now()
	if err != nil {
		return LabSubmissionResult{}, err
	}
	lab, err := service.store.FindLab(ctx, input.LabID)
	if err != nil {
		return LabSubmissionResult{}, service.storeFailure("find lab", err)
	}
	if lab.Phase(now) != BreakItLabPhaseOpen {
		return LabSubmissionResult{}, ErrLabConflict
	}
	enrollment, err := service.store.FindLabEnrollment(ctx, input.ActorID, lab.CourseID)
	if errors.Is(err, ErrEnrollmentNotFound) {
		return LabSubmissionResult{}, ErrLabForbidden
	}
	if err != nil {
		return LabSubmissionResult{}, service.storeFailure("find lab enrollment", err)
	}
	if !enrollment.CanAccess() || enrollment.ActivatedAt == nil {
		return LabSubmissionResult{}, ErrLabForbidden
	}
	existing, findErr := service.store.FindLearnerLabSubmission(ctx, lab.ID, enrollment.ID)
	if findErr == nil && (existing.Status == LabSubmissionAccepted || existing.RevisionCount >= MaximumLabRevisions) {
		return LabSubmissionResult{}, ErrLabConflict
	}
	if findErr != nil && !errors.Is(findErr, ErrLabSubmissionNotFound) {
		return LabSubmissionResult{}, service.storeFailure("find lab submission", findErr)
	}
	submissionID, err := service.newID("lab submission")
	if err != nil {
		return LabSubmissionResult{}, err
	}
	revisionID, err := service.newID("lab revision")
	if err != nil {
		return LabSubmissionResult{}, err
	}
	stored, created, err := service.store.SubmitLabRevision(ctx, lab.ID, enrollment.ID, LabSubmissionID(submissionID), LabSubmissionRevisionID(revisionID), input.ProposedFix, now)
	if err != nil {
		return LabSubmissionResult{}, service.storeFailure("submit lab revision", err)
	}
	return LabSubmissionResult{Lab: lab, Submission: stored, Created: created}, nil
}

func (service *LabService) MySubmission(ctx context.Context, actor UserID, labID BreakItLabID) (LabSubmissionResult, error) {
	lab, err := service.store.FindLab(ctx, labID)
	if err != nil {
		return LabSubmissionResult{}, service.storeFailure("find lab", err)
	}
	enrollment, err := service.store.FindLabEnrollment(ctx, actor, lab.CourseID)
	if err != nil {
		return LabSubmissionResult{}, ErrLabForbidden
	}
	if (enrollment.Status != EnrollmentStatusActive && enrollment.Status != EnrollmentStatusCompleted) ||
		(enrollment.Status == EnrollmentStatusActive && !enrollment.CanAccess()) {
		return LabSubmissionResult{}, ErrLabForbidden
	}
	submission, err := service.store.FindLearnerLabSubmission(ctx, lab.ID, enrollment.ID)
	if err != nil {
		return LabSubmissionResult{}, service.storeFailure("find learner lab submission", err)
	}
	return LabSubmissionResult{Lab: lab, Submission: submission}, nil
}

func (service *LabService) ListSubmissions(ctx context.Context, actor UserID, labID BreakItLabID, limit, offset int) (LabSubmissionPage, error) {
	if err := validateList(limit, offset); err != nil {
		return LabSubmissionPage{}, err
	}
	now, err := service.now()
	if err != nil {
		return LabSubmissionPage{}, err
	}
	lab, err := service.store.FindLab(ctx, labID)
	if err != nil {
		return LabSubmissionPage{}, service.storeFailure("find lab", err)
	}
	if _, err := service.authorizeManagement(ctx, actor, lab.CourseID, now); err != nil {
		return LabSubmissionPage{}, err
	}
	items, total, err := service.store.ListLabSubmissions(ctx, labID, limit, offset)
	if err != nil {
		return LabSubmissionPage{}, service.storeFailure("list lab submissions", err)
	}
	return LabSubmissionPage{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func (service *LabService) Review(ctx context.Context, input ReviewLabInput) (LabSubmissionResult, LabSubmissionReview, error) {
	now, err := service.now()
	if err != nil {
		return LabSubmissionResult{}, LabSubmissionReview{}, err
	}
	submission, lab, err := service.store.FindLabSubmission(ctx, input.SubmissionID)
	if err != nil {
		return LabSubmissionResult{}, LabSubmissionReview{}, service.storeFailure("find lab submission", err)
	}
	requireAssignment, err := service.authorizeManagement(ctx, input.ActorID, lab.CourseID, now)
	if err != nil {
		return LabSubmissionResult{}, LabSubmissionReview{}, err
	}
	if lab.Status == BreakItLabStatusDraft {
		return LabSubmissionResult{}, LabSubmissionReview{}, ErrLabConflict
	}
	id, err := service.newID("lab review")
	if err != nil {
		return LabSubmissionResult{}, LabSubmissionReview{}, err
	}
	updated, review, err := service.store.ReviewLabSubmission(ctx, LabSubmissionReviewID(id), submission.ID, input.ExpectedRevisionID, input.ExpectedCurrentReviewID, input.ActorID, input.Decision, input.Feedback, now, requireAssignment)
	if err != nil {
		return LabSubmissionResult{}, LabSubmissionReview{}, service.storeFailure("review lab submission", err)
	}
	return LabSubmissionResult{Lab: lab, Submission: updated}, review, nil
}

func (service *LabService) SelectWinner(ctx context.Context, input SelectLabWinnerInput) (LabSubmissionResult, LabWinner, error) {
	now, err := service.now()
	if err != nil {
		return LabSubmissionResult{}, LabWinner{}, err
	}
	submission, lab, err := service.store.FindLabSubmission(ctx, input.SubmissionID)
	if err != nil {
		return LabSubmissionResult{}, LabWinner{}, service.storeFailure("find lab submission", err)
	}
	requireAssignment, err := service.authorizeManagement(ctx, input.ActorID, lab.CourseID, now)
	if err != nil {
		return LabSubmissionResult{}, LabWinner{}, err
	}
	id, err := service.newID("lab winner")
	if err != nil {
		return LabSubmissionResult{}, LabWinner{}, err
	}
	updated, winner, err := service.store.SelectLabWinner(ctx, LabWinnerID(id), submission.ID, input.ActorID, input.Citation, now, requireAssignment)
	if err != nil {
		return LabSubmissionResult{}, LabWinner{}, service.storeFailure("select lab winner", err)
	}
	return LabSubmissionResult{Lab: lab, Submission: updated}, winner, nil
}

func (service *LabService) authorizeManagement(ctx context.Context, actor UserID, course CourseID, at time.Time) (bool, error) {
	if err := validateUserID("actor_id", actor); err != nil {
		return false, err
	}
	admin, err := service.authorizer.HasPermission(ctx, actor, PermissionCourseAdminister)
	if err != nil {
		return false, fmt.Errorf("authorize lab administrator: %w", err)
	}
	if admin {
		return false, nil
	}
	manager, err := service.authorizer.HasPermission(ctx, actor, PermissionLabManage)
	if err != nil {
		return false, fmt.Errorf("authorize lab manager: %w", err)
	}
	if !manager {
		return false, ErrLabForbidden
	}
	if _, err = service.store.FindActiveInstructorAssignment(ctx, course, actor, at); err != nil {
		if errors.Is(err, ErrActiveInstructorAssignmentNotFound) {
			return false, ErrLabForbidden
		}
		return false, service.storeFailure("find lab instructor assignment", err)
	}
	return true, nil
}

func (service *LabService) authorizeRead(ctx context.Context, actor UserID, course CourseID, at time.Time) (bool, error) {
	if _, err := service.authorizeManagement(ctx, actor, course, at); err == nil {
		return true, nil
	} else if !errors.Is(err, ErrLabForbidden) {
		return false, err
	}
	enrollment, err := service.store.FindLabEnrollment(ctx, actor, course)
	if err != nil {
		return false, ErrLabForbidden
	}
	if (enrollment.Status != EnrollmentStatusActive && enrollment.Status != EnrollmentStatusCompleted) ||
		(enrollment.Status == EnrollmentStatusActive && !enrollment.CanAccess()) {
		return false, ErrLabForbidden
	}
	return false, nil
}

func validateList(limit, offset int) error {
	if err := validateAdministrationListLimit(limit); err != nil {
		return err
	}
	if offset < 0 || offset > 1000000 {
		return invalidField("list_offset", "must be between 0 and 1000000")
	}
	return nil
}

func (service *LabService) now() (time.Time, error) {
	value := service.clock.Now().UTC()
	if value.IsZero() {
		return time.Time{}, ErrLabUnavailable
	}
	return value, nil
}
func (service *LabService) newID(label string) (string, error) {
	id, err := service.ids.NewID()
	if err != nil {
		return "", fmt.Errorf("generate %s id: %w", label, err)
	}
	if err := validateUUID(label+"_id", id); err != nil {
		return "", err
	}
	return id, nil
}
func (service *LabService) storeFailure(operation string, err error) error {
	if errors.Is(err, ErrLabNotFound) || errors.Is(err, ErrLabSubmissionNotFound) || errors.Is(err, ErrLabForbidden) || errors.Is(err, ErrLabConflict) || errors.Is(err, ErrInvalidModel) {
		return err
	}
	return fmt.Errorf("%s: %w", operation, err)
}
