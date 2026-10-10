package httpapi

import (
	"context"
	"net/http"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
)

type CertificateUseCases interface {
	Mine(context.Context, academy.UserID, academy.EnrollmentID) (academy.Certificate, error)
	Verify(context.Context, string) (academy.Certificate, error)
}

func (api *AcademyAPI) ConfigureCertificates(service CertificateUseCases) error {
	if api == nil || service == nil {
		return ErrInvalidAcademyAPI
	}
	api.certificates = service
	return nil
}

func (api *AcademyAPI) getMyCertificate(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	value, err := api.certificates.Mine(r.Context(), actor, academy.EnrollmentID(r.PathValue("enrollmentID")))
	if err != nil {
		api.writeError(w, r, "get_certificate", err)
		return
	}
	WriteSuccess(w, http.StatusOK, value)
}

func (api *AcademyAPI) downloadCertificate(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	value, err := api.certificates.Mine(r.Context(), actor, academy.EnrollmentID(r.PathValue("enrollmentID")))
	if err != nil {
		api.writeError(w, r, "download_certificate", err)
		return
	}
	data, err := academy.CertificatePDF(value)
	if err != nil {
		api.writeError(w, r, "render_certificate", err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="kybern-certificate-`+value.ID+`.pdf"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (api *AcademyAPI) verifyCertificate(w http.ResponseWriter, r *http.Request) {
	value, err := api.certificates.Verify(r.Context(), r.PathValue("certificateID"))
	if err != nil {
		api.writeError(w, r, "verify_certificate", err)
		return
	}
	WriteSuccess(w, http.StatusOK, value)
}
