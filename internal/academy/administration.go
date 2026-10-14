package academy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

const (
	PermissionCohortAdminister = "academy.cohort.administer"
	PermissionCourseAdminister = "academy.course.administer"
	PermissionCurriculumManage = "academy.curriculum.manage"
	PermissionCurriculumReview = "academy.curriculum.review"
)

var (
	ErrAdministrationUnavailable = errors.New("academy administration is unavailable")
	ErrAdministrationForbidden   = errors.New("academy administration is forbidden")
	ErrInstructorNotEligible     = errors.New("academy instructor is not eligible")
	ErrAdministrationConflict    = errors.New("academy administration conflicts with current state")
	ErrAcademyIDGenerationFailed = errors.New("academy identifier generation failed")
)

// AdministrationAuthorizer is the only Identity capability required by
// Academy administration. Implementations evaluate stable permission keys;
// Academy never imports Identity models or queries Identity storage.
type AdministrationAuthorizer interface {
	HasPermission(
		ctx context.Context,
		userID UserID,
		permissionKey string,
	) (bool, error)
}

type AdministrationClock interface {
	Now() time.Time
}

type AcademyIDGenerator interface {
	NewID() (string, error)
}

// AdministrationStore owns Academy persistence and the transaction that joins
// each business mutation to its outbox event.
type AdministrationStore interface {
	CreateCohort(context.Context, Cohort, UserID) (Cohort, error)
	FindCohort(context.Context, CohortID) (Cohort, error)
	ListCohorts(context.Context, int) ([]Cohort, error)
	UpdateCohort(context.Context, Cohort, time.Time, UserID) (Cohort, error)
	CountPublishedCourses(context.Context, CohortID) (int, error)

	CreateCourse(
		context.Context,
		Course,
		CourseInstructorAssignment,
		UserID,
	) (Course, CourseInstructorAssignment, error)
	FindCourse(context.Context, CourseID) (Course, error)
	ListCoursesByCohort(context.Context, CohortID, int) ([]Course, error)
	UpdateCourse(context.Context, Course, time.Time, UserID) (Course, error)

	FindInstructorAssignment(
		context.Context,
		CourseInstructorAssignmentID,
	) (CourseInstructorAssignment, error)
	ListInstructorAssignmentsByCourse(
		context.Context,
		CourseID,
		int,
	) ([]CourseInstructorAssignment, error)
	FindActiveInstructorAssignment(
		context.Context,
		CourseID,
		UserID,
		time.Time,
	) (CourseInstructorAssignment, error)
	CreateInstructorAssignment(
		context.Context,
		CourseInstructorAssignment,
		UserID,
	) (CourseInstructorAssignment, error)
	ReplaceLeadInstructor(
		context.Context,
		Course,
		CourseInstructorAssignment,
		CourseInstructorAssignment,
		time.Time,
		UserID,
	) (Course, CourseInstructorAssignment, CourseInstructorAssignment, error)

	NextCurriculumVersionNumber(context.Context, CourseID) (int, error)
	CreateCurriculumVersion(
		context.Context,
		CurriculumVersion,
		UserID,
	) (CurriculumVersion, error)
	FindCurriculumVersion(
		context.Context,
		CurriculumVersionID,
	) (CurriculumVersion, error)
	ListCurriculumVersionsByCourse(
		context.Context,
		CourseID,
		int,
	) ([]CurriculumVersion, error)
	HasCurriculumContent(context.Context, CurriculumVersionID) (bool, error)
	UpdateCurriculumVersion(
		context.Context,
		CurriculumVersion,
		time.Time,
		UserID,
	) (CurriculumVersion, error)
	ReviewCurriculumVersion(
		context.Context,
		CurriculumVersion,
		CurriculumReview,
		time.Time,
		UserID,
	) (CurriculumVersion, CurriculumReview, error)
	FindCurriculumReview(
		context.Context,
		CurriculumReviewID,
	) (CurriculumReview, error)
	ListCurriculumReviewsByVersion(
		context.Context,
		CurriculumVersionID,
		int,
	) ([]CurriculumReview, error)
}

