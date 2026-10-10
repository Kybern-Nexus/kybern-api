package httpapi

import (
	"bytes"
	"context"
	"github.com/Kybern-Nexus/kybern-api/internal/admin"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

type adminInboxStub struct {
	user  string
	calls int
	err   error
}

func (s *adminInboxStub) List(_ context.Context, u, c string, b bool, l, o int, n time.Time) (admin.Page, error) {
	s.user = u
	s.calls++
	return admin.Page{Items: []admin.Notification{}, Limit: l, Offset: o}, s.err
}
func (s *adminInboxStub) Count(_ context.Context, u string, n time.Time) (int, error) {
	s.user = u
	s.calls++
	return 3, s.err
}
func (s *adminInboxStub) MarkRead(_ context.Context, u, id string, n time.Time) (admin.Notification, error) {
	s.user = u
	s.calls++
	return admin.Notification{ID: id}, s.err
}
func (s *adminInboxStub) MarkAllRead(_ context.Context, u string, n time.Time) (int64, error) {
	s.user = u
	s.calls++
	return 2, s.err
}
func TestAdminNotificationHTTPAuthorizationAndCallerScope(t *testing.T) {
	stub := &adminInboxStub{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := newTestSessionMiddleware(t, &bytes.Buffer{}, &sessionVerifierStub{principal: gatewayauth.Principal{UserID: string(workforceHTTPActorID), SessionID: sessionMiddlewareSessionID}})
	api, err := NewAdminNotificationsAPI(logger, sessions, stub)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err = api.Register(mux); err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}
	for _, path := range []string{"/v1/admin/notifications", "/v1/admin/notifications/unread-count"} {
		res := serveContentRequest(mux, "GET", path, "", nil, "")
		if res.Code != 401 {
			t.Fatalf("anonymous: %d %s", res.Code, res.Body.String())
		}
	}
	res := serveContentRequest(mux, "GET", "/v1/admin/notifications?recipientUserId=other&limit=10&offset=0", "", cookie, "")
	if res.Code != 200 || stub.user != string(workforceHTTPActorID) || res.Header().Get("Cache-Control") != "no-store" || !strings.Contains(res.Body.String(), `"data":[]`) {
		t.Fatalf("caller list: %d %s", res.Code, res.Body.String())
	}
	for _, path := range []string{"/v1/admin/notifications/read-all", "/v1/admin/notifications/91000000-0000-4000-8000-000000000001/read"} {
		calls := stub.calls
		res = serveContentRequest(mux, "POST", path, "", cookie, "")
		if res.Code != 403 || calls != stub.calls {
			t.Fatalf("CSRF: %d %s", res.Code, res.Body.String())
		}
		res = serveContentRequest(mux, "POST", path, "", cookie, testCSRFSecret)
		if res.Code != 200 || stub.user != string(workforceHTTPActorID) {
			t.Fatalf("read: %d %s", res.Code, res.Body.String())
		}
	}
	stub.err = admin.ErrForbidden
	res = serveContentRequest(mux, "GET", "/v1/admin/notifications", "", cookie, "")
	if res.Code != 403 || !strings.Contains(res.Body.String(), "ADMIN_FORBIDDEN") {
		t.Fatalf("domain denial: %d %s", res.Code, res.Body.String())
	}
	calls := stub.calls
	res = serveContentRequest(mux, "GET", "/v1/admin/notifications?unreadOnly=broken", "", cookie, "")
	if res.Code != 400 || stub.calls != calls {
		t.Fatalf("validation: %d", res.Code)
	}
}
