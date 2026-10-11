package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/workforceaccess"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type workforceMetric struct{ operation, outcome, reason string }

type workforceTelemetryStub struct{ records []workforceMetric }

func (stub *workforceTelemetryStub) RecordWorkforceOperation(_ context.Context, operation, outcome, reason string) {
	stub.records = append(stub.records, workforceMetric{operation: operation, outcome: outcome, reason: reason})
}

const (
	workforceHTTPActorID  identity.UserID    = "c1000000-0000-4000-8000-000000000001"
	workforceHTTPUserID   workforce.UserID   = "c1000000-0000-4000-8000-000000000002"
	workforceHTTPMemberID workforce.MemberID = "c1000000-0000-4000-8000-000000000003"
)

func TestWorkforceRoutesEnforceGatewaySessionAndCSRF(t *testing.T) {
	mux, _ := newWorkforceTestMux(t, &workforceUseCasesStub{}, nil)
	unauthenticated := serveContentRequest(mux, http.MethodGet, "/v1/admin/workforce/members", "", nil, "")
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list = %d %s", unauthenticated.Code, unauthenticated.Body.String())
	}
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}
	request := httptest.NewRequest(http.MethodPost, "/v1/admin/workforce/members/"+string(workforceHTTPMemberID)+"/suspend", strings.NewReader(`{"expectedVersion":2}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://localhost:3000")
	request.AddCookie(cookie)
	missingCSRF := httptest.NewRecorder()
	mux.ServeHTTP(missingCSRF, request)
	if missingCSRF.Code != http.StatusForbidden || !strings.Contains(missingCSRF.Body.String(), "CSRF_VALIDATION_FAILED") {
		t.Fatalf("missing CSRF = %d %s", missingCSRF.Code, missingCSRF.Body.String())
	}
}

func TestWorkforceMemberListIsBoundedAndExposesOnlyStableIdentityReference(t *testing.T) {
	now := time.Date(2026, 9, 3, 10, 0, 0, 0, time.UTC)
	active := now.Add(-time.Hour)
	stub := &workforceUseCasesStub{page: workforce.MemberPage{
		Items: []workforce.Member{{
			ID: workforceHTTPMemberID, UserID: workforceHTTPUserID,
			Relationship: workforce.RelationshipEmployee, Status: workforce.MemberStatusActive,
			StatusChangedAt: active, ActivatedAt: &active, Version: 2,
			CreatedAt: active, UpdatedAt: active,
		}},
		Total: 1, Limit: 10, Offset: 5,
	}}
	mux, _ := newWorkforceTestMux(t, stub, nil)
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}
	response := serveContentRequest(mux, http.MethodGet, "/v1/admin/workforce/members?limit=10&offset=5&status=active&relationship=employee", "", cookie, "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"identityUserId":"`+string(workforceHTTPUserID)+`"`) ||
		!strings.Contains(response.Body.String(), `"total":1`) || !strings.Contains(response.Body.String(), `"limit":10`) ||
		!strings.Contains(response.Body.String(), `"offset":5`) {
		t.Fatalf("member list = %d %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("member list cache policy = %q", response.Header().Get("Cache-Control"))
	}
	for _, forbidden := range []string{"email", "credential", "session", "password"} {
		if strings.Contains(strings.ToLower(response.Body.String()), forbidden) {
			t.Fatalf("member list exposes %q: %s", forbidden, response.Body.String())
		}
	}
	if stub.readInput.ActorID != workforceHTTPActorID || stub.readInput.Filters.Limit != 10 ||
		stub.readInput.Filters.Offset != 5 || stub.readInput.Filters.Status == nil ||
		*stub.readInput.Filters.Status != workforce.MemberStatusActive {
		t.Fatalf("member list input = %+v", stub.readInput)
	}
}

func TestWorkforceInvitationUsesDeliveryWithoutExposingTokenOrEmail(t *testing.T) {
	now := time.Date(2026, 9, 3, 10, 0, 0, 0, time.UTC)
	stub := &workforceUseCasesStub{invitation: workforceaccess.StaffInvitation{
		Identity: identity.CreatedInvitation{
			User:   identity.User{ID: identity.UserID(workforceHTTPUserID), Email: "engineer@example.com"},
			Secret: identity.OneTimeSecret{ID: "c1000000-0000-4000-8000-000000000004", ExpiresAt: now.Add(48 * time.Hour)},
		},
		Member: workforce.Member{ID: workforceHTTPMemberID, UserID: workforceHTTPUserID, Relationship: workforce.RelationshipContractor, Status: workforce.MemberStatusPending, Version: 1},
	}}
	delivery := &workforceDeliveryStub{}
	mux, _ := newWorkforceTestMux(t, stub, delivery)
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}
	response := serveContentRequest(mux, http.MethodPost, "/v1/admin/workforce/invitations", `{"email":"engineer@example.com","relationship":"contractor"}`, cookie, testCSRFSecret)
	if response.Code != http.StatusCreated || delivery.calls != 1 ||
		!strings.Contains(response.Body.String(), `"identityUserId":"`+string(workforceHTTPUserID)+`"`) {
		t.Fatalf("staff invitation = %d %s delivery=%d", response.Code, response.Body.String(), delivery.calls)
	}
	for _, forbidden := range []string{"engineer@example.com", "token", "password", "credential", "session"} {
		if strings.Contains(strings.ToLower(response.Body.String()), forbidden) {
			t.Fatalf("staff invitation exposes %q: %s", forbidden, response.Body.String())
		}
	}
}

