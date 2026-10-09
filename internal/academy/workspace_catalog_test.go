package academy

import (
	"context"
	"errors"
	"testing"
	"time"
)

type workspaceStoreStub struct {
	administrationStoreStub
	calls      int
	instructor *UserID
}

func (s *workspaceStoreStub) ListWorkspaceCohorts(_ context.Context, instructor *UserID, limit, offset int, _ time.Time) (PublicCatalogPage[Cohort], error) {
	s.calls++
	s.instructor = instructor
	return PublicCatalogPage[Cohort]{Limit: limit, Offset: offset}, nil
}
func (s *workspaceStoreStub) ListWorkspaceCourses(_ context.Context, _ CohortID, instructor *UserID, limit, offset int, _ time.Time) (PublicCatalogPage[Course], error) {
	s.calls++
	s.instructor = instructor
	return PublicCatalogPage[Course]{Limit: limit, Offset: offset}, nil
}
func (s *workspaceStoreStub) ListWorkspaceCurricula(context.Context, CourseID, int, int, time.Time) (PublicCatalogPage[CurriculumVersion], error) {
	s.calls++
	return PublicCatalogPage[CurriculumVersion]{}, nil
}

func TestWorkspaceDiscoveryScopesInstructorAndDeniesBeforeReading(t *testing.T) {
	for _, teaching := range []bool{false, true} {
		store := &workspaceStoreStub{}
		authorizer := &administrationAuthorizerStub{decisions: map[string]bool{}}
		service, err := NewAdministrationService(store, authorizer, &academyIDGeneratorStub{}, administrationClockStub{now: administrationTestTime()})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = service.WorkspaceCohorts(context.Background(), adminActorID, teaching, 20, 0); !errors.Is(err, ErrAdministrationForbidden) || store.calls != 0 {
			t.Fatalf("denied read = %v, calls=%d", err, store.calls)
		}
		permission := PermissionCohortAdminister
		if teaching {
			permission = PermissionCurriculumManage
		}
		authorizer.decisions[permissionDecisionKey(adminActorID, permission)] = true
		page, err := service.WorkspaceCohorts(context.Background(), adminActorID, teaching, 10, 7)
		if err != nil || page.Limit != 10 || page.Offset != 7 {
			t.Fatalf("authorized page=%+v err=%v", page, err)
		}
		if teaching && (store.instructor == nil || *store.instructor != adminActorID) {
			t.Fatal("teaching read must be scoped to the authenticated instructor")
		}
		if !teaching && store.instructor != nil {
			t.Fatal("admin read must include all cohorts")
		}
	}
}

func TestDevelopmentFixtureRejectsRealInactiveUnpublishedAndExpiredCourses(t *testing.T) {
	now := administrationTestTime()
	cohort := Cohort{ID: adminCohortID, Code: "qa-test", Status: CohortStatusActive, StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour)}
	course := Course{CohortID: cohort.ID, Status: CourseStatusPublished}
	if !developmentFixtureCourseAllowed(cohort, course, now) {
		t.Fatal("valid fixture rejected")
	}
	for _, code := range []string{"real-2026", "QA-test", ""} {
		candidate := cohort
		candidate.Code = code
		if developmentFixtureCourseAllowed(candidate, course, now) {
			t.Fatalf("real cohort %q allowed", code)
		}
	}
	for _, status := range []CohortStatus{CohortStatusDraft, CohortStatusCompleted, CohortStatusCancelled} {
		candidate := cohort
		candidate.Status = status
		if developmentFixtureCourseAllowed(candidate, course, now) {
			t.Fatalf("inactive %s allowed", status)
		}
	}
	if developmentFixtureCourseAllowed(cohort, course, cohort.EndsAt) || developmentFixtureCourseAllowed(cohort, course, cohort.StartsAt.Add(-time.Second)) {
		t.Fatal("out-of-window fixture allowed")
	}
	course.Status = CourseStatusDraft
	if developmentFixtureCourseAllowed(cohort, course, now) {
		t.Fatal("draft course allowed")
	}
}
