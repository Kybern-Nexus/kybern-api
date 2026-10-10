package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/identitynotification"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/workforceaccess"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification/resend"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	workforceHTTPAdminUserID   identity.UserID           = "d3100000-0000-4000-8000-000000000001"
	workforceHTTPAdminMemberID workforce.MemberID        = "d3100000-0000-4000-8000-000000000002"
	workforceHTTPAdminRoleID   identity.RoleID           = "d3100000-0000-4000-8000-000000000003"
	workforceHTTPAssignmentID  identity.RoleAssignmentID = "d3100000-0000-4000-8000-000000000004"
	workforceHTTPProductRoleID identity.RoleID           = "d3100000-0000-4000-8000-000000000005"
	workforceHTTPProductPermID identity.PermissionID     = "d3100000-0000-4000-8000-000000000006"
)

func TestWorkforceHTTPAgainstPostgreSQL(t *testing.T) {
	database := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := database.OpenPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	setupWorkforceHTTPAdministrator(t, ctx, pool)
	setupWorkforceHTTPProduct(t, ctx, pool)

	service, err := workforceaccess.NewPostgreSQLService(pool)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := testBrowserPolicy()
	if err != nil {
		t.Fatal(err)
	}
	verifier := &sessionVerifierStub{principal: gatewayauth.Principal{
		UserID: string(workforceHTTPAdminUserID), SessionID: sessionMiddlewareSessionID,
	}}
	sessions, err := NewSessionMiddleware(slog.Default(), policy, verifier)
	if err != nil {
		t.Fatal(err)
	}
	var providerCalls atomic.Int32
	var providerFail atomic.Bool
	providerFail.Store(true)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls.Add(1)
		var payload struct {
			Text string
			To   []string
		}
		if r.URL.Path != "/emails" || r.Header.Get("Authorization") != "Bearer re_workforce_synthetic" || json.NewDecoder(r.Body).Decode(&payload) != nil {
			t.Error("invalid staff provider handoff")
		}
		found := false
		for _, line := range strings.Split(payload.Text, "\n") {
			if !strings.HasPrefix(line, "https://") {
				continue
			}
			u, err := url.Parse(line)
			if err != nil || u.Host != "admin.example.test" || u.Path != "/accept-staff-invitation" || u.RawQuery != "" {
				t.Error("staff invitation routed incorrectly")
				continue
			}
			values, _ := url.ParseQuery(u.Fragment)
			found = values.Get("token") != ""
		}
		if !found || len(payload.To) != 1 {
			t.Error("missing staff acceptance action")
		}
		if providerFail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "private-provider-error")
			return
		}
		_, _ = io.WriteString(w, `{"id":"74000000-0000-4000-8000-000000000001"}`)
	}))
	defer provider.Close()
	endpoint, _ := url.Parse(provider.URL)
	sender, err := resend.New(resend.Config{APIKey: "re_workforce_synthetic", From: "Kybern <security@example.test>", ActionBaseURL: "https://academy.example.test", AdminActionBaseURL: "https://admin.example.test", AcademyActionBaseURL: "https://academy.example.test"}, &http.Client{Transport: identityResendTestTransport{endpoint}})
	if err != nil {
		t.Fatal(err)
	}
	notificationDelivery, err := identitynotification.New(sender)
	if err != nil {
		t.Fatal(err)
	}
	delivery := &capturingWorkforceDelivery{forward: notificationDelivery}
	api, err := NewWorkforceAPI(slog.New(slog.NewTextHandler(io.Discard, nil)), sessions, service, delivery, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(0, slog.Default(), WithBrowserPolicy(policy), WithWorkforceAPI(api))
	handler := server.httpServer.Handler
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}

	assertWorkforceCORS(t, handler)
	failed := serveWorkforceRequest(handler, http.MethodPost, "/v1/admin/workforce/invitations", `{"email":"workforce-http-engineer@example.com","relationship":"contractor"}`, cookie, true)
	if failed.Code != http.StatusServiceUnavailable || strings.Contains(failed.Body.String(), "private-provider-error") || strings.Contains(failed.Body.String(), delivery.created.Token.Encoded()) {
		t.Fatal("failed staff delivery did not fail safely")
	}
	providerFail.Store(false)
	memberID := inviteAndAcceptWorkforceHTTPMember(t, handler, cookie, delivery)
	if providerCalls.Load() != 2 {
		t.Fatalf("staff provider sends = %d, want 2", providerCalls.Load())
	}
	assertWorkforceHTTPReadsAndAuthorization(t, ctx, pool, handler, cookie, verifier, memberID)
	assertWorkforceHTTPArmLifecycle(t, handler, cookie, memberID)
	assertWorkforceHTTPAccessAndMemberLifecycle(t, handler, cookie, memberID)
}

