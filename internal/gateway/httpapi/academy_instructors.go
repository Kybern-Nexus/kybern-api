package httpapi

import (
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/instructoradmin"
	"net/http"
)

func (api *AcademyAPI) ConfigureInstructors(service *instructoradmin.Service) {
	api.instructors = service
}
func (api *AcademyAPI) registerInstructorAdministration(mux *http.ServeMux) {
	if api.instructors == nil {
		return
	}
	api.curriculumRoute(mux, "GET /v1/admin/academy/instructors", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := principalUser(w, r)
		if !ok {
			return
		}
		limit, offset, ok := parsePage(w, r)
		if !ok {
			return
		}
		page, err := api.instructors.List(r.Context(), actor, r.URL.Query().Get("search"), limit, offset)
		if err != nil {
			api.writeError(w, r, "list_instructors", err)
			return
		}
		WriteSuccessWithMeta(w, http.StatusOK, page.Items, pageMeta(page.Total, page.Limit, page.Offset))
	}), false)
	api.curriculumRoute(mux, "GET /v1/admin/academy/instructors/{userID}/assignments", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := principalUser(w, r)
		if !ok {
			return
		}
		limit, offset, ok := parsePage(w, r)
		if !ok {
			return
		}
		page, err := api.instructors.Assignments(r.Context(), actor, r.PathValue("userID"), limit, offset)
		if err != nil {
			api.writeError(w, r, "instructor_assignments", err)
			return
		}
		WriteSuccessWithMeta(w, http.StatusOK, page.Items, pageMeta(page.Total, page.Limit, page.Offset))
	}), false)
	api.curriculumRoute(mux, "POST /v1/admin/academy/instructors/{userID}/changes", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := principalUser(w, r)
		if !ok {
			return
		}
		var body struct {
			Operation         string `json:"operation"`
			CourseID          string `json:"courseId"`
			AssignmentID      string `json:"assignmentId"`
			ReplacementUserID string `json:"replacementUserId"`
			Reason            string `json:"reason"`
		}
		if !decodeAcademyJSON(w, r, &body) {
			return
		}
		err := api.instructors.Change(r.Context(), actor, r.PathValue("userID"), body.Operation, body.CourseID, body.AssignmentID, body.ReplacementUserID, body.Reason)
		if err != nil {
			api.writeError(w, r, "change_instructor", err)
			return
		}
		api.logMutation(r, "change_instructor", actor, "instructor_user_id", r.PathValue("userID"))
		w.WriteHeader(http.StatusNoContent)
	}), true)
}
