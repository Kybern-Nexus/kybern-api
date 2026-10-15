package httpapi

import (
	"context"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/workspaceaccess"
	"net/http"
)

type WorkspaceAccessReader interface {
	Get(context.Context, identity.UserID) (workspaceaccess.Access, error)
}

func (api *IdentityAPI) ConfigureWorkspaceAccess(reader WorkspaceAccessReader) {
	api.workspaces = reader
}
func (api *IdentityAPI) getWorkspaceAccess(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	access, err := api.workspaces.Get(r.Context(), identity.UserID(actor))
	if err != nil {
		api.writeUnavailable(w, r, "workspace_access", err)
		return
	}
	WriteSuccess(w, http.StatusOK, access)
}
func (api *IdentityAPI) recoverBrowserCSRF(w http.ResponseWriter, r *http.Request) {
	if err := api.policy.ValidateTokenRecoveryOrigin(r); err != nil {
		WriteError(w, http.StatusForbidden, APIError{Code: "ORIGIN_DENIED", Message: "The browser origin is not trusted."})
		return
	}
	reader, ok := api.auth.(interface {
		BrowserCSRF(context.Context, string) (identity.CSRFSecret, error)
	})
	if !ok {
		api.writeUnavailable(w, r, "csrf_recovery", identity.ErrAuthenticationUnavailable)
		return
	}
	raw, err := api.policy.ReadSessionSecret(r)
	if err != nil {
		api.writeError(w, r, "csrf_recovery", identity.ErrInvalidSession)
		return
	}
	token, err := reader.BrowserCSRF(r.Context(), raw)
	if err != nil {
		api.writeError(w, r, "csrf_recovery", err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]string{"csrfToken": token.Encoded()})
}