type CreateCohortInput struct {
	ActorID             UserID
	Code                string
	Name                string
	Description         string
	Capacity            int
	ApplicationsOpenAt  time.Time
	ApplicationsCloseAt time.Time
	StartsAt            time.Time
	EndsAt              time.Time
}

type CreateCourseInput struct {
	ActorID            UserID
	CohortID           CohortID
	LeadInstructor     UserID
	Code               string
	Name               string
	Description        string
	TuitionAmountMinor int64
	InstallmentTerms   CourseInstallmentTerms
}

type AssignAssistantInput struct {
	ActorID    UserID
	CourseID   CourseID
	Instructor UserID
}

type ReplaceLeadInstructorInput struct {
	ActorID    UserID
	CourseID   CourseID
	Instructor UserID
	Reason     string
}

type CreateCurriculumInput struct {
	ActorID  UserID
	CourseID CourseID
}

type CloneCurriculumInput struct {
	ActorID       UserID
	CourseID      CourseID
	SourceVersion CurriculumVersionID
}

type CurriculumMutationInput struct {
	ActorID   UserID
	VersionID CurriculumVersionID
}

type RequestCurriculumChangesInput struct {
	ActorID   UserID
	VersionID CurriculumVersionID
	Feedback  string
}

type CourseCurriculumInput struct {
	ActorID   UserID
	CourseID  CourseID
	VersionID CurriculumVersionID
}

type CourseMutationInput struct {
	ActorID  UserID
	CourseID CourseID
}

type CohortMutationInput struct {
	ActorID  UserID
	CohortID CohortID
}

type AdministrationService struct {
	store      AdministrationStore
	authorizer AdministrationAuthorizer
	ids        AcademyIDGenerator
	clock      AdministrationClock
}

func NewAdministrationService(
	store AdministrationStore,
	authorizer AdministrationAuthorizer,
	ids AcademyIDGenerator,
	clock AdministrationClock,
) (*AdministrationService, error) {
	if store == nil || authorizer == nil || ids == nil || clock == nil {
		return nil, ErrAdministrationUnavailable
	}
	return &AdministrationService{
		store: store, authorizer: authorizer, ids: ids, clock: clock,
	}, nil
}

func (service *AdministrationService) CreateCohort(
	ctx context.Context,
	input CreateCohortInput,
) (Cohort, error) {
	if err := service.available(); err != nil {
		return Cohort{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionCohortAdminister); err != nil {
		return Cohort{}, err
	}
	id, err := service.newID("cohort")
	if err != nil {
		return Cohort{}, err
	}
	now, err := service.now()
	if err != nil {
		return Cohort{}, err
	}
	cohort, err := NewCohort(NewCohortParams{
		ID: CohortID(id), Code: input.Code, Name: input.Name,
		Description: input.Description, Capacity: input.Capacity,
		ApplicationsOpenAt:  input.ApplicationsOpenAt,
		ApplicationsCloseAt: input.ApplicationsCloseAt,
		StartsAt:            input.StartsAt, EndsAt: input.EndsAt, CreatedAt: now,
	})
	if err != nil {
		return Cohort{}, err
	}
	stored, err := service.store.CreateCohort(ctx, cohort, input.ActorID)
	if err != nil {
		return Cohort{}, service.storeFailure("create cohort", err)
	}
	return stored, nil
}

func (service *AdministrationService) CreateCourse(
	ctx context.Context,
	input CreateCourseInput,
) (Course, CourseInstructorAssignment, error) {
	if err := service.available(); err != nil {
		return Course{}, CourseInstructorAssignment{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionCourseAdminister); err != nil {
		return Course{}, CourseInstructorAssignment{}, err
	}
	if err := service.requireEligibleInstructor(ctx, input.LeadInstructor); err != nil {
		return Course{}, CourseInstructorAssignment{}, err
	}
	cohort, err := service.store.FindCohort(ctx, input.CohortID)
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, service.storeFailure("find cohort", err)
	}
	if !cohortAllowsCourseChanges(cohort.Status) {
		return Course{}, CourseInstructorAssignment{}, fmt.Errorf(
			"%w: courses can be added only before the cohort starts teaching",
			ErrAdministrationConflict,
		)
	}
	courseID, err := service.newID("course")
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, err
	}
	assignmentID, err := service.newID("course instructor assignment")
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, err
	}
	now, err := service.now()
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, err
	}
	assignment, err := NewCourseInstructorAssignment(
		CourseInstructorAssignmentID(assignmentID), CourseID(courseID),
		input.LeadInstructor, CourseInstructorRoleLead, input.ActorID, now,
	)
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, err
	}
	course, err := NewCourse(NewCourseParams{
		ID: CourseID(courseID), CohortID: input.CohortID,
		LeadInstructor: assignment, Code: input.Code, Name: input.Name,
		Description: input.Description, TuitionAmountMinor: input.TuitionAmountMinor,
		InstallmentTerms: input.InstallmentTerms,
		CreatedAt:        now,
	})
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, err
	}
	storedCourse, storedAssignment, err := service.store.CreateCourse(
		ctx, course, assignment, input.ActorID,
	)
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, service.storeFailure("create course", err)
	}
	return storedCourse, storedAssignment, nil
}

