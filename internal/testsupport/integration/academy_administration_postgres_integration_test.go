package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	academyAdminUserID       identity.UserID = "31000000-0000-4000-8000-000000000001"
	academyLeadUserID        identity.UserID = "32000000-0000-4000-8000-000000000002"
	academyReplacementUserID identity.UserID = "33000000-0000-4000-8000-000000000003"
	academyAssistantUserID   identity.UserID = "34000000-0000-4000-8000-000000000004"
	academyDeniedUserID      identity.UserID = "35000000-0000-4000-8000-000000000005"
	academyAdminRoleID       identity.RoleID = "36000000-0000-4000-8000-000000000006"
	academyInstructorRoleID  identity.RoleID = "37000000-0000-4000-8000-000000000007"

	academyCohortPermissionID          identity.PermissionID     = "38000000-0000-4000-8000-000000000008"
	academyCoursePermissionID          identity.PermissionID     = "39000000-0000-4000-8000-000000000009"
	academyManagePermissionID          identity.PermissionID     = "3a000000-0000-4000-8000-00000000000a"
	academyReviewPermissionID          identity.PermissionID     = "3b000000-0000-4000-8000-00000000000b"
	academySessionPermissionID         identity.PermissionID     = "3b100000-0000-4000-8000-00000000000b"
	academyAssignmentPermissionID      identity.PermissionID     = "3b200000-0000-4000-8000-00000000000b"
	academyLabPermissionID             identity.PermissionID     = "3b300000-0000-4000-8000-00000000000b"
	academyDiscussionPermissionID      identity.PermissionID     = "3b400000-0000-4000-8000-00000000000b"
	academyAdminRoleAssignmentID       identity.RoleAssignmentID = "3c000000-0000-4000-8000-00000000000c"
	academyLeadRoleAssignmentID        identity.RoleAssignmentID = "3d000000-0000-4000-8000-00000000000d"
	academyReplacementRoleAssignmentID identity.RoleAssignmentID = "3e000000-0000-4000-8000-00000000000e"
	academyAssistantRoleAssignmentID   identity.RoleAssignmentID = "3f000000-0000-4000-8000-00000000000f"

	academyIntegrationCohortID             = "41000000-0000-4000-8000-000000000001"
	academyIntegrationDuplicateCohortID    = "42000000-0000-4000-8000-000000000002"
	academyIntegrationCourseID             = "43000000-0000-4000-8000-000000000003"
	academyIntegrationLeadID               = "44000000-0000-4000-8000-000000000004"
	academyIntegrationAssistantID          = "45000000-0000-4000-8000-000000000005"
	academyIntegrationDuplicateAssistantID = "4b000000-0000-4000-8000-00000000000b"
	academyIntegrationCurriculumID         = "46000000-0000-4000-8000-000000000006"
	academyIntegrationChangeReviewID       = "47000000-0000-4000-8000-000000000007"
	academyIntegrationApprovalReviewID     = "48000000-0000-4000-8000-000000000008"
	academyIntegrationReplacementLeadID    = "49000000-0000-4000-8000-000000000009"
	academyIntegrationCloneID              = "4a000000-0000-4000-8000-00000000000a"
	academyIntegrationWeekID               = "4c000000-0000-4000-8000-00000000000c"
	academyIntegrationMaterialID           = "4d000000-0000-4000-8000-00000000000d"
)

func TestAcademyAdministrationAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(
		t, integration.WithMigrations(migrations.Files),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	clock := &mutableAcademyClock{now: base.Add(10 * time.Minute)}
	ids := &sequenceAcademyIDs{ids: []string{
		academyIntegrationCohortID,
		academyIntegrationDuplicateCohortID,
		academyIntegrationCourseID,
		academyIntegrationLeadID,
		academyIntegrationAssistantID,
		academyIntegrationDuplicateAssistantID,
		academyIntegrationCurriculumID,
		academyIntegrationChangeReviewID,
		academyIntegrationApprovalReviewID,
		academyIntegrationReplacementLeadID,
		academyIntegrationCloneID,
	}}
	store := academy.NewPostgreSQLAdministrationStore(pool)
	service, err := academy.NewAdministrationService(
		store,
		identityAcademyAuthorizer{service: authorization},
		ids,
		clock,
	)
	if err != nil {
		t.Fatalf("NewAdministrationService() error = %v", err)
	}
	contentService, err := academy.NewCurriculumContentService(
		academy.NewPostgreSQLCurriculumContentStore(pool),
		identityAcademyAuthorizer{service: authorization},
		&sequenceAcademyIDs{ids: []string{
			academyIntegrationWeekID, academyIntegrationMaterialID,
		}},
		clock,
	)
	if err != nil {
		t.Fatalf("NewCurriculumContentService() error = %v", err)
	}

	cohort := createAcademyIntegrationCohort(t, ctx, service, base)
	assertDuplicateAcademyCohortRollsBack(t, ctx, service, pool, base)
	assertDeniedAcademyAdministration(t, ctx, store, authorization, base)
	course, lead := createAcademyIntegrationCourse(t, ctx, service, clock, cohort)
	assignAcademyIntegrationAssistant(t, ctx, service, clock, course)
	assertWorkspaceDiscovery(t, ctx, service, store, clock, cohort, course)
	version := exerciseAcademyCurriculumReview(
		t, ctx, service, contentService, clock, course, lead,
	)
	course = publishAcademyIntegrationCourse(
		t, ctx, service, clock, course, version,
	)
	cohort = exerciseAcademyCohortLifecycle(
		t, ctx, service, store, clock, cohort,
	)
	course = replaceAcademyIntegrationLead(
		t, ctx, service, clock, course,
	)
	clone := cloneAcademyIntegrationCurriculum(
		t, ctx, service, clock, course, version,
	)
	assertAcademyCurriculumCloneContent(
		t, ctx, contentService, version, clone,
	)
	clone = assertConcurrentAcademyCurriculumSubmission(
		t, ctx, store, clock, clone,
	)
	assertAcademyArchiveRollback(t, ctx, service, store, pool, clock, course)
	assertAcademyAdministrationReloads(
		t, ctx, store, cohort, course, clone,
	)
	assertAcademyAdministrationEvents(t, ctx, pool, cohort, course, clone)
}

