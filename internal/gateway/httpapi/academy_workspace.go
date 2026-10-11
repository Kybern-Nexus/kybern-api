package httpapi

import (
	"context"
	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"net/http"
	"time"
)

type AcademyWorkspaceUseCases interface {
	UpdateCohortSchedule(context.Context, academy.UpdateCohortScheduleInput) (academy.Cohort, error)
	WorkspaceCurricula(context.Context, academy.UserID, academy.CourseID, int, int) (academy.PublicCatalogPage[academy.CurriculumVersion], error)
	WorkspaceCohorts(context.Context, academy.UserID, bool, int, int) (academy.PublicCatalogPage[academy.Cohort], error)
	WorkspaceCourses(context.Context, academy.UserID, academy.CohortID, bool, int, int) (academy.PublicCatalogPage[academy.Course], error)
	CloseCohortApplications(context.Context, academy.CohortMutationInput) (academy.Cohort, error)
	StartCohort(context.Context, academy.CohortMutationInput) (academy.Cohort, error)
}

type AcademyQAFixtureUseCases interface {
	Enroll(context.Context, academy.UserID, academy.UserID, academy.CourseID) (academy.Enrollment, error)
}

func (api *AcademyAPI) ConfigureDevelopmentFixtures(service AcademyQAFixtureUseCases) error {
	if service == nil {
		return ErrInvalidAcademyAPI
	}
	api.qaFixtures = service
	return nil
}

func (api *AcademyAPI) ConfigureWorkspace(service AcademyWorkspaceUseCases) error {
	if service == nil {
		return ErrInvalidAcademyAPI
	}
	api.workspace = service
	return nil
}

func (api *AcademyAPI) registerWorkspace(mux *http.ServeMux) {
	if api.qaFixtures != nil {
		api.curriculumRoute(mux, "POST /v1/admin/academy/qa/courses/{courseID}/enrollments", http.HandlerFunc(api.createQAEnrollment), true)
	}
	if api.workspace == nil {
		return
	}
	api.curriculumRoute(mux, "GET /v1/academy/courses/{courseID}/curricula", http.HandlerFunc(api.listWorkspaceCurricula), false)
	api.curriculumRoute(mux, "PUT /v1/academy/cohorts/{cohortID}/schedule", http.HandlerFunc(api.updateCohortSchedule), true)
	for _, teaching := range []bool{false, true} {
		prefix := "/v1/admin/academy"
		if teaching {
			prefix = "/v1/academy/teaching"
		}
		api.curriculumRoute(mux, "GET "+prefix+"/cohorts", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, ok := principalUser(w, r)
			if !ok {
				return
			}
			limit, offset, ok := parsePage(w, r)
			if !ok {
				return
			}
			page, err := api.workspace.WorkspaceCohorts(r.Context(), actor, teaching, limit, offset)
			if err != nil {
				api.writeError(w, r, "list_workspace_cohorts", err)
				return
			}
			items := make([]any, 0, len(page.Items))
			for _, item := range page.Items {
				items = append(items, cohortResponse(item))
			}
			WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
		}), false)
		api.curriculumRoute(mux, "GET "+prefix+"/cohorts/{cohortID}/courses", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, ok := principalUser(w, r)
			if !ok {
				return
			}
			limit, offset, ok := parsePage(w, r)
			if !ok {
				return
			}
			page, err := api.workspace.WorkspaceCourses(r.Context(), actor, academy.CohortID(r.PathValue("cohortID")), teaching, limit, offset)
			if err != nil {
				api.writeError(w, r, "list_workspace_courses", err)
				return
			}
			items := make([]any, 0, len(page.Items))
			for _, item := range page.Items {
				items = append(items, courseResponse(item))
			}
			WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
		}), false)
	}
	api.curriculumRoute(mux, "POST /v1/academy/cohorts/{cohortID}/close-applications", http.HandlerFunc(api.closeApplications), true)
	api.curriculumRoute(mux, "POST /v1/academy/cohorts/{cohortID}/start", http.HandlerFunc(api.startCohort), true)
}

func (api *AcademyAPI) updateCohortSchedule(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request struct {
		ExpectedUpdatedAt   time.Time `json:"expectedUpdatedAt"`
		ApplicationsOpenAt  time.Time `json:"applicationsOpenAt"`
		ApplicationsCloseAt time.Time `json:"applicationsCloseAt"`
		StartsAt            time.Time `json:"startsAt"`
		EndsAt              time.Time `json:"endsAt"`
	}
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	cohort, err := api.workspace.UpdateCohortSchedule(r.Context(), academy.UpdateCohortScheduleInput{ActorID: actor, CohortID: academy.CohortID(r.PathValue("cohortID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt, ApplicationsOpenAt: request.ApplicationsOpenAt, ApplicationsCloseAt: request.ApplicationsCloseAt, StartsAt: request.StartsAt, EndsAt: request.EndsAt})
	if err != nil {
		api.writeError(w, r, "update_cohort_schedule", err)
		return
	}
	api.logMutation(r, "update_cohort_schedule", actor, "cohort_id", cohort.ID)
	WriteSuccess(w, http.StatusOK, cohortResponse(cohort))
}

func (api *AcademyAPI) listWorkspaceCurricula(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, err := api.workspace.WorkspaceCurricula(r.Context(), actor, academy.CourseID(r.PathValue("courseID")), limit, offset)
	if err != nil {
		api.writeError(w, r, "list_workspace_curricula", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, curriculumResponse(item))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func (api *AcademyAPI) createQAEnrollment(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request struct {
		UserID academy.UserID `json:"userId"`
	}
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	enrollment, err := api.qaFixtures.Enroll(r.Context(), actor, request.UserID, academy.CourseID(r.PathValue("courseID")))
	if err != nil {
		api.writeError(w, r, "create_qa_enrollment_fixture", err)
		return
	}
	api.logMutation(r, "create_qa_enrollment_fixture", actor, "enrollment_id", enrollment.ID)
	WriteSuccess(w, http.StatusOK, map[string]any{"enrollment": enrollmentResponse(enrollment), "qaFixture": true})
}

func (api *AcademyAPI) closeApplications(w http.ResponseWriter, r *http.Request) {
	api.mutateWorkspaceCohort(w, r, "close_cohort_applications", api.workspace.CloseCohortApplications)
}
func (api *AcademyAPI) startCohort(w http.ResponseWriter, r *http.Request) {
	api.mutateWorkspaceCohort(w, r, "start_cohort", api.workspace.StartCohort)
}
func (api *AcademyAPI) mutateWorkspaceCohort(w http.ResponseWriter, r *http.Request, operation string, mutation func(context.Context, academy.CohortMutationInput) (academy.Cohort, error)) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	cohort, err := mutation(r.Context(), academy.CohortMutationInput{ActorID: actor, CohortID: academy.CohortID(r.PathValue("cohortID"))})
	if err != nil {
		api.writeError(w, r, operation, err)
		return
	}
	api.logMutation(r, operation, actor, "cohort_id", cohort.ID)
	WriteSuccess(w, http.StatusOK, cohortResponse(cohort))
}
