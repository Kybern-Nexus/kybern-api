package httpapi

import (
	"net/http"
	"strconv"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
)

func (api *AcademyAPI) listNotifications(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	unreadOnly := false
	if raw := r.URL.Query().Get("unreadOnly"); raw != "" {
		var err error
		unreadOnly, err = strconv.ParseBool(raw)
		if err != nil {
			writeValidation(w)
			return
		}
	}
	page, err := api.notifications.List(r.Context(), actor, unreadOnly, limit, offset, api.clock().UTC())
	if err != nil {
		api.writeError(w, r, "list_notifications", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, notificationResponse(item))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func (api *AcademyAPI) unreadNotificationCount(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	count, err := api.notifications.UnreadCount(r.Context(), actor, api.clock().UTC())
	if err != nil {
		api.writeError(w, r, "count_unread_notifications", err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]any{"count": count})
}

func (api *AcademyAPI) markNotificationRead(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	value, err := api.notifications.MarkRead(r.Context(), actor, academy.NotificationID(r.PathValue("notificationID")), api.clock().UTC())
	if err != nil {
		api.writeError(w, r, "mark_notification_read", err)
		return
	}
	api.logMutation(r, "mark_notification_read", actor, "notification_id", value.ID)
	WriteSuccess(w, http.StatusOK, notificationResponse(value))
}

func (api *AcademyAPI) markAllNotificationsRead(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	count, err := api.notifications.MarkAllRead(r.Context(), actor, api.clock().UTC())
	if err != nil {
		api.writeError(w, r, "mark_all_notifications_read", err)
		return
	}
	api.logMutation(r, "mark_all_notifications_read", actor, "changed_count", count)
	WriteSuccess(w, http.StatusOK, map[string]any{"changedCount": count})
}

func (api *AcademyAPI) getNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	value, err := api.notifications.Preferences(r.Context(), actor, api.clock().UTC())
	if err != nil {
		api.writeError(w, r, "get_notification_preferences", err)
		return
	}
	WriteSuccess(w, http.StatusOK, notificationPreferencesResponse(value))
}

type replaceNotificationPreferencesRequest struct {
	ExpectedVersion int                        `json:"expectedVersion"`
	CourseUpdates   notificationChannelRequest `json:"courseUpdates"`
	Coursework      notificationChannelRequest `json:"coursework"`
	Discussions     notificationChannelRequest `json:"discussions"`
}
type notificationChannelRequest struct {
	InApp bool `json:"inApp"`
	Email bool `json:"email"`
}

func (api *AcademyAPI) replaceNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request replaceNotificationPreferencesRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	value, err := api.notifications.ReplacePreferences(r.Context(), academy.ReplaceNotificationPreferencesInput{UserID: actor, ExpectedVersion: request.ExpectedVersion, CourseUpdatesInApp: request.CourseUpdates.InApp, CourseUpdatesEmail: request.CourseUpdates.Email, CourseworkInApp: request.Coursework.InApp, CourseworkEmail: request.Coursework.Email, DiscussionsInApp: request.Discussions.InApp, DiscussionsEmail: request.Discussions.Email}, api.clock().UTC())
	if err != nil {
		api.writeError(w, r, "replace_notification_preferences", err)
		return
	}
	api.logMutation(r, "replace_notification_preferences", actor, "version", value.Version)
	WriteSuccess(w, http.StatusOK, notificationPreferencesResponse(value))
}

func notificationResponse(value academy.Notification) map[string]any {
	return map[string]any{"id": value.ID, "sourceEventId": value.SourceEventID, "actorUserId": value.ActorUserID, "category": value.Category, "kind": value.Kind, "courseId": value.CourseID, "subject": map[string]any{"type": value.SubjectType, "id": value.SubjectID}, "createdAt": value.CreatedAt, "readAt": value.ReadAt, "expiresAt": value.ExpiresAt}
}
func notificationPreferencesResponse(value academy.NotificationPreferences) map[string]any {
	return map[string]any{"courseUpdates": map[string]bool{"inApp": value.CourseUpdatesInApp, "email": value.CourseUpdatesEmail}, "coursework": map[string]bool{"inApp": value.CourseworkInApp, "email": value.CourseworkEmail}, "discussions": map[string]bool{"inApp": value.DiscussionsInApp, "email": value.DiscussionsEmail}, "version": value.Version, "updatedAt": value.UpdatedAt}
}