func TestWorkforceErrorEnvelopesDistinguishAuthorizationConflictAndTransition(t *testing.T) {
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "authorization", err: workforceaccess.ErrForbidden, want: "WORKFORCE_FORBIDDEN"},
		{name: "conflict", err: workforceaccess.ErrConflict, want: "WORKFORCE_CONFLICT"},
		{name: "invalid transition", err: workforceaccess.ErrInvalidTransition, want: "WORKFORCE_INVALID_TRANSITION"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stub := &workforceUseCasesStub{memberErr: test.err}
			mux, _ := newWorkforceTestMux(t, stub, nil)
			response := serveContentRequest(mux, http.MethodGet, "/v1/admin/workforce/members/"+string(workforceHTTPMemberID), "", cookie, "")
			if !strings.Contains(response.Body.String(), test.want) {
				t.Fatalf("error response = %d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestWorkforceOperationsEmitBoundedOutcomeTelemetryWithoutLeakingErrors(t *testing.T) {
	telemetry := &workforceTelemetryStub{}
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	sessions := newTestSessionMiddleware(t, &bytes.Buffer{}, &sessionVerifierStub{principal: gatewayauth.Principal{
		UserID: string(workforceHTTPActorID), SessionID: sessionMiddlewareSessionID,
	}})
	stub := &workforceUseCasesStub{memberErr: errors.New("postgres password=secret host=private")}
	api, err := NewWorkforceAPI(logger, sessions, stub, nil, telemetry)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}
	response := serveContentRequest(mux, http.MethodGet, "/v1/admin/workforce/members/"+string(workforceHTTPMemberID), "", cookie, "")
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable response = %d %s", response.Code, response.Body.String())
	}
	if len(telemetry.records) != 1 || telemetry.records[0] != (workforceMetric{
		operation: "read_member", outcome: "unavailable", reason: "dependency_unavailable",
	}) {
		t.Fatalf("unavailable telemetry = %+v", telemetry.records)
	}
	if strings.Contains(logs.String(), "secret") || strings.Contains(logs.String(), "private") {
		t.Fatalf("Workforce logs contain dependency details: %s", logs.String())
	}

	stub.memberErr = workforceaccess.ErrForbidden
	response = serveContentRequest(mux, http.MethodGet, "/v1/admin/workforce/members/"+string(workforceHTTPMemberID), "", cookie, "")
	if response.Code != http.StatusForbidden || telemetry.records[1].outcome != "denied" || telemetry.records[1].reason != "forbidden" {
		t.Fatalf("denied response/telemetry = %d %+v", response.Code, telemetry.records)
	}
	stub.memberErr = workforceaccess.ErrConflict
	response = serveContentRequest(mux, http.MethodGet, "/v1/admin/workforce/members/"+string(workforceHTTPMemberID), "", cookie, "")
	if response.Code != http.StatusConflict || telemetry.records[2].outcome != "conflict" || telemetry.records[2].reason != "state_conflict" {
		t.Fatalf("conflict response/telemetry = %d %+v", response.Code, telemetry.records)
	}
	stub.memberErr = nil
	response = serveContentRequest(mux, http.MethodGet, "/v1/admin/workforce/members/"+string(workforceHTTPMemberID), "", cookie, "")
	if response.Code != http.StatusOK || telemetry.records[3].outcome != "success" || telemetry.records[3].reason != "completed" {
		t.Fatalf("success response/telemetry = %d %+v", response.Code, telemetry.records)
	}
}

