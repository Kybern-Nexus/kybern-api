package content

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

type Authorizer interface {
	HasPermission(context.Context, UserID, string) (bool, error)
}

type Store interface {
	Profile(context.Context) (Profile, error)
	ReplaceProfile(context.Context, Profile, int64) (Profile, error)
	ListPublicProjects(context.Context, int, int) (ProjectPage, error)
	PublicProject(context.Context, string) (Project, error)
	ListProjects(context.Context, *ProjectStatus, int, int) (ProjectPage, error)
	Project(context.Context, ProjectID) (Project, error)
	CreateProject(context.Context, Project) (Project, error)
	UpdateProject(context.Context, Project, int64) (Project, error)
	PublishProject(context.Context, Project, int64) (Project, error)
	UnpublishProject(context.Context, Project, int64) (Project, error)
}

type IDGenerator interface{ NewID() string }
type Clock interface{ Now() time.Time }

type Service struct {
	store      Store
	authorizer Authorizer
	ids        IDGenerator
	clock      Clock
}

func NewService(store Store, authorizer Authorizer, ids IDGenerator, clock Clock) (*Service, error) {
	if store == nil || authorizer == nil || ids == nil || clock == nil {
		return nil, ErrUnavailable
	}
	return &Service{store: store, authorizer: authorizer, ids: ids, clock: clock}, nil
}

func (service *Service) PublicProfile(ctx context.Context) (Profile, error) {
	value, err := service.store.Profile(ctx)
	if err != nil {
		return Profile{}, service.failure("read public profile", err)
	}
	return value, nil
}

func (service *Service) AdministrationProfile(ctx context.Context, actor UserID) (Profile, error) {
	if err := service.requireManage(ctx, actor); err != nil {
		return Profile{}, err
	}
	value, err := service.store.Profile(ctx)
	if err != nil {
		return Profile{}, service.failure("read administration profile", err)
	}
	return value, nil
}

func (service *Service) ReplaceProfile(ctx context.Context, input ReplaceProfileInput) (Profile, error) {
	if err := service.requireManage(ctx, input.ActorID); err != nil {
		return Profile{}, err
	}
	if err := validateVersion(input.ExpectedVersion, true); err != nil {
		return Profile{}, err
	}
	if err := validateProfileDraft(input.Draft); err != nil {
		return Profile{}, err
	}
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return Profile{}, ErrUnavailable
	}
	current, err := service.store.Profile(ctx)
	var value Profile
	switch {
	case errors.Is(err, ErrProfileNotFound):
		if input.ExpectedVersion != 0 {
			return Profile{}, ErrConcurrentUpdate
		}
		value = Profile{ID: ProfileID(service.ids.NewID()), CreatedBy: input.ActorID, Version: 1, CreatedAt: now}
	case err != nil:
		return Profile{}, service.failure("read profile before replacement", err)
	default:
		if input.ExpectedVersion == 0 || current.Version != input.ExpectedVersion {
			return Profile{}, ErrConcurrentUpdate
		}
		value = current
		value.Version++
	}
	value.Bio, value.AvatarURL = input.Draft.Bio, input.Draft.AvatarURL
	value.PublicEmail, value.Phone, value.WhatsAppNumber = input.Draft.PublicEmail, input.Draft.Phone, input.Draft.WhatsAppNumber
	value.Location, value.GitHubURL, value.LinkedInURL, value.TwitterURL = input.Draft.Location, input.Draft.GitHubURL, input.Draft.LinkedInURL, input.Draft.TwitterURL
	value.UpdatedBy, value.UpdatedAt = input.ActorID, now
	value.Experiences = make([]Experience, len(input.Draft.Experiences))
	for index, item := range input.Draft.Experiences {
		value.Experiences[index] = Experience{ID: ExperienceID(service.ids.NewID()), ProfileID: value.ID, Position: index, Role: item.Role, Company: item.Company, StartedOn: dateOnly(item.StartedOn), EndedOn: datePointer(item.EndedOn), IsCurrent: item.IsCurrent, WorkType: item.WorkType, LocationType: item.LocationType, Location: item.Location, Description: item.Description}
	}
	value.Education = make([]Education, len(input.Draft.Education))
	for index, item := range input.Draft.Education {
		value.Education[index] = Education{ID: EducationID(service.ids.NewID()), ProfileID: value.ID, Position: index, Degree: item.Degree, Institution: item.Institution, StartedOn: dateOnly(item.StartedOn), EndedOn: datePointer(item.EndedOn), ProgramType: item.ProgramType}
	}
	value.Certifications = make([]Certification, len(input.Draft.Certifications))
	for index, item := range input.Draft.Certifications {
		value.Certifications[index] = Certification{ID: CertificationID(service.ids.NewID()), ProfileID: value.ID, Position: index, Name: item.Name, IssuedYear: item.IssuedYear}
	}
	value.Skills = make([]Skill, len(input.Draft.Skills))
	for index, name := range input.Draft.Skills {
		value.Skills[index] = Skill{ID: SkillID(service.ids.NewID()), ProfileID: value.ID, Position: index, Name: name}
	}
	stored, err := service.store.ReplaceProfile(ctx, value, input.ExpectedVersion)
	if err != nil {
		return Profile{}, service.failure("replace profile", err)
	}
	return stored, nil
}

