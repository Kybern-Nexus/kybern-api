package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
)

type workspaceAPIStub struct {
	denied   bool
	teaching bool
	actor    academy.UserID
}

func (s *workspaceAPIStub) WorkspaceCohorts(_ context.Context, actor academy.UserID, teaching bool, limit, offset int) (academy.PublicCatalogPage[academy.Cohort], error) {
	s.actor = actor
	s.teaching = teaching
	if s.denied {
		return academy.PublicCatalogPage[academy.Cohort]{}, academy.ErrAdministrationForbidden
	}
	return academy.PublicCatalogPage[academy.Cohort]{Items: []academy.Cohort{}, Limit: limit, Offset: offset}, nil
}
func (s *workspaceAPIStub) WorkspaceCourses(context.Context, academy.UserID, academy.CohortID, bool, int, int) (academy.PublicCatalogPage[academy.Course], error) {
	return academy.PublicCatalogPage[academy.Course]{}, nil
}
func (s *workspaceAPIStub) WorkspaceCurricula(context.Context, academy.UserID, academy.CourseID, int, int) (academy.PublicCatalogPage[academy.CurriculumVersion], error) {
	return academy.PublicCatalogPage[academy.CurriculumVersion]{}, nil
}
func (s *workspaceAPIStub) CloseCohortApplications(context.Context, academy.CohortMutationInput) (academy.Cohort, error) {
	return academy.Cohort{}, nil
}
func (s *workspaceAPIStub) StartCohort(context.Context, academy.CohortMutationInput) (academy.Cohort, error) {
	return academy.Cohort{}, nil
}

func TestWorkspaceRoutesRequireSessionsAndDoNotEnableQAFixtures(t *testing.T) {
	api := newAcademyAPIForTest(t, &academyAPIStub{})
	if err := api.ConfigureWorkspace(&workspaceAPIStub{}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/admin/academy/cohorts", "/v1/admin/academy/cohorts/82000000-0000-4000-8000-000000000001/courses", "/v1/academy/teaching/cohorts", "/v1/academy/teaching/cohorts/82000000-0000-4000-8000-000000000001/courses", "/v1/academy/courses/82000000-0000-4000-8000-000000000001/curricula"} {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("%s anonymous status=%d", path, recorder.Code)
		}
	}
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/v1/admin/academy/qa/courses/82000000-0000-4000-8000-000000000001/enrollments", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("disabled QA fixture status=%d", recorder.Code)
	}
}

func (s *workspaceAPIStub) UpdateCohortSchedule(context.Context, academy.UpdateCohortScheduleInput) (academy.Cohort, error) {
	return academy.Cohort{}, nil
}
