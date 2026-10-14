package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
)

func (api *AcademyAPI) changeCoursePaymentOptions(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request struct {
		ExpectedUpdatedAt time.Time       `json:"expectedUpdatedAt"`
		InstallmentTerms  json.RawMessage `json:"installmentTerms"`
	}
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	if len(request.InstallmentTerms) == 0 {
		writeValidation(w)
		return
	}
	var terms *installmentTermsRequest
	if !bytes.Equal(bytes.TrimSpace(request.InstallmentTerms), []byte("null")) {
		terms = &installmentTermsRequest{}
		decoder := json.NewDecoder(bytes.NewReader(request.InstallmentTerms))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(terms); err != nil {
			writeValidation(w)
			return
		}
	}
	writer, ok := api.admin.(interface {
		ChangeCoursePaymentOptions(context.Context, academy.ChangeCoursePaymentOptionsInput) (academy.Course, error)
	})
	if !ok {
		api.writeError(w, r, "course_payment_options", academy.ErrAdministrationUnavailable)
		return
	}
	course, err := writer.ChangeCoursePaymentOptions(r.Context(), academy.ChangeCoursePaymentOptionsInput{ActorID: actor, CourseID: academy.CourseID(r.PathValue("courseID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt, Terms: terms.input()})
	if err != nil {
		api.writeError(w, r, "course_payment_options", err)
		return
	}
	WriteSuccess(w, http.StatusOK, courseResponse(course))
}
