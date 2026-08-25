package content

import (
	"context"
	"errors"
	"testing"
	"time"
)

const (
	testActorID   UserID    = "a1000000-0000-4000-8000-000000000001"
	testProjectID ProjectID = "a2000000-0000-4000-8000-000000000002"
)

func TestContentManagementRequiresPermission(t *testing.T) {
	store := &contentStoreStub{}
	service, _ := NewService(store, contentAuthorizerStub{}, &contentIDStub{}, contentClockStub{})
	if _, err := service.CreateProject(context.Background(), CreateProjectInput{ActorID: testActorID, Draft: validProjectDraft()}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("CreateProject() error = %v", err)
	}
	if store.createCalls != 0 {
		t.Fatalf("forbidden create persistence calls = %d", store.createCalls)
	}
}

func TestReplaceProfileCreatesNormalizedSnapshotAndRejectsStaleVersion(t *testing.T) {
	store := &contentStoreStub{profileErr: ErrProfileNotFound}
	service, _ := NewService(store, contentAuthorizerStub{allowed: true}, &contentIDStub{}, contentClockStub{})
	created, err := service.ReplaceProfile(context.Background(), ReplaceProfileInput{ActorID: testActorID, Draft: validProfileDraft()})
	if err != nil {
		t.Fatalf("ReplaceProfile() error = %v", err)
	}
	if created.Version != 1 || len(created.Experiences) != 1 || created.Experiences[0].Position != 0 || len(created.Skills) != 2 {
		t.Fatalf("created profile = %+v", created)
	}
	store.profile, store.profileErr = created, nil
	if _, err := service.ReplaceProfile(context.Background(), ReplaceProfileInput{ActorID: testActorID, ExpectedVersion: 2, Draft: validProfileDraft()}); !errors.Is(err, ErrConcurrentUpdate) {
		t.Fatalf("stale ReplaceProfile() error = %v", err)
	}
	if store.replaceCalls != 1 {
		t.Fatalf("stale replacement persistence calls = %d, want 1", store.replaceCalls)
	}
}

func TestProjectLifecycleRequiresUnpublishBeforeEditing(t *testing.T) {
	now := contentClockStub{}.Now()
	store := &contentStoreStub{project: Project{ID: testProjectID, Slug: "delivery-platform", Status: ProjectStatusDraft, Version: 1, CreatedBy: testActorID, CreatedAt: now, UpdatedAt: now}}
	service, _ := NewService(store, contentAuthorizerStub{allowed: true}, &contentIDStub{}, contentClockStub{})
	published, err := service.PublishProject(context.Background(), ProjectMutationInput{ActorID: testActorID, ProjectID: testProjectID, ExpectedVersion: 1})
	if err != nil || published.Status != ProjectStatusPublished || published.PublishedAt == nil || store.publishCalls != 1 {
		t.Fatalf("PublishProject() = %+v, %v calls=%d", published, err, store.publishCalls)
	}
	store.project = published
	if _, err := service.UpdateProject(context.Background(), UpdateProjectInput{ActorID: testActorID, ProjectID: testProjectID, ExpectedVersion: 2, Draft: validProjectDraft()}); !errors.Is(err, ErrConflict) {
		t.Fatalf("published UpdateProject() error = %v", err)
	}
	unpublished, err := service.UnpublishProject(context.Background(), ProjectMutationInput{ActorID: testActorID, ProjectID: testProjectID, ExpectedVersion: 2})
	if err != nil || unpublished.Status != ProjectStatusUnpublished || unpublished.UnpublishedAt == nil || store.unpublishCalls != 1 {
		t.Fatalf("UnpublishProject() = %+v, %v calls=%d", unpublished, err, store.unpublishCalls)
	}
}

func TestContentValidationRejectsUnsafeURLsAndDuplicateTags(t *testing.T) {
	draft := validProjectDraft()
	draft.RepositoryURL = "http://github.com/example/project"
	if err := validateProjectDraft(draft); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("unsafe URL validation error = %v", err)
	}
	draft = validProjectDraft()
	draft.Tags = []string{"Go", "go"}
	if err := validateProjectDraft(draft); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("duplicate tag validation error = %v", err)
	}
}

