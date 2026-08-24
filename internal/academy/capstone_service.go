package academy

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const PermissionGraduationManage = "academy.graduation.manage"

var (
	ErrCapstoneNotFound         = errors.New("academy capstone not found")
	ErrAlumniProfileNotFound    = errors.New("academy alumni profile not found")
	ErrCapstoneForbidden        = errors.New("academy capstone operation is forbidden")
	ErrCapstoneConflict         = errors.New("academy capstone conflicts with current state")
	ErrAlumniConflict           = errors.New("academy alumni profile conflicts with current state")
	ErrConcurrentCapstoneUpdate = errors.New("academy capstone changed concurrently")
	ErrCapstoneUnavailable      = errors.New("academy capstone and graduation service is unavailable")
)

type GraduationProfileContext struct{ DisplayName, CohortName, CourseName string }

type CapstoneStore interface {
	FindEnrollment(context.Context, EnrollmentID) (Enrollment, error)
	FindCapstoneByEnrollment(context.Context, EnrollmentID) (Capstone, error)
	FindCapstone(context.Context, CapstoneID) (Capstone, error)
	CreateCapstone(context.Context, Capstone) (Capstone, error)
	UpdateCapstoneDraft(context.Context, Capstone, time.Time) (Capstone, error)
	SubmitCapstone(context.Context, Capstone, CapstoneRevision, time.Time) (Capstone, error)
	ListSubmittedCapstones(context.Context, int, int) ([]Capstone, int, error)
	ReviewCapstone(context.Context, Capstone, CapstoneReview, time.Time) (Capstone, error)
	GraduationProfileContext(context.Context, EnrollmentID) (GraduationProfileContext, error)
	ApproveGraduation(context.Context, Capstone, CapstoneReview, Enrollment, Graduation, AlumniProfile, time.Time, time.Time) (Capstone, Graduation, AlumniProfile, error)
	ListPublishedAlumni(context.Context, int, int) ([]AlumniProfile, int, error)
	FindPublishedAlumniBySlug(context.Context, string) (AlumniProfile, error)
	FindAlumni(context.Context, AlumniProfileID) (AlumniProfile, error)
	UnpublishAlumni(context.Context, AlumniProfile, time.Time) (AlumniProfile, error)
}

type CapstoneService struct {
	store      CapstoneStore
	authorizer AdministrationAuthorizer
	ids        AcademyIDGenerator
	clock      AdministrationClock
}

type SaveCapstoneInput struct {
	ActorID           UserID
	EnrollmentID      EnrollmentID
	ExpectedUpdatedAt time.Time
	Draft             CapstoneDraft
}
type SubmitCapstoneInput struct {
	ActorID           UserID
	EnrollmentID      EnrollmentID
	ExpectedUpdatedAt time.Time
}
type ReviewCapstoneInput struct {
	ActorID           UserID
	CapstoneID        CapstoneID
	ExpectedUpdatedAt time.Time
	Feedback          string
}
type AlumniMutationInput struct {
	ActorID           UserID
	ProfileID         AlumniProfileID
	ExpectedUpdatedAt time.Time
	Reason            string
}
type CapstonePage struct {
	Items                []Capstone
	Total, Limit, Offset int
}
type AlumniPage struct {
	Items                []AlumniProfile
	Total, Limit, Offset int
}
type GraduationResult struct {
	Capstone   Capstone
	Graduation Graduation
	Alumni     AlumniProfile
}

func NewCapstoneService(store CapstoneStore, authorizer AdministrationAuthorizer, ids AcademyIDGenerator, clock AdministrationClock) (*CapstoneService, error) {
	if store == nil || authorizer == nil || ids == nil || clock == nil {
		return nil, ErrCapstoneUnavailable
	}
	return &CapstoneService{store: store, authorizer: authorizer, ids: ids, clock: clock}, nil
}