func assertWorkspaceDiscovery(t *testing.T, ctx context.Context, service *academy.AdministrationService, store *academy.PostgreSQLAdministrationStore, clock *mutableAcademyClock, cohort academy.Cohort, course academy.Course) {
	t.Helper()
	adminPage, err := service.WorkspaceCohorts(ctx, academy.UserID(academyAdminUserID), false, 1, 0)
	if err != nil || adminPage.Total != 1 || len(adminPage.Items) != 1 || adminPage.Items[0].Status != academy.CohortStatusDraft {
		t.Fatalf("draft admin discovery=%+v err=%v", adminPage, err)
	}
	for _, user := range []identity.UserID{academyLeadUserID, academyAssistantUserID} {
		page, err := service.WorkspaceCourses(ctx, academy.UserID(user), cohort.ID, true, 1, 0)
		if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != course.ID {
			t.Fatalf("assigned discovery %s=%+v err=%v", user, page, err)
		}
		page, err = service.WorkspaceCourses(ctx, academy.UserID(user), cohort.ID, true, 1, 1)
		if err != nil || page.Total != 1 || len(page.Items) != 0 {
			t.Fatalf("offset page=%+v err=%v", page, err)
		}
	}
	other := academy.UserID(academyReplacementUserID)
	page, err := service.WorkspaceCourses(ctx, other, cohort.ID, true, 20, 0)
	if err != nil || page.Total != 0 {
		t.Fatalf("unassigned discovery=%+v err=%v", page, err)
	}
	future := academy.UserID(academyAssistantUserID)
	page, err = store.ListWorkspaceCourses(ctx, cohort.ID, &future, 20, 0, cohort.CreatedAt)
	if err != nil || page.Total != 0 {
		t.Fatalf("future assignment discovery=%+v err=%v", page, err)
	}
	public, err := store.ListPublicCohorts(ctx, 20, 0, clock.Now())
	if err != nil || public.Total != 0 {
		t.Fatalf("public draft exposure=%+v err=%v", public, err)
	}
}

