package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/workforceaccess"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const maximumWorkforceRequestBytes = 16 << 10

var ErrInvalidWorkforceAPI = errors.New("invalid Gateway Workforce API")

type WorkforceUseCases interface {
	InviteStaff(context.Context, workforceaccess.InviteStaffInput) (workforceaccess.StaffInvitation, error)
	AcceptStaffInvitation(context.Context, workforceaccess.AcceptStaffInvitationInput) (workforceaccess.AcceptedStaffInvitation, error)
	ListMembers(context.Context, workforceaccess.ReadMembersInput) (workforce.MemberPage, error)
	Member(context.Context, workforceaccess.ReadMemberInput) (workforce.Member, error)
	ListArmMemberships(context.Context, workforceaccess.ReadMemberInput) ([]workforce.ArmMembership, error)
	AssignArm(context.Context, workforceaccess.AssignArmInput) (workforce.ArmMembershipMutationResult, error)
	EndArm(context.Context, workforceaccess.EndArmInput) (workforce.ArmMembershipMutationResult, error)
	ReactivateMember(context.Context, workforceaccess.ChangeMemberAuthorityInput) (workforce.MemberTransitionResult, error)
	SuspendMember(context.Context, workforceaccess.ChangeMemberAuthorityInput) (workforceaccess.MemberAuthorityChange, error)
	OffboardMember(context.Context, workforceaccess.ChangeMemberAuthorityInput) (workforceaccess.MemberAuthorityChange, error)
	GrantApplicationAccess(context.Context, workforceaccess.GrantApplicationAccessInput) (identity.StaffApplicationAccessResult, error)
	ListApplicationAccess(context.Context, workforceaccess.ListApplicationAccessInput) (identity.StaffApplicationAccessPage, error)
	RevokeApplicationAccess(context.Context, workforceaccess.RevokeApplicationAccessInput) (identity.StaffApplicationAccessResult, error)
}

type WorkforceInvitationDelivery interface {
	DeliverInvitation(context.Context, identity.CreatedInvitation) error
}

type WorkforceTelemetry interface {
	RecordWorkforceOperation(context.Context, string, string, string)
}

type WorkforceDirectoryReader interface {
	Lookup(context.Context, []identity.UserID) (map[identity.UserID]identity.WorkforceDirectoryIdentity, error)
}

type WorkforceAPI struct {
	directory WorkforceDirectoryReader
	logger    *slog.Logger
	sessions  *SessionMiddleware
	useCases  WorkforceUseCases
	delivery  WorkforceInvitationDelivery
	telemetry WorkforceTelemetry
}

func NewWorkforceAPI(
	logger *slog.Logger,
	sessions *SessionMiddleware,
	useCases WorkforceUseCases,
	delivery WorkforceInvitationDelivery,
	telemetry WorkforceTelemetry,
	directory ...WorkforceDirectoryReader,
) (*WorkforceAPI, error) {
	if logger == nil || sessions == nil || useCases == nil {
		return nil, ErrInvalidWorkforceAPI
	}
	var reader WorkforceDirectoryReader
	if len(directory) > 0 {
		reader = directory[0]
	}
	return &WorkforceAPI{
		directory: reader, logger: logger, sessions: sessions, useCases: useCases,
		delivery: delivery, telemetry: telemetry,
	}, nil
}

