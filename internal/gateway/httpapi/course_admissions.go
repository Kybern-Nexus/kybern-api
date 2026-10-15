package httpapi

import (
	"context"
	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"net/http"
	"time"
)

func (api *AcademyAPI) changeCourseAdmissions(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request struct {
		ExpectedUpdatedAt time.Time `json:"expectedUpdatedAt"`
		ApplicationsOpen  *bool     `json:"applicationsOpen"`
	}
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	if request.ApplicationsOpen == nil {
		writeValidation(w)
		return
	}
	writer, ok := api.admin.(interface {
		ChangeCourseAdmissions(context.Context, academy.ChangeCourseAdmissionsInput) (academy.Course, error)
	})
	if !ok {
		api.writeError(w, r, "course_admissions", academy.ErrAdministrationUnavailable)
		return
	}
	course, err := writer.ChangeCourseAdmissions(r.Context(), academy.ChangeCourseAdmissionsInput{ActorID: actor, CourseID: academy.CourseID(r.PathValue("courseID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt, Open: *request.ApplicationsOpen})
	if err != nil {
		api.writeError(w, r, "course_admissions", err)
		return
	}
	WriteSuccess(w, http.StatusOK, courseResponse(course))
}