func setupAcademyAdministrationIdentity(
	t *testing.T,
	ctx context.Context,
	pool academy.AdministrationDatabase,
	base time.Time,
) *identity.AuthorizationService {
	t.Helper()
	users := identity.NewUserRepository(pool)
	for index, subject := range []struct {
		id    identity.UserID
		email string
	}{
		{id: academyAdminUserID, email: "academy-admin@example.com"},
		{id: academyLeadUserID, email: "academy-lead@example.com"},
		{id: academyReplacementUserID, email: "academy-replacement@example.com"},
		{id: academyAssistantUserID, email: "academy-assistant@example.com"},
		{id: academyDeniedUserID, email: "academy-denied@example.com"},
	} {
		createdAt := base.Add(time.Duration(index) * time.Microsecond)
		user, err := identity.NewUser(subject.id, subject.email, createdAt)
		if err != nil {
			t.Fatalf("NewUser(%s) error = %v", subject.id, err)
		}
		user, err = users.Create(ctx, user)
		if err != nil {
			t.Fatalf("create Identity user %s: %v", subject.id, err)
		}
		activatedAt := createdAt.Add(time.Second)
		user.Status = identity.UserStatusActive
		user.StatusChangedAt = activatedAt
		user.UpdatedAt = activatedAt
		if _, err := users.Update(ctx, user, createdAt); err != nil {
			t.Fatalf("activate Identity user %s: %v", subject.id, err)
		}
	}

	repository := identity.NewAuthorizationRepository(pool)
	roles := []identity.Role{
		{
			ID: academyAdminRoleID, Key: identity.PrivilegedRoleAdministrator,
			Name: "Platform administrator", Description: "Administers Academy resources.",
			System: true, CreatedAt: base, UpdatedAt: base,
		},
		{
			ID: academyInstructorRoleID, Key: identity.PrivilegedRoleInstructor,
			Name: "Academy instructor", Description: "Manages assigned course curricula.",
			System: true, CreatedAt: base, UpdatedAt: base,
		},
	}
	for _, role := range roles {
		if _, err := repository.CreateRole(ctx, role); err != nil && !errors.Is(err, identity.ErrRoleKeyAlreadyExists) && !errors.Is(err, identity.ErrRoleAlreadyExists) {
			t.Fatalf("create Identity role %s: %v", role.Key, err)
		}
	}
	permissions := []identity.Permission{
		{ID: academyCohortPermissionID, Key: academy.PermissionCohortAdminister, Name: "Administer cohorts", Description: "Controls Academy cohort lifecycle.", CreatedAt: base, UpdatedAt: base},
		{ID: academyCoursePermissionID, Key: academy.PermissionCourseAdminister, Name: "Administer courses", Description: "Controls Academy courses and instructors.", CreatedAt: base, UpdatedAt: base},
		{ID: academyManagePermissionID, Key: academy.PermissionCurriculumManage, Name: "Manage curriculum", Description: "Creates and submits assigned course curriculum.", CreatedAt: base, UpdatedAt: base},
		{ID: academyReviewPermissionID, Key: academy.PermissionCurriculumReview, Name: "Review curriculum", Description: "Reviews submitted Academy curriculum.", CreatedAt: base, UpdatedAt: base},
		{ID: academySessionPermissionID, Key: academy.PermissionSessionManage, Name: "Manage class sessions", Description: "Manages class sessions for an assigned Academy course.", CreatedAt: base, UpdatedAt: base},
		{ID: academyAssignmentPermissionID, Key: academy.PermissionAssignmentManage, Name: "Manage assignments", Description: "Manages assignments and grading for an assigned Academy course.", CreatedAt: base, UpdatedAt: base},
		{ID: academyLabPermissionID, Key: academy.PermissionLabManage, Name: "Manage Break-It Labs", Description: "Manages labs and reviews for an assigned Academy course.", CreatedAt: base, UpdatedAt: base},
		{ID: academyDiscussionPermissionID, Key: academy.PermissionDiscussionModerate, Name: "Moderate discussions", Description: "Moderates discussions for an assigned Academy course.", CreatedAt: base, UpdatedAt: base},
	}
	for _, permission := range permissions {
		if _, err := repository.CreatePermission(ctx, permission); err != nil && !errors.Is(err, identity.ErrPermissionKeyAlreadyExists) && !errors.Is(err, identity.ErrPermissionAlreadyExists) {
			t.Fatalf("create Identity permission %s: %v", permission.Key, err)
		}
	}
	grantAt := base.Add(2 * time.Second)
	for _, permissionID := range []identity.PermissionID{
		academyCohortPermissionID, academyCoursePermissionID, academyReviewPermissionID,
	} {
		if _, err := repository.GrantPermission(ctx, identity.RolePermission{
			RoleID: academyAdminRoleID, PermissionID: permissionID, GrantedAt: grantAt,
		}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
			t.Fatalf("grant administrator permission %s: %v", permissionID, err)
		}
	}
	if _, err := repository.GrantPermission(ctx, identity.RolePermission{
		RoleID:       academyInstructorRoleID,
		PermissionID: academyManagePermissionID,
		GrantedAt:    grantAt,
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant instructor permission: %v", err)
	}
	if _, err := repository.GrantPermission(ctx, identity.RolePermission{
		RoleID: academyInstructorRoleID, PermissionID: academySessionPermissionID,
		GrantedAt: grantAt,
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant instructor session permission: %v", err)
	}
	if _, err := repository.GrantPermission(ctx, identity.RolePermission{
		RoleID: academyInstructorRoleID, PermissionID: academyAssignmentPermissionID,
		GrantedAt: grantAt,
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant instructor assignment permission: %v", err)
	}
	if _, err := repository.GrantPermission(ctx, identity.RolePermission{
		RoleID: academyInstructorRoleID, PermissionID: academyLabPermissionID,
		GrantedAt: grantAt,
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant instructor lab permission: %v", err)
	}
	if _, err := repository.GrantPermission(ctx, identity.RolePermission{
		RoleID: academyInstructorRoleID, PermissionID: academyDiscussionPermissionID,
		GrantedAt: grantAt,
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant instructor discussion permission: %v", err)
	}
	assignments := []identity.RoleAssignment{
		{ID: academyAdminRoleAssignmentID, UserID: academyAdminUserID, RoleID: academyAdminRoleID, GrantedAt: base.Add(time.Second)},
		{ID: academyLeadRoleAssignmentID, UserID: academyLeadUserID, RoleID: academyInstructorRoleID, GrantedAt: base.Add(time.Second)},
		{ID: academyReplacementRoleAssignmentID, UserID: academyReplacementUserID, RoleID: academyInstructorRoleID, GrantedAt: base.Add(time.Second)},
		{ID: academyAssistantRoleAssignmentID, UserID: academyAssistantUserID, RoleID: academyInstructorRoleID, GrantedAt: base.Add(time.Second)},
	}
	for _, assignment := range assignments {
		if _, err := repository.AssignRole(ctx, assignment); err != nil {
			t.Fatalf("assign Identity role to %s: %v", assignment.UserID, err)
		}
	}
	service, err := identity.NewPostgreSQLAuthorizationService(pool)
	if err != nil {
		t.Fatalf("NewPostgreSQLAuthorizationService() error = %v", err)
	}
	return service
}

func createAcademyIntegrationCohort(
	t *testing.T,
	ctx context.Context,
	service *academy.AdministrationService,
	base time.Time,
) academy.Cohort {
	t.Helper()
	cohort, err := service.CreateCohort(ctx, academy.CreateCohortInput{
		ActorID: academy.UserID(academyAdminUserID), Code: "cohort-2",
		Name: "Cohort 2", Description: "Second Kybern intake.", Capacity: 200,
		ApplicationsOpenAt:  base.Add(24 * time.Hour),
		ApplicationsCloseAt: base.Add(14 * 24 * time.Hour),
		StartsAt:            base.Add(15 * 24 * time.Hour),
		EndsAt:              base.Add(15*24*time.Hour + 12*7*24*time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateCohort() error = %v", err)
	}
	if cohort.ID != academy.CohortID(academyIntegrationCohortID) ||
		cohort.Status != academy.CohortStatusDraft {
		t.Fatalf("created cohort = %+v", cohort)
	}
	return cohort
}

func assertDuplicateAcademyCohortRollsBack(
	t *testing.T,
	ctx context.Context,
	service *academy.AdministrationService,
	pool academy.AdministrationDatabase,
	base time.Time,
) {
	t.Helper()
	_, err := service.CreateCohort(ctx, academy.CreateCohortInput{
		ActorID: academy.UserID(academyAdminUserID), Code: "cohort-2",
		Name: "Duplicate", Capacity: 10,
		ApplicationsOpenAt:  base.Add(24 * time.Hour),
		ApplicationsCloseAt: base.Add(48 * time.Hour),
		StartsAt:            base.Add(72 * time.Hour), EndsAt: base.Add(96 * time.Hour),
	})
	if !errors.Is(err, academy.ErrCohortCodeAlreadyExists) {
		t.Fatalf("duplicate CreateCohort() error = %v", err)
	}
	var events int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM shared.outbox_events
		WHERE event_type = $1`, academy.AcademyCohortCreatedEventType).Scan(&events); err != nil {
		t.Fatalf("count cohort-created events: %v", err)
	}
	if events != 1 {
		t.Errorf("cohort-created event count = %d, want 1", events)
	}
}

func assertDeniedAcademyAdministration(
	t *testing.T,
	ctx context.Context,
	store academy.AdministrationStore,
	authorization *identity.AuthorizationService,
	base time.Time,
) {
	t.Helper()
	service, err := academy.NewAdministrationService(
		store,
		identityAcademyAuthorizer{service: authorization},
		&sequenceAcademyIDs{ids: []string{"4b000000-0000-4000-8000-00000000000b"}},
		&mutableAcademyClock{now: base.Add(11 * time.Minute)},
	)
	if err != nil {
		t.Fatalf("create denied Academy service: %v", err)
	}
	_, err = service.CreateCohort(ctx, academy.CreateCohortInput{
		ActorID: academy.UserID(academyDeniedUserID), Code: "forbidden",
		Name: "Forbidden", Capacity: 10,
		ApplicationsOpenAt:  base.Add(24 * time.Hour),
		ApplicationsCloseAt: base.Add(48 * time.Hour),
		StartsAt:            base.Add(72 * time.Hour), EndsAt: base.Add(96 * time.Hour),
	})
	if !errors.Is(err, academy.ErrAdministrationForbidden) {
		t.Fatalf("denied CreateCohort() error = %v", err)
	}
}

func createAcademyIntegrationCourse(
	t *testing.T,
	ctx context.Context,
	service *academy.AdministrationService,
	clock *mutableAcademyClock,
	cohort academy.Cohort,
) (academy.Course, academy.CourseInstructorAssignment) {
	t.Helper()
	clock.Advance(time.Minute)
	course, lead, err := service.CreateCourse(ctx, academy.CreateCourseInput{
		ActorID: academy.UserID(academyAdminUserID), CohortID: cohort.ID,
		LeadInstructor: academy.UserID(academyLeadUserID), Code: "devops",
		Name: "DevOps", Description: "DevOps engineering course.",
	})
	if err != nil {
		t.Fatalf("CreateCourse() error = %v", err)
	}
	if course.ID != academy.CourseID(academyIntegrationCourseID) ||
		lead.ID != academy.CourseInstructorAssignmentID(academyIntegrationLeadID) ||
		course.LeadInstructorAssignmentID != lead.ID {
		t.Fatalf("created course/lead = %+v / %+v", course, lead)
	}
	return course, lead
}

func assignAcademyIntegrationAssistant(
	t *testing.T,
	ctx context.Context,
	service *academy.AdministrationService,
	clock *mutableAcademyClock,
	course academy.Course,
) {
	t.Helper()
	clock.Advance(time.Minute)
	assignment, err := service.AssignAssistant(ctx, academy.AssignAssistantInput{
		ActorID: academy.UserID(academyAdminUserID), CourseID: course.ID,
		Instructor: academy.UserID(academyAssistantUserID),
	})
	if err != nil {
		t.Fatalf("AssignAssistant() error = %v", err)
	}
	if assignment.ID != academy.CourseInstructorAssignmentID(academyIntegrationAssistantID) ||
		assignment.Role != academy.CourseInstructorRoleAssistant {
		t.Fatalf("assistant assignment = %+v", assignment)
	}
	clock.Advance(time.Minute)
	_, err = service.AssignAssistant(ctx, academy.AssignAssistantInput{
		ActorID: academy.UserID(academyAdminUserID), CourseID: course.ID,
		Instructor: academy.UserID(academyAssistantUserID),
	})
	if !errors.Is(err, academy.ErrInstructorAssignmentAlreadyExists) {
		t.Fatalf("duplicate AssignAssistant() error = %v", err)
	}
}

func exerciseAcademyCurriculumReview(
	t *testing.T,
	ctx context.Context,
	service *academy.AdministrationService,
	contentService *academy.CurriculumContentService,
	clock *mutableAcademyClock,
	course academy.Course,
	lead academy.CourseInstructorAssignment,
) academy.CurriculumVersion {
	t.Helper()
	clock.Advance(time.Minute)
	version, err := service.CreateCurriculum(ctx, academy.CreateCurriculumInput{
		ActorID: academy.UserID(academyLeadUserID), CourseID: course.ID,
	})
	if err != nil {
		t.Fatalf("CreateCurriculum() error = %v", err)
	}
	if version.ID != academy.CurriculumVersionID(academyIntegrationCurriculumID) ||
		version.VersionNumber != 1 || version.CreatedByUserID != lead.InstructorUserID {
		t.Fatalf("created curriculum = %+v", version)
	}
	clock.Advance(time.Minute)
	content, err := contentService.ReplaceVersionContent(ctx, academy.ReplaceCurriculumContentInput{
		ActorID: academy.UserID(academyLeadUserID), VersionID: version.ID,
		ExpectedUpdatedAt: version.UpdatedAt,
		Weeks: []academy.CurriculumWeekDraft{{
			Title: "Platform foundations", Summary: "Build and operate a secure platform.",
			Materials: []academy.CurriculumMaterialDraft{{
				Kind: academy.CurriculumMaterialKindRepository, Title: "Course repository",
				URL: "https://github.com/Kybern-Nexus/course-platform", Description: "Starter repository.",
			}},
		}},
	})
	if err != nil {
		t.Fatalf("ReplaceVersionContent() error = %v", err)
	}
	version = content.Version
	if len(content.Content.Weeks) != 1 || len(content.Content.Weeks[0].Materials) != 1 {
		t.Fatalf("curriculum content = %+v", content.Content)
	}
	_, err = contentService.ReplaceVersionContent(ctx, academy.ReplaceCurriculumContentInput{
		ActorID: academy.UserID(academyLeadUserID), VersionID: version.ID,
		ExpectedUpdatedAt: version.CreatedAt, Weeks: []academy.CurriculumWeekDraft{},
	})
	if !errors.Is(err, academy.ErrConcurrentAdministrationUpdate) {
		t.Fatalf("stale ReplaceVersionContent() error = %v, want concurrent update", err)
	}
	clock.Advance(time.Minute)
	version, err = service.SubmitCurriculum(ctx, academy.CurriculumMutationInput{
		ActorID: academy.UserID(academyLeadUserID), VersionID: version.ID,
	})
	if err != nil {
		t.Fatalf("SubmitCurriculum() error = %v", err)
	}
	clock.Advance(time.Minute)
	version, review, err := service.RequestCurriculumChanges(
		ctx,
		academy.RequestCurriculumChangesInput{
			ActorID: academy.UserID(academyAdminUserID), VersionID: version.ID,
			Feedback: "Add an incident-response assessment.",
		},
	)
	if err != nil {
		t.Fatalf("RequestCurriculumChanges() error = %v", err)
	}
	if review.ID != academy.CurriculumReviewID(academyIntegrationChangeReviewID) ||
		version.Status != academy.CurriculumVersionStatusChangesRequested {
		t.Fatalf("change request = %+v / %+v", version, review)
	}
	clock.Advance(time.Minute)
	version, err = service.SubmitCurriculum(ctx, academy.CurriculumMutationInput{
		ActorID: academy.UserID(academyLeadUserID), VersionID: version.ID,
	})
	if err != nil {
		t.Fatalf("resubmit curriculum: %v", err)
	}
	clock.Advance(time.Minute)
	version, review, err = service.ApproveCurriculum(ctx, academy.CurriculumMutationInput{
		ActorID: academy.UserID(academyAdminUserID), VersionID: version.ID,
	})
	if err != nil {
		t.Fatalf("ApproveCurriculum() error = %v", err)
	}
	if review.ID != academy.CurriculumReviewID(academyIntegrationApprovalReviewID) ||
		version.Status != academy.CurriculumVersionStatusApproved {
		t.Fatalf("approval = %+v / %+v", version, review)
	}
	return version
}

func publishAcademyIntegrationCourse(
	t *testing.T,
	ctx context.Context,
	service *academy.AdministrationService,
	clock *mutableAcademyClock,
	course academy.Course,
	version academy.CurriculumVersion,
) academy.Course {
	t.Helper()
	clock.Advance(time.Minute)
	published, err := service.PublishCourse(ctx, academy.CourseCurriculumInput{
		ActorID: academy.UserID(academyAdminUserID), CourseID: course.ID,
		VersionID: version.ID,
	})
	if err != nil {
		t.Fatalf("PublishCourse() error = %v", err)
	}
	if published.Status != academy.CourseStatusPublished ||
		published.PublishedCurriculumVersionID == nil ||
		*published.PublishedCurriculumVersionID != version.ID {
		t.Fatalf("published course = %+v", published)
	}
	return published
}

func exerciseAcademyCohortLifecycle(
	t *testing.T,
	ctx context.Context,
	service *academy.AdministrationService,
	store *academy.PostgreSQLAdministrationStore,
	clock *mutableAcademyClock,
	cohort academy.Cohort,
) academy.Cohort {
	t.Helper()
	stale := cohort
	clock.Advance(time.Minute)
	opened, err := service.OpenCohortApplications(ctx, academy.CohortMutationInput{
		ActorID: academy.UserID(academyAdminUserID), CohortID: cohort.ID,
	})
	if err != nil {
		t.Fatalf("OpenCohortApplications() error = %v", err)
	}
	clock.Advance(time.Minute)
	_, err = service.ArchiveCourse(ctx, academy.CourseMutationInput{
		ActorID:  academy.UserID(academyAdminUserID),
		CourseID: academy.CourseID(academyIntegrationCourseID),
	})
	if !errors.Is(err, academy.ErrAdministrationConflict) {
		t.Fatalf("archive last open-cohort course error = %v", err)
	}
	if err := stale.OpenApplications(clock.now.Add(time.Second)); err != nil {
		t.Fatalf("prepare stale cohort update: %v", err)
	}
	_, err = store.UpdateCohort(
		ctx, stale, cohort.UpdatedAt, academy.UserID(academyAdminUserID),
	)
	if !errors.Is(err, academy.ErrConcurrentAdministrationUpdate) {
		t.Fatalf("stale UpdateCohort() error = %v", err)
	}
	clock.Advance(time.Minute)
	closed, err := service.CloseCohortApplications(ctx, academy.CohortMutationInput{
		ActorID: academy.UserID(academyAdminUserID), CohortID: cohort.ID,
	})
	if err != nil {
		t.Fatalf("CloseCohortApplications() error = %v", err)
	}
	clock.Advance(time.Minute)
	active, err := service.StartCohort(ctx, academy.CohortMutationInput{
		ActorID: academy.UserID(academyAdminUserID), CohortID: cohort.ID,
	})
	if err != nil {
		t.Fatalf("StartCohort() error = %v", err)
	}
	clock.Advance(time.Minute)
	completed, err := service.CompleteCohort(ctx, academy.CohortMutationInput{
		ActorID: academy.UserID(academyAdminUserID), CohortID: cohort.ID,
	})
	if err != nil {
		t.Fatalf("CompleteCohort() error = %v", err)
	}
	if opened.Status != academy.CohortStatusAcceptingApplications ||
		closed.Status != academy.CohortStatusApplicationsClosed ||
		active.Status != academy.CohortStatusActive ||
		completed.Status != academy.CohortStatusCompleted {
		t.Fatalf("cohort lifecycle = %s/%s/%s/%s", opened.Status, closed.Status, active.Status, completed.Status)
	}
	return completed
}

func replaceAcademyIntegrationLead(
	t *testing.T,
	ctx context.Context,
	service *academy.AdministrationService,
	clock *mutableAcademyClock,
	course academy.Course,
) academy.Course {
	t.Helper()
	clock.Advance(time.Minute)
	updated, previous, replacement, err := service.ReplaceLeadInstructor(
		ctx,
		academy.ReplaceLeadInstructorInput{
			ActorID: academy.UserID(academyAdminUserID), CourseID: course.ID,
			Instructor: academy.UserID(academyReplacementUserID),
			Reason:     "Instructor rotation",
		},
	)
	if err != nil {
		t.Fatalf("ReplaceLeadInstructor() error = %v", err)
	}
	if previous.RevokedAt == nil ||
		replacement.ID != academy.CourseInstructorAssignmentID(academyIntegrationReplacementLeadID) ||
		updated.LeadInstructorAssignmentID != replacement.ID {
		t.Fatalf("lead replacement = %+v / %+v / %+v", updated, previous, replacement)
	}
	return updated
}

func cloneAcademyIntegrationCurriculum(
	t *testing.T,
	ctx context.Context,
	service *academy.AdministrationService,
	clock *mutableAcademyClock,
	course academy.Course,
	source academy.CurriculumVersion,
) academy.CurriculumVersion {
	t.Helper()
	clock.Advance(time.Minute)
	clone, err := service.CloneCurriculum(ctx, academy.CloneCurriculumInput{
		ActorID: academy.UserID(academyReplacementUserID), CourseID: course.ID,
		SourceVersion: source.ID,
	})
	if err != nil {
		t.Fatalf("CloneCurriculum() error = %v", err)
	}
	if clone.ID != academy.CurriculumVersionID(academyIntegrationCloneID) ||
		clone.VersionNumber != 2 || clone.SourceVersionID == nil ||
		*clone.SourceVersionID != source.ID ||
		clone.CreatedByUserID != academy.UserID(academyReplacementUserID) ||
		clone.Status != academy.CurriculumVersionStatusDraft {
		t.Fatalf("cloned curriculum = %+v", clone)
	}
	return clone
}

func assertAcademyCurriculumCloneContent(
	t *testing.T,
	ctx context.Context,
	service *academy.CurriculumContentService,
	source academy.CurriculumVersion,
	clone academy.CurriculumVersion,
) {
	t.Helper()
	sourceResult, err := service.GetVersionContent(
		ctx, academy.UserID(academyAdminUserID), source.ID,
	)
	if err != nil {
		t.Fatalf("GetVersionContent(source) error = %v", err)
	}
	cloneResult, err := service.GetVersionContent(
		ctx, academy.UserID(academyReplacementUserID), clone.ID,
	)
	if err != nil {
		t.Fatalf("GetVersionContent(clone) error = %v", err)
	}
	if len(sourceResult.Content.Weeks) != 1 || len(cloneResult.Content.Weeks) != 1 ||
		sourceResult.Content.Weeks[0].Title != cloneResult.Content.Weeks[0].Title ||
		len(sourceResult.Content.Weeks[0].Materials) != 1 ||
		len(cloneResult.Content.Weeks[0].Materials) != 1 ||
		sourceResult.Content.Weeks[0].Materials[0].URL != cloneResult.Content.Weeks[0].Materials[0].URL {
		t.Fatalf("cloned curriculum content differs: source=%+v clone=%+v", sourceResult.Content, cloneResult.Content)
	}
	if sourceResult.Content.Weeks[0].ID == cloneResult.Content.Weeks[0].ID ||
		sourceResult.Content.Weeks[0].Materials[0].ID == cloneResult.Content.Weeks[0].Materials[0].ID {
		t.Fatalf("cloned curriculum reused source row IDs: source=%+v clone=%+v", sourceResult.Content, cloneResult.Content)
	}
	_, err = service.ReplaceVersionContent(ctx, academy.ReplaceCurriculumContentInput{
		ActorID: academy.UserID(academyLeadUserID), VersionID: source.ID,
		ExpectedUpdatedAt: source.UpdatedAt, Weeks: []academy.CurriculumWeekDraft{},
	})
	if !errors.Is(err, academy.ErrCurriculumContentConflict) {
		t.Fatalf("ReplaceVersionContent(approved source) error = %v, want conflict", err)
	}
}

func assertAcademyArchiveRollback(
	t *testing.T,
	ctx context.Context,
	service *academy.AdministrationService,
	store *academy.PostgreSQLAdministrationStore,
	pool academy.AdministrationDatabase,
	clock *mutableAcademyClock,
	course academy.Course,
) {
	t.Helper()
	_, err := pool.Exec(ctx, `
		CREATE FUNCTION shared.reject_academy_archive_event()
		RETURNS TRIGGER LANGUAGE plpgsql AS $$
		BEGIN
		    IF NEW.event_type = 'academy.course.status_changed.v1'
		       AND NEW.payload ->> 'status' = 'archived' THEN
		        RAISE EXCEPTION 'forced archive event failure';
		    END IF;
		    RETURN NEW;
		END;
		$$;
		CREATE TRIGGER reject_academy_archive_event
		BEFORE INSERT ON shared.outbox_events
		FOR EACH ROW EXECUTE FUNCTION shared.reject_academy_archive_event();`)
	if err != nil {
		t.Fatalf("install archive-event failure trigger: %v", err)
	}
	clock.Advance(time.Minute)
	_, err = service.ArchiveCourse(ctx, academy.CourseMutationInput{
		ActorID: academy.UserID(academyAdminUserID), CourseID: course.ID,
	})
	if !errors.Is(err, academy.ErrAdministrationUnavailable) {
		t.Fatalf("ArchiveCourse() forced failure = %v", err)
	}
	reloaded, err := store.FindCourse(ctx, course.ID)
	if err != nil {
		t.Fatalf("reload course after failed archive: %v", err)
	}
	if reloaded.Status != academy.CourseStatusPublished {
		t.Fatalf("course status after failed event = %q, want published", reloaded.Status)
	}
	if _, err := pool.Exec(ctx, `
		DROP TRIGGER reject_academy_archive_event ON shared.outbox_events;
		DROP FUNCTION shared.reject_academy_archive_event();`); err != nil {
		t.Fatalf("remove archive-event failure trigger: %v", err)
	}
	clock.Advance(time.Minute)
	archived, err := service.ArchiveCourse(ctx, academy.CourseMutationInput{
		ActorID: academy.UserID(academyAdminUserID), CourseID: course.ID,
	})
	if err != nil {
		t.Fatalf("ArchiveCourse() retry error = %v", err)
	}
	if archived.Status != academy.CourseStatusArchived {
		t.Fatalf("archived course status = %q", archived.Status)
	}
}

func assertConcurrentAcademyCurriculumSubmission(
	t *testing.T,
	ctx context.Context,
	store *academy.PostgreSQLAdministrationStore,
	clock *mutableAcademyClock,
	clone academy.CurriculumVersion,
) academy.CurriculumVersion {
	t.Helper()
	assignment, err := store.FindInstructorAssignment(
		ctx,
		academy.CourseInstructorAssignmentID(academyIntegrationReplacementLeadID),
	)
	if err != nil {
		t.Fatalf("find replacement lead for concurrent submission: %v", err)
	}
	previousUpdatedAt := clone.UpdatedAt
	clock.Advance(time.Minute)
	first := clone
	if err := first.Submit(assignment, clock.now); err != nil {
		t.Fatalf("prepare first concurrent curriculum submission: %v", err)
	}
	second := clone
	if err := second.Submit(assignment, clock.now.Add(time.Second)); err != nil {
		t.Fatalf("prepare second concurrent curriculum submission: %v", err)
	}
	type result struct {
		version academy.CurriculumVersion
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	var workers sync.WaitGroup
	for _, candidate := range []academy.CurriculumVersion{first, second} {
		candidate := candidate
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			stored, updateErr := store.UpdateCurriculumVersion(
				ctx,
				candidate,
				previousUpdatedAt,
				academy.UserID(academyReplacementUserID),
			)
			results <- result{version: stored, err: updateErr}
		}()
	}
	close(start)
	workers.Wait()
	close(results)
	winners := 0
	conflicts := 0
	var winner academy.CurriculumVersion
	for outcome := range results {
		switch {
		case outcome.err == nil:
			winners++
			winner = outcome.version
		case errors.Is(outcome.err, academy.ErrConcurrentAdministrationUpdate):
			conflicts++
		default:
			t.Fatalf("concurrent curriculum submission error = %v", outcome.err)
		}
	}
	if winners != 1 || conflicts != 1 ||
		winner.Status != academy.CurriculumVersionStatusInReview {
		t.Fatalf(
			"concurrent curriculum results = winners %d, conflicts %d, version %+v",
			winners,
			conflicts,
			winner,
		)
	}
	return winner
}

func assertAcademyAdministrationReloads(
	t *testing.T,
	ctx context.Context,
	store *academy.PostgreSQLAdministrationStore,
	cohort academy.Cohort,
	course academy.Course,
	clone academy.CurriculumVersion,
) {
	t.Helper()
	reloadedCohort, err := store.FindCohort(ctx, cohort.ID)
	if err != nil || reloadedCohort.Status != academy.CohortStatusCompleted {
		t.Fatalf("reloaded cohort = %+v, %v", reloadedCohort, err)
	}
	reloadedCourse, err := store.FindCourse(ctx, course.ID)
	if err != nil || reloadedCourse.Status != academy.CourseStatusArchived ||
		reloadedCourse.LeadInstructorAssignmentID != academy.CourseInstructorAssignmentID(academyIntegrationReplacementLeadID) {
		t.Fatalf("reloaded course = %+v, %v", reloadedCourse, err)
	}
	cohorts, err := store.ListCohorts(ctx, 20)
	if err != nil || len(cohorts) != 1 || cohorts[0].ID != cohort.ID {
		t.Fatalf("Academy cohorts = %+v, %v", cohorts, err)
	}
	courses, err := store.ListCoursesByCohort(ctx, cohort.ID, 20)
	if err != nil || len(courses) != 1 || courses[0].ID != course.ID {
		t.Fatalf("cohort courses = %+v, %v", courses, err)
	}
	assignments, err := store.ListInstructorAssignmentsByCourse(ctx, course.ID, 20)
	if err != nil || len(assignments) != 3 {
		t.Fatalf("course instructor assignments = %+v, %v", assignments, err)
	}
	versions, err := store.ListCurriculumVersionsByCourse(ctx, course.ID, 20)
	if err != nil || len(versions) != 2 || versions[1].ID != clone.ID {
		t.Fatalf("course curriculum versions = %+v, %v", versions, err)
	}
	reloadedClone, err := store.FindCurriculumVersion(ctx, clone.ID)
	if err != nil || reloadedClone.SourceVersionID == nil ||
		*reloadedClone.SourceVersionID != academy.CurriculumVersionID(academyIntegrationCurriculumID) {
		t.Fatalf("reloaded clone = %+v, %v", reloadedClone, err)
	}
	reviews, err := store.ListCurriculumReviewsByVersion(
		ctx,
		academy.CurriculumVersionID(academyIntegrationCurriculumID),
		20,
	)
	if err != nil || len(reviews) != 2 {
		t.Fatalf("curriculum reviews = %+v, %v", reviews, err)
	}
	approval, err := store.FindCurriculumReview(
		ctx,
		academy.CurriculumReviewID(academyIntegrationApprovalReviewID),
	)
	if err != nil || approval.Decision != academy.CurriculumReviewDecisionApproved {
		t.Fatalf("approval review = %+v, %v", approval, err)
	}
	if _, err := store.ListCohorts(ctx, 101); !errors.Is(err, academy.ErrInvalidModel) {
		t.Fatalf("unbounded cohort list error = %v", err)
	}
}

func assertAcademyAdministrationEvents(
	t *testing.T,
	ctx context.Context,
	pool academy.AdministrationDatabase,
	cohort academy.Cohort,
	course academy.Course,
	clone academy.CurriculumVersion,
) {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT event_type, subject, payload
		FROM shared.outbox_events
		WHERE source = 'kybern-api/academy'`)
	if err != nil {
		t.Fatalf("query Academy administration events: %v", err)
	}
	defer rows.Close()
	counts := make(map[string]int)
	var courseCreated map[string]any
	var cloneCreated map[string]any
	total := 0
	for rows.Next() {
		var eventType, subject string
		var payload []byte
		if err := rows.Scan(&eventType, &subject, &payload); err != nil {
			t.Fatalf("scan Academy administration event: %v", err)
		}
		total++
		counts[eventType]++
		if strings.Contains(string(payload), "@") {
			t.Errorf("event %q contains email-like data: %s", eventType, payload)
		}
		if strings.Contains(string(payload), "github.com") || strings.Contains(string(payload), "Platform foundations") {
			t.Errorf("event %q contains curriculum prose or URL: %s", eventType, payload)
		}
		var decoded map[string]any
		if err := json.Unmarshal(payload, &decoded); err != nil {
			t.Fatalf("decode event %q payload: %v", eventType, err)
		}
		if eventType == academy.AcademyCourseCreatedEventType && subject == string(course.ID) {
			courseCreated = decoded
		}
		if eventType == academy.AcademyCurriculumVersionCreatedEventType && subject == string(clone.ID) {
			cloneCreated = decoded
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate Academy administration events: %v", err)
	}
	wantCounts := map[string]int{
		academy.AcademyCohortCreatedEventType:             1,
		academy.AcademyCohortStatusChangedEventType:       4,
		academy.AcademyCourseCreatedEventType:             1,
		academy.AcademyCourseStatusChangedEventType:       2,
		academy.AcademyCourseInstructorAssignedEventType:  2,
		academy.AcademyCourseLeadReplacedEventType:        1,
		academy.AcademyCurriculumVersionCreatedEventType:  2,
		academy.AcademyCurriculumSubmittedEventType:       3,
		academy.AcademyCurriculumReviewedEventType:        2,
		academy.AcademyCurriculumContentReplacedEventType: 1,
	}
	if total != 19 {
		t.Errorf("Academy administration event total = %d, want 19", total)
	}
	for eventType, want := range wantCounts {
		if counts[eventType] != want {
			t.Errorf("event %q count = %d, want %d", eventType, counts[eventType], want)
		}
	}
	if courseCreated["operation"] != "course_created" ||
		courseCreated["actorId"] != string(academyAdminUserID) ||
		courseCreated["cohortId"] != string(cohort.ID) ||
		courseCreated["courseId"] != string(course.ID) ||
		courseCreated["status"] != string(academy.CourseStatusDraft) {
		t.Errorf("course-created payload = %#v", courseCreated)
	}
	if cloneCreated["operation"] != "curriculum_version_created" ||
		cloneCreated["actorId"] != string(academyReplacementUserID) ||
		cloneCreated["courseId"] != string(course.ID) ||
		cloneCreated["curriculumVersionId"] != string(clone.ID) ||
		cloneCreated["sourceCurriculumVersionId"] != academyIntegrationCurriculumID ||
		cloneCreated["status"] != string(academy.CurriculumVersionStatusDraft) {
		t.Errorf("clone-created payload = %#v", cloneCreated)
	}
}

type identityAcademyAuthorizer struct {
	service *identity.AuthorizationService
}

func (adapter identityAcademyAuthorizer) HasPermission(
	ctx context.Context,
	userID academy.UserID,
	permission string,
) (bool, error) {
	return adapter.service.HasPermission(ctx, identity.UserID(userID), permission)
}

type sequenceAcademyIDs struct {
	ids  []string
	next int
}

func (generator *sequenceAcademyIDs) NewID() (string, error) {
	if generator.next >= len(generator.ids) {
		return "", errors.New("Academy integration ID sequence exhausted")
	}
	id := generator.ids[generator.next]
	generator.next++
	return id, nil
}

type mutableAcademyClock struct{ now time.Time }

func (clock *mutableAcademyClock) Now() time.Time { return clock.now }

func (clock *mutableAcademyClock) Advance(duration time.Duration) {
	clock.now = clock.now.Add(duration)
}
