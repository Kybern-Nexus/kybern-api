package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/admin"
)

type AdminNotificationUseCases interface {
	List(context.Context, string, string, bool, int, int, time.Time) (admin.Page, error)
	Count(context.Context, string, time.Time) (int, error)
	MarkRead(context.Context, string, string, time.Time) (admin.Notification, error)
	MarkAllRead(context.Context, string, time.Time) (int64, error)
}

type AdminNotificationsAPI struct {
	logger   *slog.Logger
	sessions *SessionMiddleware
	service  AdminNotificationUseCases
}

func NewAdminNotificationsAPI(logger *slog.Logger, sessions *SessionMiddleware, service AdminNotificationUseCases) (*AdminNotificationsAPI, error) {
	if logger == nil || sessions == nil || service == nil {
		return nil, admin.ErrInvalid
	}
	return &AdminNotificationsAPI{logger, sessions, service}, nil
}
func (api *AdminNotificationsAPI) Register(mux *http.ServeMux) error {
	if api == nil || mux == nil {
		return admin.ErrInvalid
	}
	for pattern, handler := range map[string]http.HandlerFunc{"GET /v1/admin/notifications": api.list, "GET /v1/admin/notifications/unread-count": api.count, "POST /v1/admin/notifications/{notificationID}/read": api.read, "POST /v1/admin/notifications/read-all": api.readAll} {
		var secured http.Handler = api.sessions.Require(handler)
		if pattern[:4] == "POST" {
			secured = api.sessions.RequireMutation(handler)
		}
		mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			secured.ServeHTTP(w, r)
		}))
	}
	return nil
}
func (api *AdminNotificationsAPI) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, admin.ErrForbidden):
		WriteError(w, http.StatusForbidden, APIError{Code: "ADMIN_FORBIDDEN", Message: "You are not permitted to read this admin inbox."})
	case errors.Is(err, admin.ErrNotFound):
		WriteError(w, http.StatusNotFound, APIError{Code: "ADMIN_NOTIFICATION_NOT_FOUND", Message: "This notification is no longer available."})
	case errors.Is(err, admin.ErrInvalid):
		writeValidation(w)
	default:
		api.logger.ErrorContext(r.Context(), "admin notification operation failed", "error", err)
		WriteError(w, http.StatusInternalServerError, APIError{Code: "ADMIN_NOTIFICATION_UNAVAILABLE", Message: "Notifications could not be loaded. Please try again."})
	}
}
func (api *AdminNotificationsAPI) list(w http.ResponseWriter, r *http.Request) {
	user, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	unread := false
	if raw := r.URL.Query().Get("unreadOnly"); raw != "" {
		var err error
		unread, err = strconv.ParseBool(raw)
		if err != nil {
			writeValidation(w)
			return
		}
	}
	p, err := api.service.List(r.Context(), string(user), r.URL.Query().Get("category"), unread, limit, offset, time.Now().UTC())
	if err != nil {
		api.fail(w, r, err)
		return
	}
	WriteSuccessWithMeta(w, http.StatusOK, p.Items, pageMeta(p.Total, p.Limit, p.Offset))
}
func (api *AdminNotificationsAPI) count(w http.ResponseWriter, r *http.Request) {
	user, ok := principalUser(w, r)
	if !ok {
		return
	}
	n, err := api.service.Count(r.Context(), string(user), time.Now().UTC())
	if err != nil {
		api.fail(w, r, err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]int{"count": n})
}
func (api *AdminNotificationsAPI) read(w http.ResponseWriter, r *http.Request) {
	user, ok := principalUser(w, r)
	if !ok {
		return
	}
	n, err := api.service.MarkRead(r.Context(), string(user), r.PathValue("notificationID"), time.Now().UTC())
	if err != nil {
		api.fail(w, r, err)
		return
	}
	WriteSuccess(w, http.StatusOK, n)
}
func (api *AdminNotificationsAPI) readAll(w http.ResponseWriter, r *http.Request) {
	user, ok := principalUser(w, r)
	if !ok {
		return
	}
	n, err := api.service.MarkAllRead(r.Context(), string(user), time.Now().UTC())
	if err != nil {
		api.fail(w, r, err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]int64{"changedCount": n})
}