func TestWorkforceOutcomeAnnotatesActiveTrace(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer func() { _ = provider.Shutdown(context.Background()) }()
	ctx, span := provider.Tracer("workforce-test").Start(context.Background(), "request")
	api := &WorkforceAPI{telemetry: &workforceTelemetryStub{}}
	api.recordOutcome(ctx, "suspend_member", "conflict", "state_conflict")
	span.End()
	spans := recorder.Ended()
	if len(spans) != 1 {
		t.Fatalf("ended spans = %d", len(spans))
	}
	want := map[string]string{
		"workforce.operation": "suspend_member",
		"workforce.outcome":   "conflict",
		"workforce.reason":    "state_conflict",
	}
	for _, value := range spans[0].Attributes() {
		if expected, ok := want[string(value.Key)]; ok {
			if value.Value.AsString() != expected {
				t.Fatalf("trace attribute %s = %q, want %q", value.Key, value.Value.AsString(), expected)
			}
			delete(want, string(value.Key))
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing Workforce trace attributes: %v", want)
	}
}

func newWorkforceTestMux(t *testing.T, useCases WorkforceUseCases, delivery WorkforceInvitationDelivery) (http.Handler, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := newTestSessionMiddleware(t, logs, &sessionVerifierStub{principal: gatewayauth.Principal{
		UserID: string(workforceHTTPActorID), SessionID: sessionMiddlewareSessionID,
	}})
	api, err := NewWorkforceAPI(logger, sessions, useCases, delivery, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	return mux, logs
}

type workforceDeliveryStub struct {
	calls    int
	readyErr error
}

func (delivery *workforceDeliveryStub) Ready(context.Context) error { return delivery.readyErr }

func (delivery *workforceDeliveryStub) DeliverInvitation(context.Context, identity.CreatedInvitation) error {
	delivery.calls++
	return nil
}

type workforceUseCasesStub struct {
	inviteCalls int
	invitation  workforceaccess.StaffInvitation
	page        workforce.MemberPage
	readInput   workforceaccess.ReadMembersInput
	member      workforce.Member
	memberErr   error
}

func (stub *workforceUseCasesStub) InviteStaff(context.Context, workforceaccess.InviteStaffInput) (workforceaccess.StaffInvitation, error) {
	stub.inviteCalls++
	return stub.invitation, nil
}
func (stub *workforceUseCasesStub) AcceptStaffInvitation(context.Context, workforceaccess.AcceptStaffInvitationInput) (workforceaccess.AcceptedStaffInvitation, error) {
	return workforceaccess.AcceptedStaffInvitation{}, nil
}
func (stub *workforceUseCasesStub) ListMembers(_ context.Context, input workforceaccess.ReadMembersInput) (workforce.MemberPage, error) {
	stub.readInput = input
	return stub.page, nil
}
func (stub *workforceUseCasesStub) Member(context.Context, workforceaccess.ReadMemberInput) (workforce.Member, error) {
	return stub.member, stub.memberErr
}
func (stub *workforceUseCasesStub) ListArmMemberships(context.Context, workforceaccess.ReadMemberInput) ([]workforce.ArmMembership, error) {
	return []workforce.ArmMembership{}, nil
}
func (stub *workforceUseCasesStub) AssignArm(context.Context, workforceaccess.AssignArmInput) (workforce.ArmMembershipMutationResult, error) {
	return workforce.ArmMembershipMutationResult{}, nil
}
func (stub *workforceUseCasesStub) EndArm(context.Context, workforceaccess.EndArmInput) (workforce.ArmMembershipMutationResult, error) {
	return workforce.ArmMembershipMutationResult{}, nil
}
func (stub *workforceUseCasesStub) ReactivateMember(context.Context, workforceaccess.ChangeMemberAuthorityInput) (workforce.MemberTransitionResult, error) {
	return workforce.MemberTransitionResult{}, nil
}
func (stub *workforceUseCasesStub) SuspendMember(context.Context, workforceaccess.ChangeMemberAuthorityInput) (workforceaccess.MemberAuthorityChange, error) {
	return workforceaccess.MemberAuthorityChange{}, nil
}
func (stub *workforceUseCasesStub) OffboardMember(context.Context, workforceaccess.ChangeMemberAuthorityInput) (workforceaccess.MemberAuthorityChange, error) {
	return workforceaccess.MemberAuthorityChange{}, nil
}
func (stub *workforceUseCasesStub) GrantApplicationAccess(context.Context, workforceaccess.GrantApplicationAccessInput) (identity.StaffApplicationAccessResult, error) {
	return identity.StaffApplicationAccessResult{}, nil
}
func (stub *workforceUseCasesStub) ListApplicationAccess(context.Context, workforceaccess.ListApplicationAccessInput) (identity.StaffApplicationAccessPage, error) {
	return identity.StaffApplicationAccessPage{}, nil
}
func (stub *workforceUseCasesStub) RevokeApplicationAccess(context.Context, workforceaccess.RevokeApplicationAccessInput) (identity.StaffApplicationAccessResult, error) {
	return identity.StaffApplicationAccessResult{}, nil
}

func TestWorkforceInvitationReadinessPrecedesIssuance(t *testing.T) {
	stub := &workforceUseCasesStub{}
	delivery := &workforceDeliveryStub{readyErr: errors.New("delivery offline")}
	handler, _ := newWorkforceTestMux(t, stub, delivery)
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}
	response := serveWorkforceRequest(handler, http.MethodPost, "/v1/admin/workforce/invitations", `{"email":"staff@example.test","relationship":"employee"}`, cookie, true)
	if response.Code != http.StatusServiceUnavailable || stub.inviteCalls != 0 || delivery.calls != 0 {
		t.Fatal("offline staff delivery issued an invitation")
	}
}