func (service *CapstoneService) Save(ctx context.Context, input SaveCapstoneInput) (Capstone, error) {
	enrollment, now, err := service.learnerEnrollment(ctx, input.ActorID, input.EnrollmentID)
	if err != nil {
		return Capstone{}, err
	}
	current, err := service.store.FindCapstoneByEnrollment(ctx, input.EnrollmentID)
	if errors.Is(err, ErrCapstoneNotFound) {
		id, idErr := service.newID("capstone")
		if idErr != nil {
			return Capstone{}, idErr
		}
		value, modelErr := NewCapstone(CapstoneID(id), enrollment, input.Draft, now)
		if modelErr != nil {
			return Capstone{}, modelErr
		}
		stored, writeErr := service.store.CreateCapstone(ctx, value)
		if writeErr != nil {
			return Capstone{}, service.failure("create capstone", writeErr)
		}
		return stored, nil
	}
	if err != nil {
		return Capstone{}, service.failure("find capstone", err)
	}
	now = service.nowAfter(enrollment.UpdatedAt, current.UpdatedAt)
	if input.ExpectedUpdatedAt.IsZero() {
		return Capstone{}, ErrConcurrentCapstoneUpdate
	}
	if err := current.SaveDraft(input.Draft, input.ExpectedUpdatedAt.UTC(), now); err != nil {
		return Capstone{}, err
	}
	stored, err := service.store.UpdateCapstoneDraft(ctx, current, input.ExpectedUpdatedAt.UTC())
	if err != nil {
		return Capstone{}, service.failure("update capstone draft", err)
	}
	return stored, nil
}

func (service *CapstoneService) Submit(ctx context.Context, input SubmitCapstoneInput) (Capstone, error) {
	enrollment, now, err := service.learnerEnrollment(ctx, input.ActorID, input.EnrollmentID)
	if err != nil {
		return Capstone{}, err
	}
	value, err := service.store.FindCapstoneByEnrollment(ctx, input.EnrollmentID)
	if err != nil {
		return Capstone{}, service.failure("find capstone", err)
	}
	now = service.nowAfter(enrollment.UpdatedAt, value.UpdatedAt)
	if input.ExpectedUpdatedAt.IsZero() || !input.ExpectedUpdatedAt.Equal(value.UpdatedAt) {
		return Capstone{}, ErrConcurrentCapstoneUpdate
	}
	id, err := service.newID("capstone revision")
	if err != nil {
		return Capstone{}, err
	}
	revision, err := value.Submit(CapstoneRevisionID(id), now)
	if err != nil {
		return Capstone{}, err
	}
	stored, err := service.store.SubmitCapstone(ctx, value, revision, input.ExpectedUpdatedAt.UTC())
	if err != nil {
		return Capstone{}, service.failure("submit capstone", err)
	}
	return stored, nil
}

func (service *CapstoneService) Mine(ctx context.Context, actor UserID, enrollmentID EnrollmentID) (Capstone, error) {
	if _, err := service.learnerEnrollmentForRead(ctx, actor, enrollmentID); err != nil {
		return Capstone{}, err
	}
	value, err := service.store.FindCapstoneByEnrollment(ctx, enrollmentID)
	if err != nil {
		return Capstone{}, service.failure("find capstone", err)
	}
	return value, nil
}

func (service *CapstoneService) learnerEnrollmentForRead(ctx context.Context, actor UserID, id EnrollmentID) (Enrollment, error) {
	if err := validateUserID("actor_id", actor); err != nil {
		return Enrollment{}, err
	}
	if err := validateEnrollmentID(id); err != nil {
		return Enrollment{}, err
	}
	value, err := service.store.FindEnrollment(ctx, id)
	if err != nil {
		return Enrollment{}, service.failure("find enrollment", err)
	}
	if value.UserID != actor {
		return Enrollment{}, ErrCapstoneNotFound
	}
	if value.Status != EnrollmentStatusActive && value.Status != EnrollmentStatusCompleted {
		return Enrollment{}, ErrCapstoneConflict
	}
	if value.Status == EnrollmentStatusActive && !value.CanAccess() {
		return Enrollment{}, ErrCapstoneConflict
	}
	return value, nil
}