func (service *AdministrationService) AssignAssistant(
	ctx context.Context,
	input AssignAssistantInput,
) (CourseInstructorAssignment, error) {
	if err := service.available(); err != nil {
		return CourseInstructorAssignment{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionCourseAdminister); err != nil {
		return CourseInstructorAssignment{}, err
	}
	if err := service.requireEligibleInstructor(ctx, input.Instructor); err != nil {
		return CourseInstructorAssignment{}, err
	}
	course, err := service.store.FindCourse(ctx, input.CourseID)
	if err != nil {
		return CourseInstructorAssignment{}, service.storeFailure("find course", err)
	}
	if course.Status == CourseStatusArchived {
		return CourseInstructorAssignment{}, fmt.Errorf(
			"%w: archived courses cannot receive instructor assignments",
			ErrAdministrationConflict,
		)
	}
	id, err := service.newID("course instructor assignment")
	if err != nil {
		return CourseInstructorAssignment{}, err
	}
	now, err := service.now()
	if err != nil {
		return CourseInstructorAssignment{}, err
	}
	assignment, err := NewCourseInstructorAssignment(
		CourseInstructorAssignmentID(id), course.ID, input.Instructor,
		CourseInstructorRoleAssistant, input.ActorID, now,
	)
	if err != nil {
		return CourseInstructorAssignment{}, err
	}
	stored, err := service.store.CreateInstructorAssignment(ctx, assignment, input.ActorID)
	if err != nil {
		return CourseInstructorAssignment{}, service.storeFailure("assign course assistant", err)
	}
	return stored, nil
}

func (service *AdministrationService) ReplaceLeadInstructor(
	ctx context.Context,
	input ReplaceLeadInstructorInput,
) (Course, CourseInstructorAssignment, CourseInstructorAssignment, error) {
	if err := service.available(); err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionCourseAdminister); err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	if err := service.requireEligibleInstructor(ctx, input.Instructor); err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	course, err := service.store.FindCourse(ctx, input.CourseID)
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, service.storeFailure("find course", err)
	}
	if course.Status == CourseStatusArchived {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, fmt.Errorf(
			"%w: archived courses cannot replace their lead instructor",
			ErrAdministrationConflict,
		)
	}
	current, err := service.store.FindInstructorAssignment(
		ctx, course.LeadInstructorAssignmentID,
	)
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, service.storeFailure("find current lead instructor", err)
	}
	if current.InstructorUserID == input.Instructor && current.RevokedAt == nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, fmt.Errorf(
			"%w: instructor is already the active course lead",
			ErrAdministrationConflict,
		)
	}
	now, err := service.now()
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	previousUpdatedAt := course.UpdatedAt
	if err := current.Revoke(input.ActorID, input.Reason, now); err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	id, err := service.newID("course instructor assignment")
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	replacement, err := NewCourseInstructorAssignment(
		CourseInstructorAssignmentID(id), course.ID, input.Instructor,
		CourseInstructorRoleLead, input.ActorID, now,
	)
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	course.LeadInstructorAssignmentID = replacement.ID
	course.UpdatedAt = now
	if err := course.Validate(); err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, err
	}
	storedCourse, storedPrevious, storedReplacement, err := service.store.ReplaceLeadInstructor(
		ctx, course, current, replacement, previousUpdatedAt, input.ActorID,
	)
	if err != nil {
		return Course{}, CourseInstructorAssignment{}, CourseInstructorAssignment{}, service.storeFailure("replace course lead instructor", err)
	}
	return storedCourse, storedPrevious, storedReplacement, nil
}

