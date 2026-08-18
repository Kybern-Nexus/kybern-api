package academy

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	ErrCurriculumContentUnavailable = errors.New("academy curriculum content is unavailable")
	ErrCurriculumContentForbidden   = errors.New("academy curriculum content is forbidden")
	ErrCurriculumContentConflict    = errors.New("academy curriculum content conflicts with current state")
)

type CurriculumContentStore interface {
	FindCourse(context.Context, CourseID) (Course, error)
	FindCurriculumVersion(context.Context, CurriculumVersionID) (CurriculumVersion, error)
	FindActiveInstructorAssignment(
		context.Context,
		CourseID,
		UserID,
		time.Time,
	) (CourseInstructorAssignment, error)
	FindCurriculumContent(context.Context, CurriculumVersionID) (CurriculumContent, error)
	ReplaceCurriculumContent(
		context.Context,
		CurriculumVersion,
		CurriculumContent,
		time.Time,
		UserID,
	) (CurriculumVersion, CurriculumContent, error)
	HasActiveEnrollment(context.Context, UserID, CourseID) (bool, error)
}

type CurriculumContentService struct {
	store      CurriculumContentStore
	authorizer AdministrationAuthorizer
	ids        AcademyIDGenerator
	clock      AdministrationClock
}

type ReplaceCurriculumContentInput struct {
	ActorID           UserID
	VersionID         CurriculumVersionID
	ExpectedUpdatedAt time.Time
	Weeks             []CurriculumWeekDraft
}

type CurriculumContentResult struct {
	Version CurriculumVersion
	Content CurriculumContent
}

func NewCurriculumContentService(
	store CurriculumContentStore,
	authorizer AdministrationAuthorizer,
	ids AcademyIDGenerator,
	clock AdministrationClock,
) (*CurriculumContentService, error) {
	if store == nil || authorizer == nil || ids == nil || clock == nil {
		return nil, ErrCurriculumContentUnavailable
	}
	return &CurriculumContentService{
		store: store, authorizer: authorizer, ids: ids, clock: clock,
	}, nil
}

func (service *CurriculumContentService) GetVersionContent(
	ctx context.Context,
	actorID UserID,
	versionID CurriculumVersionID,
) (CurriculumContentResult, error) {
	if err := service.available(); err != nil {
		return CurriculumContentResult{}, err
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return CurriculumContentResult{}, err
	}
	version, err := service.store.FindCurriculumVersion(ctx, versionID)
	if err != nil {
		return CurriculumContentResult{}, service.storeFailure("find curriculum version", err)
	}
	if err := service.authorizeVersionRead(ctx, actorID, version); err != nil {
		return CurriculumContentResult{}, err
	}
	content, err := service.store.FindCurriculumContent(ctx, version.ID)
	if err != nil {
		return CurriculumContentResult{}, service.storeFailure("find curriculum content", err)
	}
	return CurriculumContentResult{Version: version, Content: content}, nil
}

func (service *CurriculumContentService) ReplaceVersionContent(
	ctx context.Context,
	input ReplaceCurriculumContentInput,
) (CurriculumContentResult, error) {
	if err := service.available(); err != nil {
		return CurriculumContentResult{}, err
	}
	if input.ExpectedUpdatedAt.IsZero() {
		return CurriculumContentResult{}, invalidField("expected_updated_at", "is required")
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionCurriculumManage); err != nil {
		return CurriculumContentResult{}, err
	}
	version, err := service.store.FindCurriculumVersion(ctx, input.VersionID)
	if err != nil {
		return CurriculumContentResult{}, service.storeFailure("find curriculum version", err)
	}
	if version.CreatedByUserID != input.ActorID {
		return CurriculumContentResult{}, ErrCurriculumContentForbidden
	}
	if version.Status != CurriculumVersionStatusDraft &&
		version.Status != CurriculumVersionStatusChangesRequested {
		return CurriculumContentResult{}, ErrCurriculumContentConflict
	}
	now := service.clock.Now().UTC()
	if now.IsZero() || now.Before(version.UpdatedAt) {
		return CurriculumContentResult{}, invalidField("updated_at", "must not precede the curriculum version")
	}
	assignment, err := service.store.FindActiveInstructorAssignment(
		ctx, version.CourseID, input.ActorID, now,
	)
	if err != nil {
		if errors.Is(err, ErrActiveInstructorAssignmentNotFound) {
			return CurriculumContentResult{}, ErrCurriculumContentForbidden
		}
		return CurriculumContentResult{}, service.storeFailure("find active course instructor", err)
	}
	if !assignment.CanManage(version.CourseID, input.ActorID, now) {
		return CurriculumContentResult{}, ErrCurriculumContentForbidden
	}
	content, err := service.buildContent(version.ID, input.Weeks, now)
	if err != nil {
		return CurriculumContentResult{}, err
	}
	storedVersion, storedContent, err := service.store.ReplaceCurriculumContent(
		ctx, version, content, input.ExpectedUpdatedAt, input.ActorID,
	)
	if err != nil {
		return CurriculumContentResult{}, service.storeFailure("replace curriculum content", err)
	}
	return CurriculumContentResult{Version: storedVersion, Content: storedContent}, nil
}

