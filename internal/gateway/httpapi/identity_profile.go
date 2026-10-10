package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
)

type AccountProfileUseCases interface {
	Get(context.Context, identity.UserID) (identity.AccountProfile, error)
	Replace(context.Context, identity.UserID, identity.ReplaceAccountProfileInput) (identity.AccountProfile, error)
}

func (api *IdentityAPI) ConfigureAccountProfiles(service AccountProfileUseCases) error {
	if service == nil {
		return ErrInvalidIdentityAPI
	}
	api.profiles = service
	return nil
}
func (api *IdentityAPI) accountProfileError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, identity.ErrProfileConflict):
		WriteError(w, 409, APIError{Code: "IDENTITY_PROFILE_CONFLICT", Message: "Your profile changed in another session. Reload it before saving again."})
	case errors.Is(err, identity.ErrProfileForbidden):
		WriteError(w, 403, APIError{Code: "IDENTITY_PROFILE_FORBIDDEN", Message: "Your account cannot edit a profile at this time."})
	case errors.Is(err, identity.ErrInvalidModel):
		api.writeError(w, r, "account_profile", err)
	default:
		// Driver errors may include row details. Keep names out of logs.
		api.writeUnavailable(w, r, "account_profile", identity.ErrRepositoryUnavailable)
	}
}
func (api *IdentityAPI) getAccountProfile(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	p, err := api.profiles.Get(r.Context(), identity.UserID(actor))
	if err != nil {
		api.accountProfileError(w, r, err)
		return
	}
	WriteSuccess(w, 200, p)
}
func (api *IdentityAPI) replaceAccountProfile(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request struct {
		FirstName       string `json:"firstName"`
		LastName        string `json:"lastName"`
		DisplayName     string `json:"displayName"`
		ExpectedVersion *int   `json:"expectedVersion"`
	}
	if !decodeIdentityJSON(w, r, &request) {
		return
	}
	if request.ExpectedVersion == nil {
		writeValidation(w)
		return
	}
	input := identity.ReplaceAccountProfileInput{FirstName: request.FirstName, LastName: request.LastName, DisplayName: request.DisplayName, ExpectedVersion: *request.ExpectedVersion}
	p, err := api.profiles.Replace(r.Context(), identity.UserID(actor), input)
	if err != nil {
		api.accountProfileError(w, r, err)
		return
	}
	WriteSuccess(w, 200, p)
}
