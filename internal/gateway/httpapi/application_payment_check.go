package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
)

func (api *AcademyAPI) ConfigurePaymentRecovery(recovery interface {
	CheckEnrollment(context.Context, billing.UserID, billing.SubjectID) (string, error)
}, entry interface {
	HasPassword(context.Context, identity.UserID) (bool, error)
}) {
	api.paymentRecovery = recovery
	api.applicantEntry = entry
}
func (api *AcademyAPI) checkApplicationPayment(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	reader, ok := api.applications.(interface {
		GetApplication(context.Context, academy.UserID, academy.ApplicationID) (academy.Application, error)
	})
	if !ok {
		api.writeError(w, r, "payment_check", academy.ErrApplicationEnrollmentUnavailable)
		return
	}
	application, err := reader.GetApplication(r.Context(), actor, academy.ApplicationID(r.PathValue("applicationID")))
	if err != nil {
		api.writeError(w, r, "payment_check", err)
		return
	}
	if api.paymentRecovery == nil {
		api.writeError(w, r, "payment_check", billing.ErrPaymentProviderUnavailable)
		return
	}
	status, err := api.paymentRecovery.CheckEnrollment(r.Context(), billing.UserID(actor), billing.SubjectID(application.ID))
	if err != nil {
		api.writeError(w, r, "payment_check", err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]string{"status": status, "applicationId": string(application.ID), "courseId": string(application.CourseID)})
}

func (api *AcademyAPI) applicationPaymentReturn(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	lookup, ok := api.paymentRecovery.(interface {
		EnrollmentSubjectForReference(context.Context, billing.UserID, string) (billing.SubjectID, error)
	})
	if !ok {
		api.writeError(w, r, "payment_return", billing.ErrPaymentProviderUnavailable)
		return
	}
	subject, err := lookup.EnrollmentSubjectForReference(r.Context(), billing.UserID(actor), r.URL.Query().Get("reference"))
	if errors.Is(err, billing.ErrPaymentNotFound) {
		WriteError(w, http.StatusNotFound, APIError{Code: "ACADEMY_NOT_FOUND", Message: "This checkout was not found for your account."})
		return
	}
	if err != nil {
		api.writeError(w, r, "payment_return", err)
		return
	}
	reader, ok := api.applications.(interface {
		GetApplication(context.Context, academy.UserID, academy.ApplicationID) (academy.Application, error)
	})
	if !ok {
		api.writeError(w, r, "payment_return", academy.ErrApplicationEnrollmentUnavailable)
		return
	}
	application, err := reader.GetApplication(r.Context(), actor, academy.ApplicationID(subject))
	if err != nil {
		api.writeError(w, r, "payment_return", err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]string{"applicationId": string(application.ID), "courseId": string(application.CourseID)})
}