func (service *CurriculumContentService) GetPublishedCourseContent(
	ctx context.Context,
	actorID UserID,
	courseID CourseID,
) (CurriculumContentResult, error) {
	if err := service.available(); err != nil {
		return CurriculumContentResult{}, err
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return CurriculumContentResult{}, err
	}
	course, err := service.store.FindCourse(ctx, courseID)
	if err != nil {
		return CurriculumContentResult{}, service.storeFailure("find course", err)
	}
	if course.Status != CourseStatusPublished || course.PublishedCurriculumVersionID == nil {
		return CurriculumContentResult{}, ErrCurriculumContentConflict
	}
	allowed, err := service.store.HasActiveEnrollment(ctx, actorID, course.ID)
	if err != nil {
		return CurriculumContentResult{}, service.storeFailure("check curriculum enrollment", err)
	}
	if !allowed {
		return CurriculumContentResult{}, ErrCurriculumContentForbidden
	}
	version, err := service.store.FindCurriculumVersion(
		ctx, *course.PublishedCurriculumVersionID,
	)
	if err != nil {
		return CurriculumContentResult{}, service.storeFailure("find published curriculum version", err)
	}
	if version.Status != CurriculumVersionStatusApproved || version.CourseID != course.ID {
		return CurriculumContentResult{}, ErrCurriculumContentConflict
	}
	content, err := service.store.FindCurriculumContent(ctx, version.ID)
	if err != nil {
		return CurriculumContentResult{}, service.storeFailure("find published curriculum content", err)
	}
	return CurriculumContentResult{Version: version, Content: content}, nil
}

func (service *CurriculumContentService) authorizeVersionRead(
	ctx context.Context,
	actorID UserID,
	version CurriculumVersion,
) error {
	reviewer, err := service.authorizer.HasPermission(ctx, actorID, PermissionCurriculumReview)
	if err != nil {
		return fmt.Errorf("%w: authorize curriculum review read: %w", ErrCurriculumContentUnavailable, err)
	}
	if reviewer {
		if version.Status != CurriculumVersionStatusDraft {
			return nil
		}
		return ErrCurriculumContentForbidden
	}
	if version.CreatedByUserID != actorID {
		return ErrCurriculumContentForbidden
	}
	if err := service.requirePermission(ctx, actorID, PermissionCurriculumManage); err != nil {
		return err
	}
	now := service.clock.Now().UTC()
	assignment, err := service.store.FindActiveInstructorAssignment(
		ctx, version.CourseID, actorID, now,
	)
	if err != nil {
		if errors.Is(err, ErrActiveInstructorAssignmentNotFound) {
			return ErrCurriculumContentForbidden
		}
		return service.storeFailure("find active course instructor", err)
	}
	if !assignment.CanManage(version.CourseID, actorID, now) {
		return ErrCurriculumContentForbidden
	}
	return nil
}

func (service *CurriculumContentService) buildContent(
	versionID CurriculumVersionID,
	drafts []CurriculumWeekDraft,
	at time.Time,
) (CurriculumContent, error) {
	if len(drafts) > MaximumCurriculumWeeks {
		return CurriculumContent{}, invalidField("curriculum_weeks", "must not contain more than 104 items")
	}
	weeks := make([]CurriculumWeek, 0, len(drafts))
	for weekIndex, draft := range drafts {
		weekID, err := service.newID("curriculum week")
		if err != nil {
			return CurriculumContent{}, err
		}
		if len(draft.Materials) > MaximumCurriculumMaterials {
			return CurriculumContent{}, invalidField("curriculum_materials", "must not contain more than 100 items")
		}
		materials := make([]CurriculumMaterial, 0, len(draft.Materials))
		for materialIndex, materialDraft := range draft.Materials {
			materialID, idErr := service.newID("curriculum material")
			if idErr != nil {
				return CurriculumContent{}, idErr
			}
			material, materialErr := NewCurriculumMaterial(
				CurriculumMaterialID(materialID), CurriculumWeekID(weekID),
				materialIndex+1, materialDraft, at,
			)
			if materialErr != nil {
				return CurriculumContent{}, materialErr
			}
			materials = append(materials, material)
		}
		week, weekErr := NewCurriculumWeek(
			CurriculumWeekID(weekID), versionID, weekIndex+1,
			draft.Title, draft.Summary, materials, at,
		)
		if weekErr != nil {
			return CurriculumContent{}, weekErr
		}
		weeks = append(weeks, week)
	}
	return NewCurriculumContent(versionID, weeks, at)
}

func (service *CurriculumContentService) requirePermission(
	ctx context.Context,
	actorID UserID,
	permission string,
) error {
	if err := validateUserID("actor_id", actorID); err != nil {
		return err
	}
	allowed, err := service.authorizer.HasPermission(ctx, actorID, permission)
	if err != nil {
		return fmt.Errorf("%w: authorize %s: %w", ErrCurriculumContentUnavailable, permission, err)
	}
	if !allowed {
		return ErrCurriculumContentForbidden
	}
	return nil
}

func (service *CurriculumContentService) newID(label string) (string, error) {
	id, err := service.ids.NewID()
	if err != nil || !isCanonicalUUID(id) {
		return "", fmt.Errorf("%w: %s", ErrAcademyIDGenerationFailed, label)
	}
	return id, nil
}

func (service *CurriculumContentService) storeFailure(operation string, err error) error {
	if errors.Is(err, ErrCurriculumVersionNotFound) ||
		errors.Is(err, ErrCourseNotFound) ||
		errors.Is(err, ErrCurriculumContentForbidden) ||
		errors.Is(err, ErrCurriculumContentConflict) ||
		errors.Is(err, ErrConcurrentAdministrationUpdate) ||
		errors.Is(err, ErrInvalidModel) {
		return err
	}
	return fmt.Errorf("%w: %s: %w", ErrCurriculumContentUnavailable, operation, err)
}

func (service *CurriculumContentService) available() error {
	if service == nil || service.store == nil || service.authorizer == nil ||
		service.ids == nil || service.clock == nil {
		return ErrCurriculumContentUnavailable
	}
	return nil
}
