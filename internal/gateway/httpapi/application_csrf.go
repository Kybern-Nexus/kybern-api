package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
)

func (api *AcademyAPI) ConfigureBrowserCSRFRecovery(reader interface {
	BrowserCSRF(context.Context, string) (identity.CSRFSecret, error)
}) {
	api.browserCSRFFetcher = reader
}
func (api *AcademyAPI) recoverApplicationCSRF(w http.ResponseWriter, r *http.Request) {
	if err := api.policy.ValidateTokenRecoveryOrigin(r); err != nil {
		WriteError(w, http.StatusForbidden, APIError{Code: "ORIGIN_DENIED", Message: "The browser origin is not trusted."})
		return
	}
	audience := r.URL.Query().Get("audience")
	if audience != "" && audience != "auto" && audience != "applicant" {
		writeValidation(w)
		return
	}
	if audience != "applicant" {
		raw, err := api.policy.ReadSessionSecret(r)
		if err == nil {
			if api.browserCSRFFetcher == nil {
				api.writeError(w, r, "application_csrf", identity.ErrAuthenticationUnavailable)
				return
			}
			token, err := api.browserCSRFFetcher.BrowserCSRF(r.Context(), raw)
			if err != nil {
				api.writeError(w, r, "application_csrf", err)
				return
			}
			WriteSuccess(w, http.StatusOK, map[string]string{"csrfToken": token.Encoded()})
			return
		}
		if !errors.Is(err, ErrMissingSessionCookie) {
			WriteError(w, http.StatusUnauthorized, APIError{Code: ErrorCodeAuthenticationRequired, Message: "Authentication is required."})
			return
		}
	}
	raw, err := api.policy.ReadApplicantSessionSecret(r)
	if err != nil {
		WriteError(w, http.StatusUnauthorized, APIError{Code: ErrorCodeAuthenticationRequired, Message: "Authentication is required."})
		return
	}
	reader, ok := api.access.(interface {
		BrowserCSRF(context.Context, string) (string, error)
	})
	if !ok {
		api.writeError(w, r, "application_csrf", identity.ErrAuthenticationUnavailable)
		return
	}
	token, err := reader.BrowserCSRF(r.Context(), raw)
	if err != nil {
		WriteError(w, http.StatusUnauthorized, APIError{Code: ErrorCodeAuthenticationRequired, Message: "Authentication is required."})
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]string{"csrfToken": token})
}