func (service *AdministrationService) CreateCurriculum(
	ctx context.Context,
	input CreateCurriculumInput,
) (CurriculumVersion, error) {
	return service.createCurriculum(ctx, input.ActorID, input.CourseID, nil)
}

func (service *AdministrationService) CloneCurriculum(
	ctx context.Context,
	input CloneCurriculumInput,
) (CurriculumVersion, error) {
	return service.createCurriculum(
		ctx, input.ActorID, input.CourseID, &input.SourceVersion,
	)
}

func (service *AdministrationService) createCurriculum(
	ctx context.Context,
	actorID UserID,
	courseID CourseID,
	sourceID *CurriculumVersionID,
) (CurriculumVersion, error) {
	if err := service.available(); err != nil {
		return CurriculumVersion{}, err
	}
	if err := service.requirePermission(ctx, actorID, PermissionCurriculumManage); err != nil {
		return CurriculumVersion{}, err
	}
	var source *CurriculumVersion
	if sourceID != nil {
		found, findErr := service.store.FindCurriculumVersion(ctx, *sourceID)
		if findErr != nil {
			return CurriculumVersion{}, service.storeFailure("find source curriculum", findErr)
		}
		source = &found
	}
	now, err := service.now()
	if err != nil {
		return CurriculumVersion{}, err
	}
	course, err := service.store.FindCourse(ctx, courseID)
	if err != nil {
		return CurriculumVersion{}, service.storeFailure("find course", err)
	}
	assignment, err := service.store.FindActiveInstructorAssignment(
		ctx, course.ID, actorID, now,
	)
	if err != nil {
		return CurriculumVersion{}, service.storeFailure("find active course instructor", err)
	}
	versionNumber, err := service.store.NextCurriculumVersionNumber(ctx, course.ID)
	if err != nil {
		return CurriculumVersion{}, service.storeFailure("allocate curriculum version number", err)
	}
	id, err := service.newID("curriculum version")
	if err != nil {
		return CurriculumVersion{}, err
	}
	var version CurriculumVersion
	if source == nil {
		version, err = NewCurriculumVersion(
			CurriculumVersionID(id), course, assignment, versionNumber, now,
		)
	} else {
		version, err = CloneCurriculumVersion(
			CurriculumVersionID(id), course, assignment, versionNumber, *source, now,
		)
	}
	if err != nil {
		return CurriculumVersion{}, err
	}
	stored, err := service.store.CreateCurriculumVersion(ctx, version, actorID)
	if err != nil {
		return CurriculumVersion{}, service.storeFailure("create curriculum version", err)
	}
	return stored, nil
}