func (service *Service) ListPublicProjects(ctx context.Context, limit, offset int) (ProjectPage, error) {
	if err := validatePage(limit, offset); err != nil {
		return ProjectPage{}, err
	}
	value, err := service.store.ListPublicProjects(ctx, limit, offset)
	if err != nil {
		return ProjectPage{}, service.failure("list public projects", err)
	}
	return value, nil
}

func (service *Service) PublicProject(ctx context.Context, slug string) (Project, error) {
	if !slugPattern.MatchString(slug) || len(slug) < 2 || len(slug) > 160 {
		return Project{}, invalidField("slug", "is invalid")
	}
	value, err := service.store.PublicProject(ctx, slug)
	if err != nil {
		return Project{}, service.failure("read public project", err)
	}
	return value, nil
}

func (service *Service) ListProjects(ctx context.Context, actor UserID, status *ProjectStatus, limit, offset int) (ProjectPage, error) {
	if err := service.requireManage(ctx, actor); err != nil {
		return ProjectPage{}, err
	}
	if status != nil && !status.Valid() {
		return ProjectPage{}, invalidField("status", "is unsupported")
	}
	if err := validatePage(limit, offset); err != nil {
		return ProjectPage{}, err
	}
	value, err := service.store.ListProjects(ctx, status, limit, offset)
	if err != nil {
		return ProjectPage{}, service.failure("list administration projects", err)
	}
	return value, nil
}

func (service *Service) CreateProject(ctx context.Context, input CreateProjectInput) (Project, error) {
	if err := service.requireManage(ctx, input.ActorID); err != nil {
		return Project{}, err
	}
	if err := validateProjectDraft(input.Draft); err != nil {
		return Project{}, err
	}
	now := service.clock.Now().UTC()
	value := projectFromDraft(input.Draft)
	value.ID, value.Status = ProjectID(service.ids.NewID()), ProjectStatusDraft
	value.CreatedBy, value.UpdatedBy = input.ActorID, input.ActorID
	value.Version, value.CreatedAt, value.UpdatedAt = 1, now, now
	stored, err := service.store.CreateProject(ctx, value)
	if err != nil {
		return Project{}, service.failure("create project", err)
	}
	return stored, nil
}

func (service *Service) UpdateProject(ctx context.Context, input UpdateProjectInput) (Project, error) {
	if err := service.requireManage(ctx, input.ActorID); err != nil {
		return Project{}, err
	}
	if err := validateProjectID(input.ProjectID); err != nil {
		return Project{}, err
	}
	if err := validateVersion(input.ExpectedVersion, false); err != nil {
		return Project{}, err
	}
	if err := validateProjectDraft(input.Draft); err != nil {
		return Project{}, err
	}
	current, err := service.store.Project(ctx, input.ProjectID)
	if err != nil {
		return Project{}, service.failure("read project before update", err)
	}
	if current.Version != input.ExpectedVersion {
		return Project{}, ErrConcurrentUpdate
	}
	if current.Status == ProjectStatusPublished {
		return Project{}, fmt.Errorf("%w: unpublish a public project before editing it", ErrConflict)
	}
	updated := projectFromDraft(input.Draft)
	updated.ID, updated.Status = current.ID, current.Status
	updated.CreatedBy, updated.UpdatedBy = current.CreatedBy, input.ActorID
	updated.Version, updated.CreatedAt, updated.UpdatedAt = current.Version+1, current.CreatedAt, service.clock.Now().UTC()
	updated.PublishedAt, updated.UnpublishedAt = current.PublishedAt, current.UnpublishedAt
	stored, err := service.store.UpdateProject(ctx, updated, input.ExpectedVersion)
	if err != nil {
		return Project{}, service.failure("update project", err)
	}
	return stored, nil
}