func (service *CapstoneService) Queue(ctx context.Context, actor UserID, limit, offset int) (CapstonePage, error) {
	if err := service.requireManager(ctx, actor); err != nil {
		return CapstonePage{}, err
	}
	if err := validatePage(limit, offset); err != nil {
		return CapstonePage{}, err
	}
	items, total, err := service.store.ListSubmittedCapstones(ctx, limit, offset)
	if err != nil {
		return CapstonePage{}, service.failure("list submitted capstones", err)
	}
	return CapstonePage{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func (service *CapstoneService) ReviewDetail(ctx context.Context, actor UserID, id CapstoneID) (Capstone, error) {
	if err := service.requireManager(ctx, actor); err != nil {
		return Capstone{}, err
	}
	if err := validateCapstoneID(id); err != nil {
		return Capstone{}, err
	}
	value, err := service.store.FindCapstone(ctx, id)
	if err != nil {
		return Capstone{}, service.failure("find capstone review detail", err)
	}
	return value, nil
}

func (service *CapstoneService) RequestChanges(ctx context.Context, input ReviewCapstoneInput) (Capstone, error) {
	return service.review(ctx, input, CapstoneReviewChangesRequested)
}

func (service *CapstoneService) review(ctx context.Context, input ReviewCapstoneInput, decision CapstoneReviewDecision) (Capstone, error) {
	if err := service.requireManager(ctx, input.ActorID); err != nil {
		return Capstone{}, err
	}
	value, err := service.store.FindCapstone(ctx, input.CapstoneID)
	if err != nil {
		return Capstone{}, service.failure("find capstone", err)
	}
	enrollment, err := service.store.FindEnrollment(ctx, value.EnrollmentID)
	if err != nil {
		return Capstone{}, service.failure("find enrollment", err)
	}
	if enrollment.Status != EnrollmentStatusActive || !enrollment.CanAccess() {
		return Capstone{}, ErrCapstoneConflict
	}
	id, err := service.newID("capstone review")
	if err != nil {
		return Capstone{}, err
	}
	now := service.nowAfter(value.UpdatedAt, enrollment.UpdatedAt)
	review, err := value.Review(CapstoneReviewID(id), input.ActorID, decision, input.Feedback, input.ExpectedUpdatedAt.UTC(), now)
	if err != nil {
		return Capstone{}, err
	}
	stored, err := service.store.ReviewCapstone(ctx, value, review, input.ExpectedUpdatedAt.UTC())
	if err != nil {
		return Capstone{}, service.failure("review capstone", err)
	}
	return stored, nil
}

func (service *CapstoneService) Approve(ctx context.Context, input ReviewCapstoneInput) (GraduationResult, error) {
	if err := service.requireManager(ctx, input.ActorID); err != nil {
		return GraduationResult{}, err
	}
	value, err := service.store.FindCapstone(ctx, input.CapstoneID)
	if err != nil {
		return GraduationResult{}, service.failure("find capstone", err)
	}
	enrollment, err := service.store.FindEnrollment(ctx, value.EnrollmentID)
	if err != nil {
		return GraduationResult{}, service.failure("find enrollment", err)
	}
	if enrollment.Status != EnrollmentStatusActive || !enrollment.CanAccess() {
		return GraduationResult{}, ErrCapstoneConflict
	}
	profileContext, err := service.store.GraduationProfileContext(ctx, enrollment.ID)
	if err != nil {
		return GraduationResult{}, service.failure("load graduation profile", err)
	}
	ids := make([]string, 0, 4)
	for _, label := range []string{"capstone review", "graduation", "alumni profile"} {
		id, idErr := service.newID(label)
		if idErr != nil {
			return GraduationResult{}, idErr
		}
		ids = append(ids, id)
	}
	now := service.nowAfter(value.UpdatedAt, enrollment.UpdatedAt)
	review, err := value.Review(CapstoneReviewID(ids[0]), input.ActorID, CapstoneReviewApproved, input.Feedback, input.ExpectedUpdatedAt.UTC(), now)
	if err != nil {
		return GraduationResult{}, err
	}
	expectedEnrollment := enrollment.UpdatedAt
	if err := enrollment.Complete(now); err != nil {
		return GraduationResult{}, err
	}
	graduation := Graduation{ID: GraduationID(ids[1]), CapstoneID: value.ID, RevisionID: review.RevisionID, EnrollmentID: enrollment.ID, CohortID: enrollment.CohortID, CourseID: enrollment.CourseID, UserID: enrollment.UserID, ApprovedByUserID: input.ActorID, ApprovedAt: now}
	alumni := AlumniProfile{ID: AlumniProfileID(ids[2]), GraduationID: graduation.ID, EnrollmentID: enrollment.ID, CohortID: enrollment.CohortID, CourseID: enrollment.CourseID, UserID: enrollment.UserID, Slug: alumniSlug(profileContext.DisplayName, graduation.ID), DisplayName: profileContext.DisplayName, CohortName: profileContext.CohortName, CourseName: profileContext.CourseName, CapstoneTitle: value.Title, CapstoneDescription: value.Description, ArchitectureDiagramURL: value.ArchitectureDiagramURL, LiveDemoURL: value.LiveDemoURL, RepositoryURL: value.RepositoryURL, LinkedInURL: value.LinkedInURL, GitHubURL: value.GitHubURL, Status: AlumniProfilePublished, CreatedAt: now, UpdatedAt: now}
	storedCapstone, storedGraduation, storedAlumni, err := service.store.ApproveGraduation(ctx, value, review, enrollment, graduation, alumni, input.ExpectedUpdatedAt.UTC(), expectedEnrollment)
	if err != nil {
		return GraduationResult{}, service.failure("approve graduation", err)
	}
	return GraduationResult{Capstone: storedCapstone, Graduation: storedGraduation, Alumni: storedAlumni}, nil
}

func (service *CapstoneService) PublicAlumni(ctx context.Context, limit, offset int) (AlumniPage, error) {
	if err := validatePage(limit, offset); err != nil {
		return AlumniPage{}, err
	}
	items, total, err := service.store.ListPublishedAlumni(ctx, limit, offset)
	if err != nil {
		return AlumniPage{}, service.failure("list alumni", err)
	}
	return AlumniPage{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func (service *CapstoneService) PublicAlumniBySlug(ctx context.Context, slug string) (AlumniProfile, error) {
	if len(slug) < 10 || len(slug) > 180 {
		return AlumniProfile{}, ErrAlumniProfileNotFound
	}
	value, err := service.store.FindPublishedAlumniBySlug(ctx, slug)
	if err != nil {
		return AlumniProfile{}, service.failure("find alumni", err)
	}
	return value, nil
}

func (service *CapstoneService) UnpublishAlumni(ctx context.Context, input AlumniMutationInput) (AlumniProfile, error) {
	if err := service.requireManager(ctx, input.ActorID); err != nil {
		return AlumniProfile{}, err
	}
	value, err := service.store.FindAlumni(ctx, input.ProfileID)
	if err != nil {
		return AlumniProfile{}, service.failure("find alumni", err)
	}
	now := service.nowAfter(value.UpdatedAt)
	if err := value.Unpublish(input.ActorID, input.Reason, input.ExpectedUpdatedAt.UTC(), now); err != nil {
		return AlumniProfile{}, err
	}
	stored, err := service.store.UnpublishAlumni(ctx, value, input.ExpectedUpdatedAt.UTC())
	if err != nil {
		return AlumniProfile{}, service.failure("unpublish alumni", err)
	}
	return stored, nil
}

func (service *CapstoneService) learnerEnrollment(ctx context.Context, actor UserID, id EnrollmentID) (Enrollment, time.Time, error) {
	if err := validateUserID("actor_id", actor); err != nil {
		return Enrollment{}, time.Time{}, err
	}
	if err := validateEnrollmentID(id); err != nil {
		return Enrollment{}, time.Time{}, err
	}
	value, err := service.store.FindEnrollment(ctx, id)
	if err != nil {
		return Enrollment{}, time.Time{}, service.failure("find enrollment", err)
	}
	if value.UserID != actor {
		return Enrollment{}, time.Time{}, ErrCapstoneNotFound
	}
	if value.Status != EnrollmentStatusActive || !value.CanAccess() {
		return Enrollment{}, time.Time{}, ErrCapstoneConflict
	}
	return value, service.nowAfter(value.UpdatedAt), nil
}

func (service *CapstoneService) requireManager(ctx context.Context, actor UserID) error {
	if err := validateUserID("actor_id", actor); err != nil {
		return err
	}
	allowed, err := service.authorizer.HasPermission(ctx, actor, PermissionGraduationManage)
	if err != nil {
		return fmt.Errorf("%w: authorize graduation manager: %v", ErrCapstoneUnavailable, err)
	}
	if !allowed {
		return ErrCapstoneForbidden
	}
	return nil
}

func (service *CapstoneService) newID(label string) (string, error) {
	id, err := service.ids.NewID()
	if err != nil || !isCanonicalUUID(id) {
		return "", fmt.Errorf("%w: generate %s id", ErrCapstoneUnavailable, label)
	}
	return id, nil
}
func (service *CapstoneService) nowAfter(values ...time.Time) time.Time {
	now := service.clock.Now().UTC()
	for _, value := range values {
		if !now.After(value) {
			now = value.Add(time.Microsecond)
		}
	}
	return now
}
func validatePage(limit, offset int) error {
	if limit < 1 || limit > 100 || offset < 0 || offset > 1_000_000 {
		return invalidField("page", "limit must be 1-100 and offset 0-1000000")
	}
	return nil
}
func (service *CapstoneService) failure(operation string, err error) error {
	if errors.Is(err, ErrCapstoneNotFound) || errors.Is(err, ErrAlumniProfileNotFound) || errors.Is(err, ErrEnrollmentNotFound) || errors.Is(err, ErrCapstoneConflict) || errors.Is(err, ErrAlumniConflict) || errors.Is(err, ErrConcurrentCapstoneUpdate) || errors.Is(err, ErrInvalidModel) || errors.Is(err, ErrInvalidTransition) {
		return err
	}
	return fmt.Errorf("%w: %s: %v", ErrCapstoneUnavailable, operation, err)
}