func (service *AdministrationService) SubmitCurriculum(
	ctx context.Context,
	input CurriculumMutationInput,
) (CurriculumVersion, error) {
	if err := service.available(); err != nil {
		return CurriculumVersion{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionCurriculumManage); err != nil {
		return CurriculumVersion{}, err
	}
	now, err := service.now()
	if err != nil {
		return CurriculumVersion{}, err
	}
	version, err := service.store.FindCurriculumVersion(ctx, input.VersionID)
	if err != nil {
		return CurriculumVersion{}, service.storeFailure("find curriculum version", err)
	}
	hasContent, err := service.store.HasCurriculumContent(ctx, version.ID)
	if err != nil {
		return CurriculumVersion{}, service.storeFailure("check curriculum content", err)
	}
	if !hasContent {
		return CurriculumVersion{}, invalidField("curriculum_weeks", "requires at least one week before submission")
	}
	assignment, err := service.store.FindActiveInstructorAssignment(
		ctx, version.CourseID, input.ActorID, now,
	)
	if err != nil {
		return CurriculumVersion{}, service.storeFailure("find active course instructor", err)
	}
	previousUpdatedAt := version.UpdatedAt
	if err := version.Submit(assignment, now); err != nil {
		return CurriculumVersion{}, err
	}
	stored, err := service.store.UpdateCurriculumVersion(
		ctx, version, previousUpdatedAt, input.ActorID,
	)
	if err != nil {
		return CurriculumVersion{}, service.storeFailure("submit curriculum version", err)
	}
	return stored, nil
}

func (service *AdministrationService) RequestCurriculumChanges(
	ctx context.Context,
	input RequestCurriculumChangesInput,
) (CurriculumVersion, CurriculumReview, error) {
	return service.reviewCurriculum(
		ctx, input.ActorID, input.VersionID,
		CurriculumReviewDecisionChangesRequested, input.Feedback,
	)
}

func (service *AdministrationService) ApproveCurriculum(
	ctx context.Context,
	input CurriculumMutationInput,
) (CurriculumVersion, CurriculumReview, error) {
	return service.reviewCurriculum(
		ctx, input.ActorID, input.VersionID,
		CurriculumReviewDecisionApproved, "",
	)
}

func (service *AdministrationService) reviewCurriculum(
	ctx context.Context,
	actorID UserID,
	versionID CurriculumVersionID,
	decision CurriculumReviewDecision,
	feedback string,
) (CurriculumVersion, CurriculumReview, error) {
	if err := service.available(); err != nil {
		return CurriculumVersion{}, CurriculumReview{}, err
	}
	if err := service.requirePermission(ctx, actorID, PermissionCurriculumReview); err != nil {
		return CurriculumVersion{}, CurriculumReview{}, err
	}
	version, err := service.store.FindCurriculumVersion(ctx, versionID)
	if err != nil {
		return CurriculumVersion{}, CurriculumReview{}, service.storeFailure("find curriculum version", err)
	}
	reviewID, err := service.newID("curriculum review")
	if err != nil {
		return CurriculumVersion{}, CurriculumReview{}, err
	}
	now, err := service.now()
	if err != nil {
		return CurriculumVersion{}, CurriculumReview{}, err
	}
	previousUpdatedAt := version.UpdatedAt
	var review CurriculumReview
	if decision == CurriculumReviewDecisionApproved {
		review, err = version.Approve(CurriculumReviewID(reviewID), actorID, now)
	} else {
		review, err = version.RequestChanges(
			CurriculumReviewID(reviewID), actorID, feedback, now,
		)
	}
	if err != nil {
		return CurriculumVersion{}, CurriculumReview{}, err
	}
	storedVersion, storedReview, err := service.store.ReviewCurriculumVersion(
		ctx, version, review, previousUpdatedAt, actorID,
	)
	if err != nil {
		return CurriculumVersion{}, CurriculumReview{}, service.storeFailure("review curriculum version", err)
	}
	return storedVersion, storedReview, nil
}

func (service *AdministrationService) PublishCourse(
	ctx context.Context,
	input CourseCurriculumInput,
) (Course, error) {
	if err := service.available(); err != nil {
		return Course{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionCourseAdminister); err != nil {
		return Course{}, err
	}
	course, err := service.store.FindCourse(ctx, input.CourseID)
	if err != nil {
		return Course{}, service.storeFailure("find course", err)
	}
	cohort, err := service.store.FindCohort(ctx, course.CohortID)
	if err != nil {
		return Course{}, service.storeFailure("find course cohort", err)
	}
	if !cohortAllowsCourseChanges(cohort.Status) {
		return Course{}, fmt.Errorf(
			"%w: courses can be published only before the cohort starts teaching",
			ErrAdministrationConflict,
		)
	}
	version, err := service.store.FindCurriculumVersion(ctx, input.VersionID)
	if err != nil {
		return Course{}, service.storeFailure("find curriculum version", err)
	}
	now, err := service.now()
	if err != nil {
		return Course{}, err
	}
	previousUpdatedAt := course.UpdatedAt
	if err := course.Publish(version, now); err != nil {
		return Course{}, err
	}
	stored, err := service.store.UpdateCourse(ctx, course, previousUpdatedAt, input.ActorID)
	if err != nil {
		return Course{}, service.storeFailure("publish course", err)
	}
	return stored, nil
}

func (service *AdministrationService) ArchiveCourse(
	ctx context.Context,
	input CourseMutationInput,
) (Course, error) {
	if err := service.available(); err != nil {
		return Course{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionCourseAdminister); err != nil {
		return Course{}, err
	}
	course, err := service.store.FindCourse(ctx, input.CourseID)
	if err != nil {
		return Course{}, service.storeFailure("find course", err)
	}
	now, err := service.now()
	if err != nil {
		return Course{}, err
	}
	previousUpdatedAt := course.UpdatedAt
	if err := course.Archive(now); err != nil {
		return Course{}, err
	}
	stored, err := service.store.UpdateCourse(ctx, course, previousUpdatedAt, input.ActorID)
	if err != nil {
		return Course{}, service.storeFailure("archive course", err)
	}
	return stored, nil
}

func (service *AdministrationService) OpenCohortApplications(
	ctx context.Context,
	input CohortMutationInput,
) (Cohort, error) {
	return service.changeCohort(ctx, input, CohortStatusAcceptingApplications)
}

func (service *AdministrationService) CloseCohortApplications(
	ctx context.Context,
	input CohortMutationInput,
) (Cohort, error) {
	return service.changeCohort(ctx, input, CohortStatusApplicationsClosed)
}

func (service *AdministrationService) StartCohort(
	ctx context.Context,
	input CohortMutationInput,
) (Cohort, error) {
	return service.changeCohort(ctx, input, CohortStatusActive)
}

func (service *AdministrationService) CompleteCohort(
	ctx context.Context,
	input CohortMutationInput,
) (Cohort, error) {
	return service.changeCohort(ctx, input, CohortStatusCompleted)
}

func (service *AdministrationService) CancelCohort(
	ctx context.Context,
	input CohortMutationInput,
) (Cohort, error) {
	return service.changeCohort(ctx, input, CohortStatusCancelled)
}

func (service *AdministrationService) changeCohort(
	ctx context.Context,
	input CohortMutationInput,
	next CohortStatus,
) (Cohort, error) {
	if err := service.available(); err != nil {
		return Cohort{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionCohortAdminister); err != nil {
		return Cohort{}, err
	}
	cohort, err := service.store.FindCohort(ctx, input.CohortID)
	if err != nil {
		return Cohort{}, service.storeFailure("find cohort", err)
	}
	if next == CohortStatusAcceptingApplications {
		published, countErr := service.store.CountPublishedCourses(ctx, cohort.ID)
		if countErr != nil {
			return Cohort{}, service.storeFailure("count published cohort courses", countErr)
		}
		if published == 0 {
			return Cohort{}, fmt.Errorf(
				"%w: a cohort requires a published course before applications open",
				ErrAdministrationConflict,
			)
		}
	}
	now, err := service.now()
	if err != nil {
		return Cohort{}, err
	}
	previousUpdatedAt := cohort.UpdatedAt
	switch next {
	case CohortStatusAcceptingApplications:
		err = cohort.OpenApplications(now)
	case CohortStatusApplicationsClosed:
		err = cohort.CloseApplications(now)
	case CohortStatusActive:
		err = cohort.Start(now)
	case CohortStatusCompleted:
		err = cohort.Complete(now)
	case CohortStatusCancelled:
		err = cohort.Cancel(now)
	default:
		err = invalidField("cohort_status", "is unsupported")
	}
	if err != nil {
		return Cohort{}, err
	}
	stored, err := service.store.UpdateCohort(ctx, cohort, previousUpdatedAt, input.ActorID)
	if err != nil {
		return Cohort{}, service.storeFailure("change cohort status", err)
	}
	return stored, nil
}

func (service *AdministrationService) available() error {
	if service == nil || service.store == nil || service.authorizer == nil ||
		service.ids == nil || service.clock == nil {
		return ErrAdministrationUnavailable
	}
	return nil
}

func (service *AdministrationService) requirePermission(
	ctx context.Context,
	userID UserID,
	permission string,
) error {
	if err := validateUserID("actor_id", userID); err != nil {
		return err
	}
	allowed, err := service.authorizer.HasPermission(ctx, userID, permission)
	if err != nil {
		return fmt.Errorf("%w: authorize %s: %w", ErrAdministrationUnavailable, permission, err)
	}
	if !allowed {
		return fmt.Errorf("%w: missing %s", ErrAdministrationForbidden, permission)
	}
	return nil
}

func (service *AdministrationService) requireEligibleInstructor(
	ctx context.Context,
	userID UserID,
) error {
	if err := validateUserID("instructor_user_id", userID); err != nil {
		return err
	}
	allowed, err := service.authorizer.HasPermission(
		ctx, userID, PermissionCurriculumManage,
	)
	if err != nil {
		return fmt.Errorf("%w: verify instructor eligibility: %w", ErrAdministrationUnavailable, err)
	}
	if !allowed {
		return ErrInstructorNotEligible
	}
	return nil
}

func (service *AdministrationService) now() (time.Time, error) {
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return time.Time{}, fmt.Errorf("%w: clock returned zero time", ErrAdministrationUnavailable)
	}
	return now, nil
}

func (service *AdministrationService) newID(label string) (string, error) {
	id, err := service.ids.NewID()
	if err != nil {
		return "", fmt.Errorf("%w: %s: %w", ErrAcademyIDGenerationFailed, label, err)
	}
	if !isCanonicalUUID(id) {
		return "", fmt.Errorf("%w: %s generator returned invalid UUID", ErrAcademyIDGenerationFailed, label)
	}
	return id, nil
}

func (service *AdministrationService) storeFailure(operation string, err error) error {
	if errors.Is(err, ErrInvalidModel) || errors.Is(err, ErrInvalidTransition) ||
		errors.Is(err, ErrCoursePaymentOptionsLocked) || errors.Is(err, ErrAdministrationConflict) || errors.Is(err, ErrCohortNotFound) ||
		errors.Is(err, ErrCourseNotFound) || errors.Is(err, ErrInstructorAssignmentNotFound) ||
		errors.Is(err, ErrActiveInstructorAssignmentNotFound) ||
		errors.Is(err, ErrCurriculumVersionNotFound) ||
		errors.Is(err, ErrCurriculumReviewNotFound) ||
		errors.Is(err, ErrConcurrentAdministrationUpdate) ||
		errors.Is(err, ErrCohortAlreadyExists) ||
		errors.Is(err, ErrCohortCodeAlreadyExists) ||
		errors.Is(err, ErrCourseAlreadyExists) ||
		errors.Is(err, ErrCourseCodeAlreadyExists) ||
		errors.Is(err, ErrInstructorAssignmentAlreadyExists) ||
		errors.Is(err, ErrCurriculumVersionAlreadyExists) ||
		errors.Is(err, ErrCurriculumVersionNumberExists) ||
		errors.Is(err, ErrCurriculumReviewAlreadyExists) {
		return err
	}
	return fmt.Errorf("%w: %s: %w", ErrAdministrationUnavailable, operation, err)
}

type randomAcademyIDGenerator struct{}

func (randomAcademyIDGenerator) NewID() (string, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

type utcAdministrationClock struct{}

func (utcAdministrationClock) Now() time.Time {
	return time.Now().UTC()
}

// Course setup remains open during admissions; later lifecycle states are locked.
func cohortAllowsCourseChanges(status CohortStatus) bool {
	return status == CohortStatusDraft || status == CohortStatusAcceptingApplications || status == CohortStatusApplicationsClosed
}
