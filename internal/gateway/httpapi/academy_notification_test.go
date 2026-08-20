package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
)

func TestAcademyNotificationHTTPUsesCallerOwnershipAndClosedResponse(t *testing.T) {
	stub := &notificationAPIStub{page: academy.NotificationPage{Items: []academy.Notification{{ID: "91000000-0000-4000-8000-000000000001", SourceEventID: "92000000-0000-4000-8000-000000000002", RecipientUserID: academyAPIUserID, Category: academy.NotificationCategoryDiscussions, Kind: "discussion_mention", SubjectType: "discussion_thread", SubjectID: "93000000-0000-4000-8000-000000000003", CreatedAt: time.Date(2026, 8, 1, 11, 0, 0, 0, time.UTC), ExpiresAt: time.Date(2027, 1, 28, 11, 0, 0, 0, time.UTC)}}, Total: 1, Limit: 20}}
	api := newAcademyAPIForTest(t, &academyAPIStub{})
	if err := api.ConfigureNotifications(stub); err != nil {
		t.Fatalf("ConfigureNotifications() error = %v", err)
	}
	request := httptest.NewRequest(http.MethodGet, "/v1/academy/notifications?unreadOnly=true", nil)
	request = request.WithContext(gatewayauth.WithPrincipal(request.Context(), gatewayauth.Principal{UserID: string(academyAPIUserID), SessionID: sessionMiddlewareSessionID}))
	recorder := httptest.NewRecorder()
	api.listNotifications(recorder, request)
	if recorder.Code != http.StatusOK || stub.user != academyAPIUserID || !stub.unreadOnly || !strings.Contains(recorder.Body.String(), `"kind":"discussion_mention"`) || !strings.Contains(recorder.Body.String(), `"type":"discussion_thread"`) {
		t.Fatalf("notification response = %d %s stub=%+v", recorder.Code, recorder.Body.String(), stub)
	}
}

func TestAcademyNotificationPreferencesCannotChooseAnotherUser(t *testing.T) {
	stub := &notificationAPIStub{}
	api := newAcademyAPIForTest(t, &academyAPIStub{})
	if err := api.ConfigureNotifications(stub); err != nil {
		t.Fatalf("ConfigureNotifications() error = %v", err)
	}
	request := httptest.NewRequest(http.MethodPut, "/v1/academy/notification-preferences", strings.NewReader(`{"expectedVersion":0,"courseUpdates":{"inApp":true,"email":false},"coursework":{"inApp":true,"email":false},"discussions":{"inApp":false,"email":false}}`))
	request.Header.Set("Content-Type", "application/json")
	request = request.WithContext(gatewayauth.WithPrincipal(request.Context(), gatewayauth.Principal{UserID: string(academyAPIUserID), SessionID: sessionMiddlewareSessionID}))
	recorder := httptest.NewRecorder()
	api.replaceNotificationPreferences(recorder, request)
	if recorder.Code != http.StatusOK || stub.input.UserID != academyAPIUserID || stub.input.ExpectedVersion != 0 || stub.input.DiscussionsInApp {
		t.Fatalf("preference response = %d %s input=%+v", recorder.Code, recorder.Body.String(), stub.input)
	}
}

type notificationAPIStub struct {
	page       academy.NotificationPage
	user       academy.UserID
	unreadOnly bool
	input      academy.ReplaceNotificationPreferencesInput
}

func (stub *notificationAPIStub) List(_ context.Context, user academy.UserID, unread bool, _ int, _ int, _ time.Time) (academy.NotificationPage, error) {
	stub.user, stub.unreadOnly = user, unread
	return stub.page, nil
}
func (stub *notificationAPIStub) UnreadCount(context.Context, academy.UserID, time.Time) (int, error) {
	return 0, nil
}
func (stub *notificationAPIStub) MarkRead(context.Context, academy.UserID, academy.NotificationID, time.Time) (academy.Notification, error) {
	return academy.Notification{}, nil
}
func (stub *notificationAPIStub) MarkAllRead(context.Context, academy.UserID, time.Time) (int64, error) {
	return 0, nil
}
func (stub *notificationAPIStub) Preferences(_ context.Context, user academy.UserID, at time.Time) (academy.NotificationPreferences, error) {
	return academy.NotificationPreferences{UserID: user, CourseUpdatesInApp: true, CourseworkInApp: true, DiscussionsInApp: true, UpdatedAt: at}, nil
}
func (stub *notificationAPIStub) ReplacePreferences(_ context.Context, input academy.ReplaceNotificationPreferencesInput, at time.Time) (academy.NotificationPreferences, error) {
	stub.input = input
	return academy.NotificationPreferences{UserID: input.UserID, CourseUpdatesInApp: input.CourseUpdatesInApp, CourseUpdatesEmail: input.CourseUpdatesEmail, CourseworkInApp: input.CourseworkInApp, CourseworkEmail: input.CourseworkEmail, DiscussionsInApp: input.DiscussionsInApp, DiscussionsEmail: input.DiscussionsEmail, Version: 1, UpdatedAt: at}, nil
}
