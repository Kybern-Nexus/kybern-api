package httpapi

import (
	"bytes"
	"context"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

type profileAPIStub struct {
	user  identity.UserID
	input identity.ReplaceAccountProfileInput
	calls int
	err   error
}

func (s *profileAPIStub) Get(_ context.Context, user identity.UserID) (identity.AccountProfile, error) {
	s.user = user
	s.calls++
	return identity.AccountProfile{DisplayName: "Tomi", Version: 1}, s.err
}
func (s *profileAPIStub) Replace(_ context.Context, user identity.UserID, input identity.ReplaceAccountProfileInput) (identity.AccountProfile, error) {
	s.user = user
	s.input = input
	s.calls++
	return identity.AccountProfile{FirstName: input.FirstName, LastName: input.LastName, DisplayName: input.DisplayName, Version: 2}, s.err
}
func TestAccountProfileHTTPCallerScopeAndCSRF(t *testing.T) {
	policy, err := testBrowserPolicy()
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	verifier := &sessionVerifierStub{principal: gatewayauth.Principal{UserID: sessionMiddlewareUserID, SessionID: sessionMiddlewareSessionID}}
	sessions, _ := NewSessionMiddleware(logger, policy, verifier)
	api, err := NewIdentityAPI(logger, policy, sessions, &authenticationUseCasesStub{}, &invitationUseCasesStub{}, &recoveryUseCasesStub{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	stub := &profileAPIStub{}
	api.ConfigureAccountProfiles(stub)
	mux := http.NewServeMux()
	api.Register(mux)
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}
	res := serveContentRequest(mux, "GET", "/v1/auth/profile", "", nil, "")
	if res.Code != 401 || stub.calls != 0 {
		t.Fatalf("anonymous: %d", res.Code)
	}
	res = serveContentRequest(mux, "GET", "/v1/auth/profile?userId=other", "", cookie, "")
	if res.Code != 200 || string(stub.user) != sessionMiddlewareUserID || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("owner: %d %s", res.Code, res.Body.String())
	}
	body := `{"firstName":"Tomi","lastName":"Adeyemi","displayName":"Tomi","expectedVersion":1}`
	calls := stub.calls
	res = serveContentRequest(mux, "PUT", "/v1/auth/profile", body, cookie, "")
	if res.Code != 403 || stub.calls != calls {
		t.Fatalf("CSRF: %d", res.Code)
	}
	res = serveContentRequest(mux, "PUT", "/v1/auth/profile", body, cookie, testCSRFSecret)
	if res.Code != 200 || string(stub.user) != sessionMiddlewareUserID || stub.input.ExpectedVersion != 1 {
		t.Fatalf("save: %d %s", res.Code, res.Body.String())
	}
	for _, invalid := range []string{`{"firstName":"Tomi","lastName":"Adeyemi","displayName":"Tomi"}`, `{"firstName":"Tomi","lastName":"Adeyemi","displayName":"Tomi","expectedVersion":1,"userId":"other"}`, `{"firstName":"Tomi","lastName":"Adeyemi","displayName":"Tomi","expectedVersion":1,"email":"changed@example.com"}`} {
		calls = stub.calls
		res = serveContentRequest(mux, "PUT", "/v1/auth/profile", invalid, cookie, testCSRFSecret)
		if res.Code != 400 || stub.calls != calls {
			t.Fatalf("strict contract: %d %s", res.Code, res.Body.String())
		}
	}
	stub.err = identity.ErrProfileConflict
	res = serveContentRequest(mux, "PUT", "/v1/auth/profile", body, cookie, testCSRFSecret)
	if res.Code != 409 || !strings.Contains(res.Body.String(), "IDENTITY_PROFILE_CONFLICT") {
		t.Fatalf("conflict: %d %s", res.Code, res.Body.String())
	}
	stub.err = identity.ErrProfileForbidden
	res = serveContentRequest(mux, "GET", "/v1/auth/profile", "", cookie, "")
	if res.Code != 403 {
		t.Fatalf("denied: %d", res.Code)
	}
}
