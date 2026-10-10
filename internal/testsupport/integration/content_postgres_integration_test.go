package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/content"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/jackc/pgx/v5/pgconn"
)

const contentPermissionID identity.PermissionID = "00000000-0000-4000-8000-000000000026"

func TestContentProfileAndProjectsAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, db, base)
	if _, err := identity.NewAuthorizationRepository(db).GrantPermission(ctx, identity.RolePermission{
		RoleID: academyAdminRoleID, PermissionID: contentPermissionID, GrantedAt: base.Add(3 * time.Second),
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant Content permission: %v", err)
	}
	service, err := content.NewPostgreSQLService(db, contentIdentityAuthorizer{service: authorization})
	if err != nil {
		t.Fatalf("new Content service: %v", err)
	}
	contentActorID := content.UserID(academyAdminUserID)
	if _, err := service.AdministrationProfile(ctx, content.UserID(academyDeniedUserID)); !errors.Is(err, content.ErrForbidden) {
		t.Fatalf("unprivileged administration profile error = %v", err)
	}
	if _, err := service.PublicProfile(ctx); !errors.Is(err, content.ErrProfileNotFound) {
		t.Fatalf("empty PublicProfile() error = %v", err)
	}
	profile, err := service.ReplaceProfile(ctx, content.ReplaceProfileInput{ActorID: contentActorID, Draft: contentProfileDraft()})
	if err != nil {
		t.Fatalf("create profile: %v", err)
	}
	if profile.Version != 1 || len(profile.Experiences) != 2 || profile.Experiences[0].Role != "Principal Platform Engineer" || len(profile.Skills) != 3 || profile.Skills[2].Name != "OpenTelemetry" {
		t.Fatalf("created profile = %+v", profile)
	}
	readProfile, err := service.PublicProfile(ctx)
	if err != nil || readProfile.PublicEmail != "hello@kybern.example" || len(readProfile.Education) != 1 || readProfile.Certifications[0].IssuedYear != 2025 {
		t.Fatalf("read profile = %+v, %v", readProfile, err)
	}
	updatedDraft := contentProfileDraft()
	updatedDraft.Bio = "I build secure, observable, and resilient production systems."
	updatedDraft.Experiences = updatedDraft.Experiences[:1]
	updatedProfile, err := service.ReplaceProfile(ctx, content.ReplaceProfileInput{ActorID: contentActorID, ExpectedVersion: 1, Draft: updatedDraft})
	if err != nil || updatedProfile.Version != 2 {
		t.Fatalf("replace profile = %+v, %v", updatedProfile, err)
	}
	var experienceCount int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM content.profile_experiences WHERE profile_id=$1::uuid`, profile.ID).Scan(&experienceCount); err != nil || experienceCount != 1 {
		t.Fatalf("replaced experience count = %d, %v", experienceCount, err)
	}
	if _, err := service.ReplaceProfile(ctx, content.ReplaceProfileInput{ActorID: contentActorID, ExpectedVersion: 1, Draft: updatedDraft}); !errors.Is(err, content.ErrConcurrentUpdate) {
		t.Fatalf("stale profile replacement error = %v", err)
	}

	first, err := service.CreateProject(ctx, content.CreateProjectInput{ActorID: contentActorID, Draft: contentProjectDraft("secure-delivery", "Secure Delivery", 1)})
	if err != nil {
		t.Fatalf("create first project: %v", err)
	}
	second, err := service.CreateProject(ctx, content.CreateProjectInput{ActorID: contentActorID, Draft: contentProjectDraft("observable-platform", "Observable Platform", 10)})
	if err != nil {
		t.Fatalf("create second project: %v", err)
	}
	if _, err := service.PublicProject(ctx, first.Slug); !errors.Is(err, content.ErrProjectNotFound) {
		t.Fatalf("draft public project error = %v", err)
	}
	first, err = service.PublishProject(ctx, content.ProjectMutationInput{ActorID: contentActorID, ProjectID: first.ID, ExpectedVersion: first.Version})
	if err != nil {
		t.Fatalf("publish first project: %v", err)
	}
	second, err = service.PublishProject(ctx, content.ProjectMutationInput{ActorID: contentActorID, ProjectID: second.ID, ExpectedVersion: second.Version})
	if err != nil {
		t.Fatalf("publish second project: %v", err)
	}
	page, err := service.ListPublicProjects(ctx, 20, 0)
	if err != nil || page.Total != 2 || len(page.Items) != 2 || page.Items[0].ID != second.ID || page.Items[1].ID != first.ID {
		t.Fatalf("public project page = %+v, %v", page, err)
	}
	if _, err := service.UpdateProject(ctx, content.UpdateProjectInput{ActorID: contentActorID, ProjectID: first.ID, ExpectedVersion: first.Version, Draft: contentProjectDraft(first.Slug, "Edited While Public", 20)}); !errors.Is(err, content.ErrConflict) {
		t.Fatalf("published update error = %v", err)
	}
	first, err = service.UnpublishProject(ctx, content.ProjectMutationInput{ActorID: contentActorID, ProjectID: first.ID, ExpectedVersion: first.Version})
	if err != nil {
		t.Fatalf("unpublish first project: %v", err)
	}
	if _, err := service.PublicProject(ctx, first.Slug); !errors.Is(err, content.ErrProjectNotFound) {
		t.Fatalf("unpublished public project error = %v", err)
	}
	edit := contentProjectDraft(first.Slug, "Secure Delivery Platform", 5)
	first, err = service.UpdateProject(ctx, content.UpdateProjectInput{ActorID: contentActorID, ProjectID: first.ID, ExpectedVersion: first.Version, Draft: edit})
	if err != nil || first.Title != "Secure Delivery Platform" || first.Version != 4 {
		t.Fatalf("edit unpublished project = %+v, %v", first, err)
	}

	var eventCount int
	var eventPayload []byte
	if err := db.QueryRow(ctx, `SELECT
        (SELECT COUNT(*) FROM shared.outbox_events WHERE event_type='content.project.published.v1'),
        (SELECT payload FROM shared.outbox_events WHERE event_type='content.project.published.v1' ORDER BY created_at,id LIMIT 1)`).Scan(&eventCount, &eventPayload); err != nil || eventCount != 2 {
		t.Fatalf("published event count = %d, %v", eventCount, err)
	}
	var publishedEvent map[string]any
	if err := json.Unmarshal(eventPayload, &publishedEvent); err != nil {
		t.Fatalf("decode published event payload: %v", err)
	}
	if len(publishedEvent) != 5 || publishedEvent["operation"] != "project_published" || publishedEvent["slug"] != "secure-delivery" || publishedEvent["version"] != float64(2) || publishedEvent["projectId"] == "" || publishedEvent["publishedAt"] == "" || strings.Contains(string(eventPayload), "hello@kybern.example") || strings.Contains(string(eventPayload), "+234") || strings.Contains(string(eventPayload), "actorUserId") {
		t.Fatalf("published event payload is incomplete or leaked excluded data: %s", eventPayload)
	}
	if _, err := db.Exec(ctx, `DELETE FROM content.projects WHERE id=$1::uuid`, first.ID); !postgresConstraint(err) {
		t.Fatalf("project delete error = %v, want database constraint", err)
	}
}

func contentProfileDraft() content.ProfileDraft {
	currentStart := time.Date(2023, 2, 1, 0, 0, 0, 0, time.UTC)
	pastStart := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	pastEnd := time.Date(2022, 12, 31, 0, 0, 0, 0, time.UTC)
	return content.ProfileDraft{Bio: "I build secure and resilient production systems.", AvatarURL: "https://cdn.kybern.example/profile.webp", PublicEmail: "hello@kybern.example", Phone: "+234 800 000 0000", WhatsAppNumber: "+234 800 000 0000", Location: "Lagos, Nigeria", GitHubURL: "https://github.com/kybern", LinkedInURL: "https://linkedin.com/in/kybern", TwitterURL: "https://x.com/kybern", Experiences: []content.ExperienceDraft{{Role: "Principal Platform Engineer", Company: "Kybern", StartedOn: currentStart, IsCurrent: true, WorkType: "Full-time", LocationType: "Remote", Location: "Lagos", Description: "Leads secure platform delivery."}, {Role: "Cloud Engineer", Company: "Example", StartedOn: pastStart, EndedOn: &pastEnd, WorkType: "Full-time", LocationType: "Hybrid", Location: "Lagos", Description: "Built reliable cloud systems."}}, Education: []content.EducationDraft{{Degree: "BSc Computer Science", Institution: "Example University", StartedOn: pastStart, EndedOn: &pastEnd, ProgramType: "Degree"}}, Certifications: []content.CertificationDraft{{Name: "Professional Cloud Architect", IssuedYear: 2025}}, Skills: []string{"Go", "PostgreSQL", "OpenTelemetry"}}
}

func contentProjectDraft(slug, title string, order int) content.ProjectDraft {
	return content.ProjectDraft{Slug: slug, Title: title, Summary: "A secure production platform with measurable outcomes.", Description: "This case study describes architecture, delivery controls, and operational outcomes.", Tags: []string{"Go", "PostgreSQL"}, RepositoryURL: "https://github.com/kybern/" + slug, CaseStudyURL: "https://kybern.example/projects/" + slug, LiveURL: "https://" + slug + ".kybern.example", CoverImageURL: "https://cdn.kybern.example/" + slug + ".webp", DisplayOrder: order, Featured: order == 10}
}

func postgresConstraint(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23514"
}

type contentIdentityAuthorizer struct {
	service *identity.AuthorizationService
}

func (adapter contentIdentityAuthorizer) HasPermission(ctx context.Context, userID content.UserID, permission string) (bool, error) {
	return adapter.service.HasPermission(ctx, identity.UserID(userID), permission)
}