func (api *WorkforceAPI) Register(mux *http.ServeMux) error {
	if api == nil || mux == nil || api.sessions == nil || api.useCases == nil {
		return ErrInvalidWorkforceAPI
	}
	api.route(mux, "POST /v1/admin/workforce/invitations", api.sessions.RequireMutation(http.HandlerFunc(api.inviteStaff)))
	api.route(mux, "POST /v1/workforce/invitations/accept", http.HandlerFunc(api.acceptStaffInvitation))
	api.route(mux, "GET /v1/admin/workforce/members", api.sessions.Require(http.HandlerFunc(api.listMembers)))
	api.route(mux, "GET /v1/admin/workforce/members/{memberID}", api.sessions.Require(http.HandlerFunc(api.member)))
	api.route(mux, "POST /v1/admin/workforce/members/{memberID}/suspend", api.sessions.RequireMutation(http.HandlerFunc(api.suspendMember)))
	api.route(mux, "POST /v1/admin/workforce/members/{memberID}/reactivate", api.sessions.RequireMutation(http.HandlerFunc(api.reactivateMember)))
	api.route(mux, "POST /v1/admin/workforce/members/{memberID}/offboard", api.sessions.RequireMutation(http.HandlerFunc(api.offboardMember)))
	api.route(mux, "GET /v1/admin/workforce/members/{memberID}/arm-memberships", api.sessions.Require(http.HandlerFunc(api.listArmMemberships)))
	api.route(mux, "POST /v1/admin/workforce/members/{memberID}/arm-memberships", api.sessions.RequireMutation(http.HandlerFunc(api.assignArm)))
	api.route(mux, "POST /v1/admin/workforce/arm-memberships/{membershipID}/end", api.sessions.RequireMutation(http.HandlerFunc(api.endArm)))
	api.route(mux, "GET /v1/admin/workforce/members/{memberID}/application-access-grants", api.sessions.Require(http.HandlerFunc(api.listApplicationAccess)))
	api.route(mux, "POST /v1/admin/workforce/members/{memberID}/application-access-grants", api.sessions.RequireMutation(http.HandlerFunc(api.grantApplicationAccess)))
	api.route(mux, "POST /v1/admin/workforce/application-access-grants/{grantID}/revoke", api.sessions.RequireMutation(http.HandlerFunc(api.revokeApplicationAccess)))

	mux.HandleFunc("/v1/admin/workforce/invitations", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("/v1/workforce/invitations/accept", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("/v1/admin/workforce/members", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("/v1/admin/workforce/members/{memberID}", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("/v1/admin/workforce/members/{memberID}/suspend", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("/v1/admin/workforce/members/{memberID}/reactivate", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("/v1/admin/workforce/members/{memberID}/offboard", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("/v1/admin/workforce/members/{memberID}/arm-memberships", methodNotAllowed(http.MethodGet, http.MethodPost))
	mux.HandleFunc("/v1/admin/workforce/arm-memberships/{membershipID}/end", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("/v1/admin/workforce/members/{memberID}/application-access-grants", methodNotAllowed(http.MethodGet, http.MethodPost))
	mux.HandleFunc("/v1/admin/workforce/application-access-grants/{grantID}/revoke", methodNotAllowed(http.MethodPost))
	return nil
}

func (api *WorkforceAPI) route(mux *http.ServeMux, pattern string, handler http.Handler) {
	mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		handler.ServeHTTP(w, r)
	}))
}

type inviteStaffRequest struct {
	Email        string                     `json:"email"`
	Relationship workforce.RelationshipKind `json:"relationship"`
}

func (api *WorkforceAPI) inviteStaff(w http.ResponseWriter, r *http.Request) {
	actor, ok := workforcePrincipal(w, r)
	if !ok {
		return
	}
	var request inviteStaffRequest
	if !decodeWorkforceJSON(w, r, &request) {
		return
	}
	if api.delivery == nil {
		api.writeUnavailable(w, r, "invitation_delivery_ready", ErrInvalidWorkforceAPI)
		return
	}
	if ready, ok := api.delivery.(interface{ Ready(context.Context) error }); ok {
		if err := ready.Ready(r.Context()); err != nil {
			api.writeUnavailable(w, r, "invitation_delivery_ready", err)
			return
		}
	}
	created, err := api.useCases.InviteStaff(r.Context(), workforceaccess.InviteStaffInput{
		ActorID: actor, Email: request.Email, Relationship: request.Relationship,
	})
	if err != nil {
		api.writeError(w, r, "invite_staff", err)
		return
	}
	if err := api.delivery.DeliverInvitation(r.Context(), created.Identity); err != nil {
		api.writeUnavailable(w, r, "deliver_staff_invitation", err)
		return
	}
	api.logMutation(r, "invite_staff", actor, "member_id", created.Member.ID)
	api.recordOutcome(r.Context(), "invite_staff", "success", "completed")
	WriteSuccess(w, http.StatusCreated, map[string]any{
		"invitationId":   created.Identity.Secret.ID,
		"identityUserId": created.Identity.User.ID,
		"expiresAt":      created.Identity.Secret.ExpiresAt,
		"member":         workforceMemberResponse(created.Member),
	})
}

type acceptStaffInvitationRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

func (api *WorkforceAPI) acceptStaffInvitation(w http.ResponseWriter, r *http.Request) {
	var request acceptStaffInvitationRequest
	if !decodeWorkforceJSON(w, r, &request) {
		return
	}
	password := []byte(request.Password)
	token := request.Token
	request.Password, request.Token = "", ""
	defer clear(password)
	accepted, err := api.useCases.AcceptStaffInvitation(r.Context(), workforceaccess.AcceptStaffInvitationInput{
		Token: token, Password: password,
	})
	token = ""
	if err != nil {
		api.writeError(w, r, "accept_staff_invitation", err)
		return
	}
	reason := "completed"
	if accepted.Replayed {
		reason = "replayed"
	}
	api.recordOutcome(r.Context(), "accept_staff_invitation", "success", reason)
	WriteSuccess(w, http.StatusOK, map[string]any{
		"identityUserId":     accepted.User.ID,
		"member":             workforceMemberResponse(accepted.Member),
		"mustChangePassword": true,
		"replayed":           accepted.Replayed,
	})
}

func (api *WorkforceAPI) listMembers(w http.ResponseWriter, r *http.Request) {
	actor, ok := workforcePrincipal(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	filters := workforce.MemberFilters{Limit: limit, Offset: offset}
	if raw := r.URL.Query().Get("status"); raw != "" {
		value := workforce.MemberStatus(raw)
		filters.Status = &value
	}
	if raw := r.URL.Query().Get("relationship"); raw != "" {
		value := workforce.RelationshipKind(raw)
		filters.Relationship = &value
	}
	page, err := api.useCases.ListMembers(r.Context(), workforceaccess.ReadMembersInput{ActorID: actor, Filters: filters})
	if err != nil {
		api.writeError(w, r, "list_members", err)
		return
	}
	ids := make([]identity.UserID, 0, len(page.Items))
	for _, item := range page.Items {
		ids = append(ids, identity.UserID(item.UserID))
	}
	details, err := api.directoryEntries(r.Context(), ids)
	if err != nil {
		api.writeUnavailable(w, r, "directory_identity", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, item := range page.Items {
		response := workforceMemberResponse(item)
		if entry, ok := details[identity.UserID(item.UserID)]; ok {
			response["identity"] = entry
		}
		items = append(items, response)
	}
	api.recordOutcome(r.Context(), "list_members", "success", "completed")
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func (api *WorkforceAPI) member(w http.ResponseWriter, r *http.Request) {
	actor, ok := workforcePrincipal(w, r)
	if !ok {
		return
	}
	value, err := api.useCases.Member(r.Context(), workforceaccess.ReadMemberInput{
		ActorID: actor, MemberID: workforce.MemberID(r.PathValue("memberID")),
	})
	if err != nil {
		api.writeError(w, r, "read_member", err)
		return
	}
	api.recordOutcome(r.Context(), "read_member", "success", "completed")
	details, err := api.directoryEntries(r.Context(), []identity.UserID{identity.UserID(value.UserID)})
	if err != nil {
		api.writeUnavailable(w, r, "directory_identity", err)
		return
	}
	response := workforceMemberResponse(value)
	if entry, ok := details[identity.UserID(value.UserID)]; ok {
		response["identity"] = entry
	}
	WriteSuccess(w, http.StatusOK, response)
}

type versionRequest struct {
	ExpectedVersion int64 `json:"expectedVersion"`
}

func (api *WorkforceAPI) suspendMember(w http.ResponseWriter, r *http.Request) {
	api.changeMember(w, r, "suspend_member")
}

func (api *WorkforceAPI) reactivateMember(w http.ResponseWriter, r *http.Request) {
	api.changeMember(w, r, "reactivate_member")
}

func (api *WorkforceAPI) offboardMember(w http.ResponseWriter, r *http.Request) {
	api.changeMember(w, r, "offboard_member")
}

func (api *WorkforceAPI) changeMember(w http.ResponseWriter, r *http.Request, operation string) {
	actor, ok := workforcePrincipal(w, r)
	if !ok {
		return
	}
	var request versionRequest
	if !decodeWorkforceJSON(w, r, &request) {
		return
	}
	input := workforceaccess.ChangeMemberAuthorityInput{
		ActorID: actor, MemberID: workforce.MemberID(r.PathValue("memberID")),
		ExpectedVersion: request.ExpectedVersion,
	}
	var member workforce.Member
	switch operation {
	case "suspend_member":
		result, err := api.useCases.SuspendMember(r.Context(), input)
		if err != nil {
			api.writeError(w, r, operation, err)
			return
		}
		member = result.Transition.Member
	case "reactivate_member":
		result, err := api.useCases.ReactivateMember(r.Context(), input)
		if err != nil {
			api.writeError(w, r, operation, err)
			return
		}
		member = result.Member
	case "offboard_member":
		result, err := api.useCases.OffboardMember(r.Context(), input)
		if err != nil {
			api.writeError(w, r, operation, err)
			return
		}
		member = result.Transition.Member
	default:
		api.writeUnavailable(w, r, operation, ErrInvalidWorkforceAPI)
		return
	}
	api.logMutation(r, operation, actor, "member_id", member.ID)
	api.recordOutcome(r.Context(), operation, "success", "completed")
	WriteSuccess(w, http.StatusOK, workforceMemberResponse(member))
}

func (api *WorkforceAPI) listArmMemberships(w http.ResponseWriter, r *http.Request) {
	actor, ok := workforcePrincipal(w, r)
	if !ok {
		return
	}
	values, err := api.useCases.ListArmMemberships(r.Context(), workforceaccess.ReadMemberInput{
		ActorID: actor, MemberID: workforce.MemberID(r.PathValue("memberID")),
	})
	if err != nil {
		api.writeError(w, r, "list_arm_memberships", err)
		return
	}
	items := make([]any, 0, len(values))
	for _, item := range values {
		items = append(items, workforceArmMembershipResponse(item))
	}
	api.recordOutcome(r.Context(), "list_arm_memberships", "success", "completed")
	WriteSuccess(w, http.StatusOK, items)
}

type assignArmRequest struct {
	Arm             workforce.BusinessArm `json:"arm"`
	StartsAt        time.Time             `json:"startsAt"`
	ScheduledEndsAt *time.Time            `json:"scheduledEndsAt"`
}

func (api *WorkforceAPI) assignArm(w http.ResponseWriter, r *http.Request) {
	actor, ok := workforcePrincipal(w, r)
	if !ok {
		return
	}
	var request assignArmRequest
	if !decodeWorkforceJSON(w, r, &request) {
		return
	}
	result, err := api.useCases.AssignArm(r.Context(), workforceaccess.AssignArmInput{
		ActorID: actor,
		Input: workforce.AssignArmInput{
			MemberID: workforce.MemberID(r.PathValue("memberID")), Arm: request.Arm,
			StartsAt: request.StartsAt, ScheduledEndsAt: request.ScheduledEndsAt,
		},
	})
	if err != nil {
		api.writeError(w, r, "assign_arm", err)
		return
	}
	status := http.StatusCreated
	if result.Replayed {
		status = http.StatusOK
	}
	api.logMutation(r, "assign_arm", actor, "arm_membership_id", result.Membership.ID)
	reason := "completed"
	if result.Replayed {
		reason = "replayed"
	}
	api.recordOutcome(r.Context(), "assign_arm", "success", reason)
	WriteSuccess(w, status, map[string]any{
		"armMembership": workforceArmMembershipResponse(result.Membership), "replayed": result.Replayed,
	})
}

func (api *WorkforceAPI) endArm(w http.ResponseWriter, r *http.Request) {
	actor, ok := workforcePrincipal(w, r)
	if !ok {
		return
	}
	var request versionRequest
	if !decodeWorkforceJSON(w, r, &request) {
		return
	}
	result, err := api.useCases.EndArm(r.Context(), workforceaccess.EndArmInput{
		ActorID: actor,
		Input: workforce.EndArmInput{
			MembershipID:    workforce.ArmMembershipID(r.PathValue("membershipID")),
			ExpectedVersion: request.ExpectedVersion,
		},
	})
	if err != nil {
		api.writeError(w, r, "end_arm", err)
		return
	}
	api.logMutation(r, "end_arm", actor, "arm_membership_id", result.Membership.ID)
	reason := "completed"
	if result.Replayed {
		reason = "replayed"
	}
	api.recordOutcome(r.Context(), "end_arm", "success", reason)
	WriteSuccess(w, http.StatusOK, map[string]any{
		"armMembership": workforceArmMembershipResponse(result.Membership), "replayed": result.Replayed,
	})
}

func (api *WorkforceAPI) listApplicationAccess(w http.ResponseWriter, r *http.Request) {
	actor, ok := workforcePrincipal(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	var status *identity.StaffApplicationAccessStatus
	if raw := r.URL.Query().Get("status"); raw != "" {
		value := identity.StaffApplicationAccessStatus(raw)
		status = &value
	}
	page, err := api.useCases.ListApplicationAccess(r.Context(), workforceaccess.ListApplicationAccessInput{
		ActorID: actor, MemberID: workforce.MemberID(r.PathValue("memberID")),
		Status: status, Limit: limit, Offset: offset,
	})
	if err != nil {
		api.writeError(w, r, "list_application_access", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, workforceApplicationAccessViewResponse(item))
	}
	api.recordOutcome(r.Context(), "list_application_access", "success", "completed")
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

type grantApplicationAccessRequest struct {
	RoleKey       string `json:"roleKey"`
	PermissionKey string `json:"permissionKey"`
}

func (api *WorkforceAPI) grantApplicationAccess(w http.ResponseWriter, r *http.Request) {
	actor, ok := workforcePrincipal(w, r)
	if !ok {
		return
	}
	var request grantApplicationAccessRequest
	if !decodeWorkforceJSON(w, r, &request) {
		return
	}
	result, err := api.useCases.GrantApplicationAccess(r.Context(), workforceaccess.GrantApplicationAccessInput{
		ActorID: actor, MemberID: workforce.MemberID(r.PathValue("memberID")),
		RoleKey: request.RoleKey, PermissionKey: request.PermissionKey,
	})
	if err != nil {
		api.writeError(w, r, "grant_application_access", err)
		return
	}
	status := http.StatusCreated
	if result.Replayed {
		status = http.StatusOK
	}
	api.logMutation(r, "grant_application_access", actor, "access_grant_id", result.Grant.ID)
	reason := "completed"
	if result.Replayed {
		reason = "replayed"
	}
	api.recordOutcome(r.Context(), "grant_application_access", "success", reason)
	WriteSuccess(w, status, map[string]any{
		"grant":    workforceApplicationAccessResponse(result.Grant, request.RoleKey, request.PermissionKey),
		"replayed": result.Replayed,
	})
}

func (api *WorkforceAPI) revokeApplicationAccess(w http.ResponseWriter, r *http.Request) {
	actor, ok := workforcePrincipal(w, r)
	if !ok {
		return
	}
	var request versionRequest
	if !decodeWorkforceJSON(w, r, &request) {
		return
	}
	result, err := api.useCases.RevokeApplicationAccess(r.Context(), workforceaccess.RevokeApplicationAccessInput{
		ActorID: actor, GrantID: identity.StaffApplicationAccessGrantID(r.PathValue("grantID")),
		ExpectedVersion: request.ExpectedVersion,
	})
	if err != nil {
		api.writeError(w, r, "revoke_application_access", err)
		return
	}
	api.logMutation(r, "revoke_application_access", actor, "access_grant_id", result.Grant.ID)
	reason := "completed"
	if result.Replayed {
		reason = "replayed"
	}
	api.recordOutcome(r.Context(), "revoke_application_access", "success", reason)
	WriteSuccess(w, http.StatusOK, map[string]any{
		"grant": workforceApplicationAccessResponse(result.Grant, "", ""), "replayed": result.Replayed,
	})
}

func decodeWorkforceJSON(w http.ResponseWriter, r *http.Request, destination any) bool {
	if r.ContentLength > maximumWorkforceRequestBytes {
		WriteError(w, http.StatusRequestEntityTooLarge, APIError{Code: "PAYLOAD_TOO_LARGE", Message: "The request payload is too large."})
		return false
	}
	return decodeStrictJSON(w, r, destination, maximumWorkforceRequestBytes)
}

func workforcePrincipal(w http.ResponseWriter, r *http.Request) (identity.UserID, bool) {
	principal, ok := gatewayauth.PrincipalFromContext(r.Context())
	if !ok {
		WriteError(w, http.StatusServiceUnavailable, authenticationUnavailableError())
		return "", false
	}
	return identity.UserID(principal.UserID), true
}

func (api *WorkforceAPI) writeError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	switch {
	case errors.Is(err, workforce.ErrInvalidModel), errors.Is(err, identity.ErrInvalidModel):
		api.recordFailure(r, operation, "denied", "validation")
		writeValidation(w)
	case errors.Is(err, workforceaccess.ErrInvalidInvitation):
		api.recordFailure(r, operation, "denied", "invalid_invitation")
		WriteError(w, http.StatusBadRequest, APIError{Code: "INVALID_WORKFORCE_INVITATION", Message: "The Workforce invitation is invalid or expired."})
	case errors.Is(err, workforceaccess.ErrForbidden):
		api.recordFailure(r, operation, "denied", "forbidden")
		WriteError(w, http.StatusForbidden, APIError{Code: "WORKFORCE_FORBIDDEN", Message: "You are not permitted to perform this Workforce operation."})
	case errors.Is(err, workforceaccess.ErrNotFound):
		api.recordFailure(r, operation, "denied", "not_found")
		WriteError(w, http.StatusNotFound, APIError{Code: "WORKFORCE_NOT_FOUND", Message: "The requested Workforce resource was not found."})
	case errors.Is(err, workforceaccess.ErrInvalidTransition):
		api.recordFailure(r, operation, "conflict", "invalid_transition")
		WriteError(w, http.StatusConflict, APIError{Code: "WORKFORCE_INVALID_TRANSITION", Message: "The requested Workforce lifecycle transition is invalid."})
	case errors.Is(err, workforceaccess.ErrInactiveMember):
		api.recordFailure(r, operation, "conflict", "inactive_member")
		WriteError(w, http.StatusConflict, APIError{Code: "WORKFORCE_CONFLICT", Message: "Workforce state changed or conflicts with this request."})
	case errors.Is(err, workforceaccess.ErrConflict):
		api.recordFailure(r, operation, "conflict", "state_conflict")
		WriteError(w, http.StatusConflict, APIError{Code: "WORKFORCE_CONFLICT", Message: "Workforce state changed or conflicts with this request."})
	default:
		api.writeUnavailable(w, r, operation, err)
	}
}

func (api *WorkforceAPI) writeUnavailable(w http.ResponseWriter, r *http.Request, operation string, _ error) {
	reason := "dependency_unavailable"
	if operation == "deliver_staff_invitation" || operation == "invitation_delivery_ready" {
		reason = "delivery_unavailable"
	}
	api.recordOutcome(r.Context(), operation, "unavailable", reason)
	api.logger.Error("Workforce HTTP operation unavailable", append(requestLogAttributes(r),
		"operation", operation, "outcome", "unavailable", "reason", reason)...)
	WriteError(w, http.StatusServiceUnavailable, APIError{Code: "WORKFORCE_UNAVAILABLE", Message: "Workforce is temporarily unavailable."})
}

func (api *WorkforceAPI) recordFailure(r *http.Request, operation, outcome, reason string) {
	api.recordOutcome(r.Context(), operation, outcome, reason)
	api.logger.Warn("Workforce HTTP operation rejected", append(requestLogAttributes(r),
		"operation", operation, "outcome", outcome, "reason", reason)...)
}

func (api *WorkforceAPI) recordOutcome(ctx context.Context, operation, outcome, reason string) {
	trace.SpanFromContext(ctx).SetAttributes(
		attribute.String("workforce.operation", operation),
		attribute.String("workforce.outcome", outcome),
		attribute.String("workforce.reason", reason),
	)
	if api.telemetry != nil {
		api.telemetry.RecordWorkforceOperation(ctx, operation, outcome, reason)
	}
}

func (api *WorkforceAPI) logMutation(r *http.Request, operation string, actor identity.UserID, key string, value any) {
	api.logger.Info("Workforce HTTP mutation", append(requestLogAttributes(r), "operation", operation,
		"outcome", "success", "reason", "completed", "actor_id", actor, key, value)...)
}

func workforceMemberResponse(value workforce.Member) map[string]any {
	return map[string]any{
		"id": value.ID, "identityUserId": value.UserID, "relationship": value.Relationship,
		"status": value.Status, "statusChangedAt": value.StatusChangedAt,
		"activatedAt": value.ActivatedAt, "suspendedAt": value.SuspendedAt,
		"endedAt": value.EndedAt, "version": value.Version,
		"createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt,
	}
}

func workforceArmMembershipResponse(value workforce.ArmMembership) map[string]any {
	return map[string]any{
		"id": value.ID, "memberId": value.MemberID, "arm": value.Arm, "status": value.Status,
		"startsAt": value.StartsAt, "scheduledEndsAt": value.ScheduledEndsAt,
		"endedAt": value.EndedAt, "version": value.Version,
		"createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt,
	}
}

func workforceApplicationAccessViewResponse(value identity.StaffApplicationAccessView) map[string]any {
	return workforceApplicationAccessResponse(value.Grant, value.RoleKey, value.PermissionKey)
}

func workforceApplicationAccessResponse(value identity.StaffApplicationAccessGrant, roleKey, permissionKey string) map[string]any {
	response := map[string]any{
		"id": value.ID, "identityUserId": value.UserID,
		"status": value.Status, "grantedByUserId": value.GrantedBy,
		"revokedByUserId": value.RevokedBy, "grantedAt": value.GrantedAt,
		"revokedAt": value.RevokedAt, "version": value.Version,
	}
	if roleKey != "" {
		response["roleKey"] = roleKey
	}
	if permissionKey != "" {
		response["permissionKey"] = permissionKey
	}
	return response
}

func (api *WorkforceAPI) directoryEntries(ctx context.Context, ids []identity.UserID) (map[identity.UserID]identity.WorkforceDirectoryIdentity, error) {
	if api.directory == nil {
		return nil, nil
	}
	return api.directory.Lookup(ctx, ids)
}