func setupWorkforceHTTPAdministrator(t *testing.T, ctx context.Context, pool identity.SessionDatabase) {
	t.Helper()
	now := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	users := identity.NewUserRepository(pool)
	user, err := identity.NewUser(workforceHTTPAdminUserID, "workforce-http-admin@example.com", now)
	if err != nil {
		t.Fatal(err)
	}
	user, err = users.Create(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	activeAt := now.Add(time.Minute)
	user.Status = identity.UserStatusActive
	user.StatusChangedAt, user.EmailVerifiedAt, user.UpdatedAt = activeAt, &activeAt, activeAt
	if _, err := users.Update(ctx, user, now); err != nil {
		t.Fatal(err)
	}

	store := workforce.NewPostgreSQLStore(pool)
	member, err := workforce.NewMember(workforceHTTPAdminMemberID, workforce.UserID(user.ID), workforce.RelationshipEmployee, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateMember(ctx, member, workforce.UserID(user.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TransitionMember(ctx, member.ID, member.Version, workforce.MemberStatusActive, activeAt, workforce.UserID(user.ID)); err != nil {
		t.Fatal(err)
	}

	authorization := identity.NewAuthorizationRepository(pool)
	role, err := authorization.CreateRole(ctx, identity.Role{
		ID: workforceHTTPAdminRoleID, Key: "workforce.http_administrator", Name: "Workforce HTTP administrator",
		Description: "Exercises the Workforce administration HTTP contract.", CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		identity.PermissionInviteWorkforceMember,
		identity.PermissionManageStaffApplicationAccess,
		workforceaccess.PermissionReadMembers,
		workforceaccess.PermissionManageMembers,
		workforceaccess.PermissionManageArmMemberships,
	} {
		permission, err := authorization.FindPermissionByKey(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := authorization.GrantPermission(ctx, identity.RolePermission{
			RoleID: role.ID, PermissionID: permission.ID, GrantedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := authorization.AssignRole(ctx, identity.RoleAssignment{
		ID: workforceHTTPAssignmentID, UserID: user.ID, RoleID: role.ID, GrantedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
}

func setupWorkforceHTTPProduct(t *testing.T, ctx context.Context, pool identity.SessionDatabase) {
	t.Helper()
	now := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := identity.NewAuthorizationRepository(pool)
	role, err := authorization.CreateRole(ctx, identity.Role{
		ID: workforceHTTPProductRoleID, Key: "ops.dashboard.operator", Name: "Operations dashboard operator",
		Description: "Uses a generic internal operations dashboard.", CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	permission, err := authorization.CreatePermission(ctx, identity.Permission{
		ID: workforceHTTPProductPermID, Key: "ops.dashboard.access", Name: "Access operations dashboard",
		Description: "Enters a generic internal operations dashboard.", CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authorization.GrantPermission(ctx, identity.RolePermission{
		RoleID: role.ID, PermissionID: permission.ID, GrantedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
}

func assertWorkforceCORS(t *testing.T, handler http.Handler) {
	t.Helper()
	request := httptest.NewRequest(http.MethodOptions, "/v1/admin/workforce/members", nil)
	request.Header.Set("Origin", "http://localhost:3000")
	request.Header.Set("Access-Control-Request-Method", http.MethodGet)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent || recorder.Header().Get("Access-Control-Allow-Origin") != "http://localhost:3000" {
		t.Fatalf("Workforce CORS preflight = %d headers=%v body=%s", recorder.Code, recorder.Header(), recorder.Body.String())
	}
}

func inviteAndAcceptWorkforceHTTPMember(
	t *testing.T,
	handler http.Handler,
	cookie *http.Cookie,
	delivery *capturingWorkforceDelivery,
) workforce.MemberID {
	t.Helper()
	issued := serveWorkforceRequest(handler, http.MethodPost, "/v1/admin/workforce/invitations", `{"email":"workforce-http-engineer@example.com","relationship":"contractor"}`, cookie, true)
	if issued.Code != http.StatusCreated || delivery.created.Token.Encoded() == "" || strings.Contains(issued.Body.String(), "workforce-http-engineer@example.com") {
		t.Fatalf("issue Workforce invitation = %d %s delivery=%+v", issued.Code, issued.Body.String(), delivery.created)
	}
	memberID := workforce.MemberID(workforceJSONPathString(t, issued.Body.Bytes(), "data", "member", "id"))
	body, err := json.Marshal(map[string]string{
		"token": delivery.created.Token.Encoded(), "password": "violet-harbor-compass-82",
	})
	if err != nil {
		t.Fatal(err)
	}
	accepted := serveWorkforceRequest(handler, http.MethodPost, "/v1/workforce/invitations/accept", string(body), nil, false)
	if accepted.Code != http.StatusOK || !strings.Contains(accepted.Body.String(), `"status":"active"`) ||
		!strings.Contains(accepted.Body.String(), `"mustChangePassword":true`) {
		t.Fatalf("accept Workforce invitation = %d %s", accepted.Code, accepted.Body.String())
	}
	return memberID
}

func assertWorkforceHTTPReadsAndAuthorization(
	t *testing.T,
	ctx context.Context,
	pool identity.SessionDatabase,
	handler http.Handler,
	cookie *http.Cookie,
	verifier *sessionVerifierStub,
	memberID workforce.MemberID,
) {
	t.Helper()
	list := serveWorkforceRequest(handler, http.MethodGet, "/v1/admin/workforce/members?status=active&limit=1&offset=0", "", cookie, false)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"limit":1`) || strings.Contains(strings.ToLower(list.Body.String()), "credential") {
		t.Fatalf("list Workforce members = %d %s", list.Code, list.Body.String())
	}
	detail := serveWorkforceRequest(handler, http.MethodGet, "/v1/admin/workforce/members/"+string(memberID), "", cookie, false)
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), `"identityUserId"`) || strings.Contains(strings.ToLower(detail.Body.String()), "email") {
		t.Fatalf("Workforce member detail = %d %s", detail.Code, detail.Body.String())
	}
	invalid := serveWorkforceRequest(handler, http.MethodGet, "/v1/admin/workforce/members?status=unknown", "", cookie, false)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid Workforce filters = %d %s", invalid.Code, invalid.Body.String())
	}

	identityUserID := workforceJSONPathString(t, detail.Body.Bytes(), "data", "identityUserId")
	verifier.principal.UserID = identityUserID
	forbidden := serveWorkforceRequest(handler, http.MethodGet, "/v1/admin/workforce/members", "", cookie, false)
	verifier.principal.UserID = string(workforceHTTPAdminUserID)
	if forbidden.Code != http.StatusForbidden || !strings.Contains(forbidden.Body.String(), "WORKFORCE_FORBIDDEN") {
		t.Fatalf("unauthorized Workforce read = %d %s", forbidden.Code, forbidden.Body.String())
	}

	lifecycle, err := workforce.NewPostgreSQLService(pool)
	if err != nil {
		t.Fatal(err)
	}
	suspended, err := lifecycle.Suspend(ctx, workforce.ChangeMemberStatusInput{
		MemberID: workforceHTTPAdminMemberID, ExpectedVersion: 2,
		ActorID: workforce.UserID(workforceHTTPAdminUserID),
	})
	if err != nil {
		t.Fatalf("suspend permission-bearing administrator: %v", err)
	}
	inactive := serveWorkforceRequest(handler, http.MethodGet, "/v1/admin/workforce/members", "", cookie, false)
	if inactive.Code != http.StatusForbidden || !strings.Contains(inactive.Body.String(), "WORKFORCE_FORBIDDEN") {
		t.Fatalf("inactive permission-bearing Workforce actor = %d %s", inactive.Code, inactive.Body.String())
	}
	if _, err := lifecycle.Reactivate(ctx, workforce.ChangeMemberStatusInput{
		MemberID: workforceHTTPAdminMemberID, ExpectedVersion: suspended.Member.Version,
		ActorID: workforce.UserID(workforceHTTPAdminUserID),
	}); err != nil {
		t.Fatalf("restore Workforce administrator: %v", err)
	}
}

func assertWorkforceHTTPArmLifecycle(t *testing.T, handler http.Handler, cookie *http.Cookie, memberID workforce.MemberID) {
	t.Helper()
	starts := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	ends := starts.Add(30 * 24 * time.Hour)
	body := fmt.Sprintf(`{"arm":"consulting","startsAt":%q,"scheduledEndsAt":%q}`, starts.Format(time.RFC3339), ends.Format(time.RFC3339))
	assigned := serveWorkforceRequest(handler, http.MethodPost, "/v1/admin/workforce/members/"+string(memberID)+"/arm-memberships", body, cookie, true)
	if assigned.Code != http.StatusCreated || !strings.Contains(assigned.Body.String(), `"arm":"consulting"`) {
		t.Fatalf("assign Workforce arm = %d %s", assigned.Code, assigned.Body.String())
	}
	membershipID := workforceJSONPathString(t, assigned.Body.Bytes(), "data", "armMembership", "id")
	academyBody := fmt.Sprintf(`{"arm":"academy","startsAt":%q,"scheduledEndsAt":%q}`, starts.Format(time.RFC3339), ends.Format(time.RFC3339))
	academy := serveWorkforceRequest(handler, http.MethodPost, "/v1/admin/workforce/members/"+string(memberID)+"/arm-memberships", academyBody, cookie, true)
	if academy.Code != http.StatusCreated || !strings.Contains(academy.Body.String(), `"arm":"academy"`) {
		t.Fatalf("assign simultaneous Academy arm = %d %s", academy.Code, academy.Body.String())
	}
	academyMembershipID := workforceJSONPathString(t, academy.Body.Bytes(), "data", "armMembership", "id")
	listed := serveWorkforceRequest(handler, http.MethodGet, "/v1/admin/workforce/members/"+string(memberID)+"/arm-memberships", "", cookie, false)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), membershipID) ||
		!strings.Contains(listed.Body.String(), academyMembershipID) {
		t.Fatalf("list Workforce arms = %d %s", listed.Code, listed.Body.String())
	}
	overlapBody := fmt.Sprintf(`{"arm":"consulting","startsAt":%q,"scheduledEndsAt":%q}`, starts.Add(time.Hour).Format(time.RFC3339), ends.Format(time.RFC3339))
	overlap := serveWorkforceRequest(handler, http.MethodPost, "/v1/admin/workforce/members/"+string(memberID)+"/arm-memberships", overlapBody, cookie, true)
	if overlap.Code != http.StatusConflict || !strings.Contains(overlap.Body.String(), "WORKFORCE_CONFLICT") {
		t.Fatalf("overlapping Workforce arm = %d %s", overlap.Code, overlap.Body.String())
	}
	ended := serveWorkforceRequest(handler, http.MethodPost, "/v1/admin/workforce/arm-memberships/"+membershipID+"/end", `{"expectedVersion":1}`, cookie, true)
	if ended.Code != http.StatusOK || !strings.Contains(ended.Body.String(), `"status":"ended"`) {
		t.Fatalf("end Workforce arm = %d %s", ended.Code, ended.Body.String())
	}
}

func assertWorkforceHTTPAccessAndMemberLifecycle(t *testing.T, handler http.Handler, cookie *http.Cookie, memberID workforce.MemberID) {
	t.Helper()
	grant := serveWorkforceRequest(handler, http.MethodPost, "/v1/admin/workforce/members/"+string(memberID)+"/application-access-grants", `{"roleKey":"ops.dashboard.operator","permissionKey":"ops.dashboard.access"}`, cookie, true)
	if grant.Code != http.StatusCreated || !strings.Contains(grant.Body.String(), `"permissionKey":"ops.dashboard.access"`) {
		t.Fatalf("grant Workforce application access = %d %s", grant.Code, grant.Body.String())
	}
	listed := serveWorkforceRequest(handler, http.MethodGet, "/v1/admin/workforce/members/"+string(memberID)+"/application-access-grants?status=active&limit=20", "", cookie, false)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"roleKey":"ops.dashboard.operator"`) || strings.Contains(listed.Body.String(), "cmp.") {
		t.Fatalf("list Workforce application access = %d %s", listed.Code, listed.Body.String())
	}
	suspended := serveWorkforceRequest(handler, http.MethodPost, "/v1/admin/workforce/members/"+string(memberID)+"/suspend", `{"expectedVersion":2}`, cookie, true)
	if suspended.Code != http.StatusOK || !strings.Contains(suspended.Body.String(), `"status":"suspended"`) {
		t.Fatalf("suspend Workforce member = %d %s", suspended.Code, suspended.Body.String())
	}
	reactivated := serveWorkforceRequest(handler, http.MethodPost, "/v1/admin/workforce/members/"+string(memberID)+"/reactivate", `{"expectedVersion":3}`, cookie, true)
	if reactivated.Code != http.StatusOK || !strings.Contains(reactivated.Body.String(), `"status":"active"`) {
		t.Fatalf("reactivate Workforce member = %d %s", reactivated.Code, reactivated.Body.String())
	}
	offboarded := serveWorkforceRequest(handler, http.MethodPost, "/v1/admin/workforce/members/"+string(memberID)+"/offboard", `{"expectedVersion":4}`, cookie, true)
	if offboarded.Code != http.StatusOK || !strings.Contains(offboarded.Body.String(), `"status":"ended"`) {
		t.Fatalf("offboard Workforce member = %d %s", offboarded.Code, offboarded.Body.String())
	}
	invalid := serveWorkforceRequest(handler, http.MethodPost, "/v1/admin/workforce/members/"+string(memberID)+"/reactivate", `{"expectedVersion":5}`, cookie, true)
	if invalid.Code != http.StatusConflict || !strings.Contains(invalid.Body.String(), "WORKFORCE_INVALID_TRANSITION") {
		t.Fatalf("invalid Workforce transition = %d %s", invalid.Code, invalid.Body.String())
	}
}

func serveWorkforceRequest(handler http.Handler, method, path, body string, cookie *http.Cookie, mutation bool) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	if mutation {
		request.Header.Set("Origin", "http://localhost:3000")
		request.Header.Set(CSRFHeaderName, testCSRFSecret)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func workforceJSONPathString(t *testing.T, body []byte, path ...string) string {
	t.Helper()
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatalf("decode Workforce response: %v", err)
	}
	for _, key := range path {
		value = value.(map[string]any)[key]
	}
	result, ok := value.(string)
	if !ok || result == "" {
		t.Fatalf("Workforce response path %v = %#v", path, value)
	}
	return result
}

type capturingWorkforceDelivery struct {
	created identity.CreatedInvitation
	forward WorkforceInvitationDelivery
}

func (delivery *capturingWorkforceDelivery) DeliverInvitation(ctx context.Context, created identity.CreatedInvitation) error {
	delivery.created = created
	if delivery.forward != nil {
		return delivery.forward.DeliverInvitation(ctx, created)
	}
	return nil
}