func validProjectDraft() ProjectDraft {
	return ProjectDraft{Slug: "delivery-platform", Title: "Delivery Platform", Summary: "A secure delivery platform.", Description: "A production case study with measurable operational outcomes.", Tags: []string{"Go", "PostgreSQL"}, RepositoryURL: "https://github.com/example/delivery", CaseStudyURL: "https://example.com/case-studies/delivery", DisplayOrder: 10, Featured: true}
}

func validProfileDraft() ProfileDraft {
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	return ProfileDraft{Bio: "I build secure and reliable systems.", AvatarURL: "https://cdn.example.com/avatar.webp", PublicEmail: "hello@example.com", Phone: "+234 800 000 0000", WhatsAppNumber: "+234 800 000 0000", Location: "Lagos, Nigeria", GitHubURL: "https://github.com/example", LinkedInURL: "https://linkedin.com/in/example", Experiences: []ExperienceDraft{{Role: "Platform Engineer", Company: "Kybern", StartedOn: start, IsCurrent: true, WorkType: "Full-time", LocationType: "Remote", Description: "Built production platforms."}}, Education: []EducationDraft{{Degree: "BSc Computer Science", Institution: "Example University", StartedOn: start, ProgramType: "Degree"}}, Certifications: []CertificationDraft{{Name: "Cloud Architect", IssuedYear: 2025}}, Skills: []string{"Go", "PostgreSQL"}}
}

type contentStoreStub struct {
	profile        Profile
	profileErr     error
	project        Project
	replaceCalls   int
	createCalls    int
	publishCalls   int
	unpublishCalls int
}

func (stub *contentStoreStub) Profile(context.Context) (Profile, error) {
	return stub.profile, stub.profileErr
}
func (stub *contentStoreStub) ReplaceProfile(_ context.Context, value Profile, _ int64) (Profile, error) {
	stub.replaceCalls++
	stub.profile = value
	stub.profileErr = nil
	return value, nil
}
func (*contentStoreStub) ListPublicProjects(context.Context, int, int) (ProjectPage, error) {
	return ProjectPage{}, nil
}
func (*contentStoreStub) PublicProject(context.Context, string) (Project, error) {
	return Project{}, nil
}
func (*contentStoreStub) ListProjects(context.Context, *ProjectStatus, int, int) (ProjectPage, error) {
	return ProjectPage{}, nil
}
func (stub *contentStoreStub) Project(context.Context, ProjectID) (Project, error) {
	return stub.project, nil
}
func (stub *contentStoreStub) CreateProject(_ context.Context, value Project) (Project, error) {
	stub.createCalls++
	return value, nil
}
func (*contentStoreStub) UpdateProject(_ context.Context, value Project, _ int64) (Project, error) {
	return value, nil
}
func (stub *contentStoreStub) PublishProject(_ context.Context, value Project, _ int64) (Project, error) {
	stub.publishCalls++
	stub.project = value
	return value, nil
}
func (stub *contentStoreStub) UnpublishProject(_ context.Context, value Project, _ int64) (Project, error) {
	stub.unpublishCalls++
	stub.project = value
	return value, nil
}

type contentAuthorizerStub struct{ allowed bool }

func (stub contentAuthorizerStub) HasPermission(context.Context, UserID, string) (bool, error) {
	return stub.allowed, nil
}

type contentIDStub struct{ next int }

func (stub *contentIDStub) NewID() string {
	stub.next++
	return []string{"b1000000-0000-4000-8000-000000000001", "b2000000-0000-4000-8000-000000000002", "b3000000-0000-4000-8000-000000000003", "b4000000-0000-4000-8000-000000000004", "b5000000-0000-4000-8000-000000000005"}[(stub.next-1)%5]
}

type contentClockStub struct{}

func (contentClockStub) Now() time.Time { return time.Date(2026, 8, 25, 10, 0, 0, 0, time.UTC) }