func (service *Service) PublishProject(ctx context.Context, input ProjectMutationInput) (Project, error) {
	return service.changeProjectStatus(ctx, input, ProjectStatusPublished)
}

func (service *Service) UnpublishProject(ctx context.Context, input ProjectMutationInput) (Project, error) {
	return service.changeProjectStatus(ctx, input, ProjectStatusUnpublished)
}

func (service *Service) changeProjectStatus(ctx context.Context, input ProjectMutationInput, target ProjectStatus) (Project, error) {
	if err := service.requireManage(ctx, input.ActorID); err != nil {
		return Project{}, err
	}
	if err := validateProjectID(input.ProjectID); err != nil {
		return Project{}, err
	}
	if err := validateVersion(input.ExpectedVersion, false); err != nil {
		return Project{}, err
	}
	current, err := service.store.Project(ctx, input.ProjectID)
	if err != nil {
		return Project{}, service.failure("read project before lifecycle change", err)
	}
	if current.Version != input.ExpectedVersion {
		return Project{}, ErrConcurrentUpdate
	}
	now := service.clock.Now().UTC()
	current.UpdatedBy, current.UpdatedAt, current.Version = input.ActorID, now, current.Version+1
	switch target {
	case ProjectStatusPublished:
		if current.Status == ProjectStatusPublished {
			return Project{}, fmt.Errorf("%w: project is already published", ErrConflict)
		}
		current.Status, current.PublishedAt, current.UnpublishedAt = target, &now, nil
		current, err = service.store.PublishProject(ctx, current, input.ExpectedVersion)
	case ProjectStatusUnpublished:
		if current.Status != ProjectStatusPublished {
			return Project{}, fmt.Errorf("%w: only a published project can be unpublished", ErrConflict)
		}
		current.Status, current.UnpublishedAt = target, &now
		current, err = service.store.UnpublishProject(ctx, current, input.ExpectedVersion)
	}
	if err != nil {
		return Project{}, service.failure("change project lifecycle", err)
	}
	return current, nil
}

func (service *Service) requireManage(ctx context.Context, actor UserID) error {
	if err := validateUserID(actor); err != nil {
		return err
	}
	allowed, err := service.authorizer.HasPermission(ctx, actor, PermissionManage)
	if err != nil {
		return fmt.Errorf("%w: authorize Content management: %v", ErrUnavailable, err)
	}
	if !allowed {
		return ErrForbidden
	}
	return nil
}

func (service *Service) failure(operation string, err error) error {
	if errors.Is(err, ErrProfileNotFound) || errors.Is(err, ErrProjectNotFound) || errors.Is(err, ErrProjectSlugExists) || errors.Is(err, ErrConflict) || errors.Is(err, ErrConcurrentUpdate) || errors.Is(err, ErrInvalidModel) {
		return err
	}
	return fmt.Errorf("%w: %s: %v", ErrUnavailable, operation, err)
}

func projectFromDraft(value ProjectDraft) Project {
	return Project{Slug: value.Slug, Title: value.Title, Summary: value.Summary, Description: value.Description, Tags: append([]string(nil), value.Tags...), RepositoryURL: value.RepositoryURL, CaseStudyURL: value.CaseStudyURL, LiveURL: value.LiveURL, CoverImageURL: value.CoverImageURL, DisplayOrder: value.DisplayOrder, Featured: value.Featured}
}

func dateOnly(value time.Time) time.Time {
	return time.Date(value.Year(), value.Month(), value.Day(), 0, 0, 0, 0, time.UTC)
}

func datePointer(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	result := dateOnly(*value)
	return &result
}

type randomIDGenerator struct{}

func (randomIDGenerator) NewID() string { return uuid.NewString() }

type utcClock struct{}

func (utcClock) Now() time.Time { return time.Now().UTC() }
