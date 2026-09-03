package httpapi

import (
	"bytes"
	"context"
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
)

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

func newWorkforceTestMux(t *testing.T, useCases WorkforceUseCases, delivery WorkforceInvitationDelivery) (http.Handler, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := newTestSessionMiddleware(t, logs, &sessionVerifierStub{principal: gatewayauth.Principal{
		UserID: string(workforceHTTPActorID), SessionID: sessionMiddlewareSessionID,
	}})
	api, err := NewWorkforceAPI(logger, sessions, useCases, delivery)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	return mux, logs
}

type workforceDeliveryStub struct{ calls int }

func (delivery *workforceDeliveryStub) DeliverInvitation(context.Context, identity.CreatedInvitation) error {
	delivery.calls++
	return nil
}

type workforceUseCasesStub struct {
	invitation workforceaccess.StaffInvitation
	page       workforce.MemberPage
	readInput  workforceaccess.ReadMembersInput
	member     workforce.Member
	memberErr  error
}

func (stub *workforceUseCasesStub) InviteStaff(context.Context, workforceaccess.InviteStaffInput) (workforceaccess.StaffInvitation, error) {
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
