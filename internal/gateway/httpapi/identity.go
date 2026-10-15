package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
)

const maximumIdentityRequestBytes = 16 * 1024

var (
	ErrInvalidIdentityAPI      = errors.New("invalid Gateway Identity API")
	ErrIdentityDeliveryOffline = errors.New("identity delivery is unavailable")
)

type AuthenticationUseCases interface {
	Login(context.Context, identity.LoginInput) (identity.LoginResult, error)
	Refresh(context.Context, identity.RefreshInput) (identity.CreatedSession, error)
	Logout(context.Context, string) error
	CurrentUser(context.Context, string) (identity.CurrentUserResult, error)
	ChangeFirstLoginPassword(
		context.Context,
		identity.FirstLoginPasswordChangeInput,
	) (identity.FirstLoginPasswordChangeResult, error)
}

type InvitationUseCases interface {
	Issue(context.Context, identity.IssueInvitationInput) (identity.CreatedInvitation, error)
	Accept(context.Context, identity.AcceptInvitationInput) (identity.User, error)
	Revoke(context.Context, identity.RevokeInvitationInput) error
}

type RecoveryUseCases interface {
	RequestPasswordReset(context.Context, string) (*identity.PasswordResetDelivery, error)
	ResetPassword(
		context.Context,
		string,
		[]byte,
	) (identity.PasswordResetCompletion, error)
	SetupPassword(
		context.Context,
		string,
		[]byte,
	) (identity.PasswordSetupCompletion, error)
	RequestEmailVerification(
		context.Context,
		string,
	) (*identity.EmailVerificationDelivery, error)
	VerifyEmail(context.Context, string) (identity.User, error)
}

// IdentityDelivery is the notification boundary for raw one-time secrets.
// Implementations must never log or retain the token beyond accepted delivery.
type IdentityDelivery interface {
	Ready(context.Context) error
	DeliverInvitation(context.Context, identity.CreatedInvitation) error
	DeliverPasswordReset(context.Context, identity.PasswordResetDelivery) error
	DeliverEmailVerification(context.Context, identity.EmailVerificationDelivery) error
}

type passwordSetupRequester interface {
	RequestPasswordSetup(context.Context, string) (*identity.PasswordSetupDelivery, error)
	RevokePasswordSetupDelivery(context.Context, identity.PasswordSetupDelivery, string) error
}
type passwordSetupDelivery interface {
	DeliverPasswordSetup(context.Context, identity.PasswordSetupDelivery) error
}

type IdentitySecurityTelemetry interface {
	RecordIdentitySecurity(
		ctx context.Context,
		operation string,
		outcome string,
		reason string,
	)
}

type IdentityAPI struct {
	workspaces        WorkspaceAccessReader
	profiles          AccountProfileUseCases
	logger            *slog.Logger
	policy            *BrowserPolicy
	sessions          *SessionMiddleware
	auth              AuthenticationUseCases
	invitations       InvitationUseCases
	recovery          RecoveryUseCases
	delivery          IdentityDelivery
	securityTelemetry IdentitySecurityTelemetry
}

func NewIdentityAPI(
	logger *slog.Logger,
	policy *BrowserPolicy,
	sessions *SessionMiddleware,
	auth AuthenticationUseCases,
	invitations InvitationUseCases,
	recovery RecoveryUseCases,
	delivery IdentityDelivery,
	securityTelemetry IdentitySecurityTelemetry,
) (*IdentityAPI, error) {
	switch {
	case logger == nil:
		return nil, fmt.Errorf("%w: logger is required", ErrInvalidIdentityAPI)
	case policy == nil:
		return nil, fmt.Errorf("%w: browser policy is required", ErrInvalidIdentityAPI)
	case sessions == nil:
		return nil, fmt.Errorf("%w: session middleware is required", ErrInvalidIdentityAPI)
	case auth == nil:
		return nil, fmt.Errorf("%w: authentication use cases are required", ErrInvalidIdentityAPI)
	case invitations == nil:
		return nil, fmt.Errorf("%w: invitation use cases are required", ErrInvalidIdentityAPI)
	case recovery == nil:
		return nil, fmt.Errorf("%w: recovery use cases are required", ErrInvalidIdentityAPI)
	default:
		sessions.securityTelemetry = securityTelemetry
		return &IdentityAPI{
			logger: logger, policy: policy, sessions: sessions, auth: auth,
			invitations: invitations, recovery: recovery, delivery: delivery,
			securityTelemetry: securityTelemetry,
		}, nil
	}
}

func (api *IdentityAPI) Register(mux *http.ServeMux) error {
	if api == nil || mux == nil {
		return ErrInvalidIdentityAPI
	}
	api.route(mux, "POST /v1/auth/login", http.MethodPost, http.HandlerFunc(api.login))
	api.route(mux, "POST /v1/auth/refresh", http.MethodPost, api.sessions.RequireSessionLifecycleMutation(http.HandlerFunc(api.refresh)))
	api.route(mux, "POST /v1/auth/logout", http.MethodPost, api.sessions.RequireSessionLifecycleMutation(http.HandlerFunc(api.logout)))
	if api.profiles != nil {
		private := func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
				next.ServeHTTP(w, r)
			})
		}
		mux.Handle("GET /v1/auth/profile", private(api.sessions.Require(http.HandlerFunc(api.getAccountProfile))))
		mux.Handle("PUT /v1/auth/profile", private(api.sessions.RequireMutation(http.HandlerFunc(api.replaceAccountProfile))))
		mux.HandleFunc("/v1/auth/profile", methodNotAllowed(http.MethodGet, http.MethodPut))
	}
	api.route(mux, "GET /v1/auth/csrf", http.MethodGet, api.sessions.RequireSessionLifecycle(http.HandlerFunc(api.recoverBrowserCSRF)))
	if api.workspaces != nil {
		api.route(mux, "GET /v1/auth/workspaces", http.MethodGet, api.sessions.RequireSessionLifecycle(http.HandlerFunc(api.getWorkspaceAccess)))
	}
	api.route(mux, "GET /v1/auth/me", http.MethodGet, api.sessions.RequireSessionLifecycle(http.HandlerFunc(api.currentUser)))
	api.route(mux, "POST /v1/auth/password/first-login", http.MethodPost, api.sessions.RequireSessionLifecycleMutation(http.HandlerFunc(api.changeFirstLoginPassword)))
	api.route(mux, "POST /v1/auth/password-reset/request", http.MethodPost, http.HandlerFunc(api.requestPasswordReset))
	api.route(mux, "POST /v1/auth/password-reset/confirm", http.MethodPost, http.HandlerFunc(api.confirmPasswordReset))
	api.route(mux, "POST /v1/auth/password-setup/request", http.MethodPost, http.HandlerFunc(api.requestPasswordSetup))
	api.route(mux, "POST /v1/auth/password-setup/confirm", http.MethodPost, http.HandlerFunc(api.confirmPasswordSetup))
	api.route(mux, "POST /v1/auth/email-verification/request", http.MethodPost, http.HandlerFunc(api.requestEmailVerification))
	api.route(mux, "POST /v1/auth/email-verification/confirm", http.MethodPost, http.HandlerFunc(api.confirmEmailVerification))
	api.route(mux, "POST /v1/identity/invitations", http.MethodPost, api.sessions.RequireMutation(http.HandlerFunc(api.issueInvitation)))
	api.route(mux, "POST /v1/identity/invitations/accept", http.MethodPost, http.HandlerFunc(api.acceptInvitation))
	api.route(mux, "POST /v1/identity/invitations/{invitationID}/revoke", http.MethodPost, api.sessions.RequireMutation(http.HandlerFunc(api.revokeInvitation)))
	return nil
}

func (api *IdentityAPI) route(
	mux *http.ServeMux,
	pattern string,
	method string,
	handler http.Handler,
) {
	next := handler
	mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	}))
	path := strings.TrimPrefix(pattern, method+" ")
	mux.HandleFunc(path, methodNotAllowed(method))
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (api *IdentityAPI) login(w http.ResponseWriter, r *http.Request) {
	if _, err := api.policy.sessionCookieForRequest(r); err != nil {
		writeBrowserPolicyDenied(w, ErrorCodeOriginDenied)
		return
	}
	var request loginRequest
	if !decodeIdentityJSON(w, r, &request) {
		return
	}
	password := []byte(request.Password)
	request.Password = ""
	defer clear(password)
	result, err := api.auth.Login(r.Context(), identity.LoginInput{
		Email: request.Email, Password: password,
		ClientIP: directPeerIP(r), UserAgent: r.UserAgent(),
	})
	if err != nil {
		api.observeSecurity(r, identity.SecurityOperationLogin, identity.SecurityReasonAuthenticated, err)
		api.writeError(w, r, "login", err)
		return
	}
	if err := api.writeCreatedSession(w, r, result.Session); err != nil {
		_ = api.auth.Logout(r.Context(), result.Session.Secret.Encoded())
		api.observeSecurity(r, identity.SecurityOperationLogin, identity.SecurityReasonAuthenticated, err)
		api.writeUnavailable(w, r, "write_login_cookie", err)
		return
	}
	api.observeSecurity(
		r, identity.SecurityOperationLogin, identity.SecurityReasonAuthenticated, nil,
		"user_id", result.User.ID,
		"session_id", result.Session.Session.ID,
		"session_family_id", result.Session.Session.FamilyID,
	)
	WriteSuccess(w, http.StatusOK, map[string]any{
		"user":               userResponse(result.User),
		"csrfToken":          result.Session.CSRFSecret.Encoded(),
		"sessionExpiresAt":   result.Session.Session.AbsoluteExpiresAt,
		"mustChangePassword": result.MustChangePassword,
	})
}

func (api *IdentityAPI) refresh(w http.ResponseWriter, r *http.Request) {
	rawSession, err := api.policy.ReadSessionSecret(r)
	if err != nil {
		api.writeError(w, r, "read_refresh_cookie", identity.ErrInvalidSession)
		return
	}
	created, err := api.auth.Refresh(r.Context(), identity.RefreshInput{
		SessionSecret: rawSession,
		ClientIP:      directPeerIP(r), UserAgent: r.UserAgent(),
	})
	if err != nil {
		api.observeSecurity(r, identity.SecurityOperationSessionRefresh, identity.SecurityReasonSessionRotated, err)
		api.writeError(w, r, "refresh", err)
		return
	}
	if err := api.writeCreatedSession(w, r, created); err != nil {
		_ = api.auth.Logout(r.Context(), created.Secret.Encoded())
		api.observeSecurity(r, identity.SecurityOperationSessionRefresh, identity.SecurityReasonSessionRotated, err)
		api.writeUnavailable(w, r, "write_refresh_cookie", err)
		return
	}
	api.observeSecurity(
		r, identity.SecurityOperationSessionRefresh, identity.SecurityReasonSessionRotated, nil,
		"user_id", created.Session.UserID,
		"session_id", created.Session.ID,
		"session_family_id", created.Session.FamilyID,
	)
	WriteSuccess(w, http.StatusOK, map[string]any{
		"csrfToken":        created.CSRFSecret.Encoded(),
		"sessionExpiresAt": created.Session.AbsoluteExpiresAt,
	})
}

func (api *IdentityAPI) logout(w http.ResponseWriter, r *http.Request) {
	principal, _ := gatewayauth.PrincipalFromContext(r.Context())
	rawSession, _ := api.policy.ReadSessionSecret(r)
	if err := api.auth.Logout(r.Context(), rawSession); err != nil {
		api.observeSecurity(r, identity.SecurityOperationSessionLogout, identity.SecurityReasonSessionRevoked, err)
		api.writeError(w, r, "logout", err)
		return
	}
	if err := api.policy.ClearSessionCookie(w, r); err != nil {
		api.observeSecurity(r, identity.SecurityOperationSessionLogout, identity.SecurityReasonSessionRevoked, err)
		api.writeUnavailable(w, r, "clear_logout_cookie", err)
		return
	}
	api.observeSecurity(
		r, identity.SecurityOperationSessionLogout, identity.SecurityReasonSessionRevoked, nil,
		"user_id", principal.UserID, "session_id", principal.SessionID,
	)
	WriteSuccess(w, http.StatusNoContent, nil)
}

func (api *IdentityAPI) currentUser(w http.ResponseWriter, r *http.Request) {
	rawSession, _ := api.policy.ReadSessionSecret(r)
	result, err := api.auth.CurrentUser(r.Context(), rawSession)
	if err != nil {
		api.writeError(w, r, "current_user", err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]any{
		"user": userResponse(result.User), "sessionId": string(result.SessionID), "mustChangePassword": result.MustChangePassword,
	})
}

type firstLoginPasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

func (api *IdentityAPI) changeFirstLoginPassword(w http.ResponseWriter, r *http.Request) {
	principal, ok := gatewayauth.PrincipalFromContext(r.Context())
	if !ok {
		api.writeUnavailable(w, r, "missing_principal", ErrInvalidIdentityAPI)
		return
	}
	var request firstLoginPasswordRequest
	if !decodeIdentityJSON(w, r, &request) {
		return
	}
	currentPassword := []byte(request.CurrentPassword)
	newPassword := []byte(request.NewPassword)
	request.CurrentPassword, request.NewPassword = "", ""
	defer clear(currentPassword)
	defer clear(newPassword)
	_, err := api.auth.ChangeFirstLoginPassword(r.Context(), identity.FirstLoginPasswordChangeInput{
		UserID:          identity.UserID(principal.UserID),
		CurrentPassword: currentPassword, NewPassword: newPassword,
	})
	if err != nil {
		api.observeSecurity(r, identity.SecurityOperationFirstLoginPasswordChange, identity.SecurityReasonPasswordChanged, err, "user_id", principal.UserID)
		api.writeError(w, r, "change_first_login_password", err)
		return
	}
	if err := api.policy.ClearSessionCookie(w, r); err != nil {
		api.observeSecurity(r, identity.SecurityOperationFirstLoginPasswordChange, identity.SecurityReasonPasswordChanged, err, "user_id", principal.UserID)
		api.writeUnavailable(w, r, "clear_changed_password_cookie", err)
		return
	}
	api.observeSecurity(r, identity.SecurityOperationFirstLoginPasswordChange, identity.SecurityReasonPasswordChanged, nil, "user_id", principal.UserID)
	WriteSuccess(w, http.StatusNoContent, nil)
}

type emailRequest struct {
	Email string `json:"email"`
}

func (api *IdentityAPI) requestPasswordReset(w http.ResponseWriter, r *http.Request) {
	var request emailRequest
	if !decodeIdentityJSON(w, r, &request) {
		return
	}
	if !api.deliveryReady(w, r, "password_reset_delivery_ready") {
		api.observeSecurity(r, identity.SecurityOperationPasswordResetRequest, identity.SecurityReasonRequestAccepted, ErrIdentityDeliveryOffline)
		return
	}
	delivery, err := api.recovery.RequestPasswordReset(r.Context(), request.Email)
	if err != nil {
		api.observeSecurity(r, identity.SecurityOperationPasswordResetRequest, identity.SecurityReasonRequestAccepted, err)
		api.writeError(w, r, "request_password_reset", err)
		return
	}
	if delivery != nil {
		if err := api.delivery.DeliverPasswordReset(notification.WithActionOrigin(r.Context(), r.Header.Get("Origin")), *delivery); err != nil {
			api.logger.Error("identity delivery failed", append(requestLogAttributes(r), "kind", "password_reset", "error", err)...)
		}
	}
	api.observeSecurity(r, identity.SecurityOperationPasswordResetRequest, identity.SecurityReasonRequestAccepted, nil)
	writeAccepted(w)
}

type tokenPasswordRequest struct {
	Token       string `json:"token"`
	NewPassword string `json:"newPassword"`
}

func (api *IdentityAPI) confirmPasswordReset(w http.ResponseWriter, r *http.Request) {
	var request tokenPasswordRequest
	if !decodeIdentityJSON(w, r, &request) {
		return
	}
	password := []byte(request.NewPassword)
	token := request.Token
	request.NewPassword, request.Token = "", ""
	defer clear(password)
	_, err := api.recovery.ResetPassword(r.Context(), token, password)
	token = ""
	if err != nil {
		api.observeSecurity(r, identity.SecurityOperationPasswordResetConfirm, identity.SecurityReasonPasswordChanged, err)
		api.writeError(w, r, "confirm_password_reset", err)
		return
	}
	api.observeSecurity(r, identity.SecurityOperationPasswordResetConfirm, identity.SecurityReasonPasswordChanged, nil)
	WriteSuccess(w, http.StatusNoContent, nil)
}

func (api *IdentityAPI) requestPasswordSetup(w http.ResponseWriter, r *http.Request) {
	var request emailRequest
	if !decodeIdentityJSON(w, r, &request) {
		return
	}
	service, ok := api.recovery.(passwordSetupRequester)
	delivery, canDeliver := api.delivery.(passwordSetupDelivery)
	if !ok || !canDeliver {
		api.observeSecurity(r, identity.SecurityOperationPasswordSetupIssue, identity.SecurityReasonRequestAccepted, ErrIdentityDeliveryOffline)
		api.writeUnavailable(w, r, "password_setup_delivery", ErrIdentityDeliveryOffline)
		return
	}
	if !api.deliveryReady(w, r, "password_setup_delivery_ready") {
		api.observeSecurity(r, identity.SecurityOperationPasswordSetupIssue, identity.SecurityReasonRequestAccepted, ErrIdentityDeliveryOffline)
		return
	}
	issued, err := service.RequestPasswordSetup(r.Context(), request.Email)
	if err != nil {
		api.observeSecurity(r, identity.SecurityOperationPasswordSetupIssue, identity.SecurityReasonRequestAccepted, err)
		api.writeError(w, r, "request_password_setup", err)
		return
	}
	if issued != nil {
		if err := delivery.DeliverPasswordSetup(notification.WithActionOrigin(r.Context(), r.Header.Get("Origin")), *issued); err != nil {
			api.observeSecurity(r, identity.SecurityOperationPasswordSetupIssue, identity.SecurityReasonRequestAccepted, ErrIdentityDeliveryOffline)
			api.logger.Error("identity delivery failed", append(requestLogAttributes(r), "kind", "password_setup")...)
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
			if err := service.RevokePasswordSetupDelivery(cleanup, *issued, "notification_delivery_failed"); err != nil {
				api.logger.Error("identity delivery cleanup failed", append(requestLogAttributes(r), "kind", "password_setup")...)
			}
			cancel()
			writeAccepted(w)
			return
		}
	}
	api.observeSecurity(r, identity.SecurityOperationPasswordSetupIssue, identity.SecurityReasonRequestAccepted, nil)
	writeAccepted(w)
}

func (api *IdentityAPI) confirmPasswordSetup(w http.ResponseWriter, r *http.Request) {
	var request tokenPasswordRequest
	if !decodeIdentityJSON(w, r, &request) {
		return
	}
	password := []byte(request.NewPassword)
	token := request.Token
	request.NewPassword, request.Token = "", ""
	defer clear(password)
	_, err := api.recovery.SetupPassword(r.Context(), token, password)
	token = ""
	if err != nil {
		api.observeSecurity(r, identity.SecurityOperationPasswordSetupConfirm, identity.SecurityReasonPasswordChanged, err)
		api.writeError(w, r, "confirm_password_setup", err)
		return
	}
	api.observeSecurity(r, identity.SecurityOperationPasswordSetupConfirm, identity.SecurityReasonPasswordChanged, nil)
	WriteSuccess(w, http.StatusNoContent, nil)
}

func (api *IdentityAPI) requestEmailVerification(w http.ResponseWriter, r *http.Request) {
	var request emailRequest
	if !decodeIdentityJSON(w, r, &request) {
		return
	}
	if !api.deliveryReady(w, r, "email_verification_delivery_ready") {
		api.observeSecurity(r, identity.SecurityOperationEmailVerificationRequest, identity.SecurityReasonRequestAccepted, ErrIdentityDeliveryOffline)
		return
	}
	delivery, err := api.recovery.RequestEmailVerification(r.Context(), request.Email)
	if err != nil {
		api.observeSecurity(r, identity.SecurityOperationEmailVerificationRequest, identity.SecurityReasonRequestAccepted, err)
		api.writeError(w, r, "request_email_verification", err)
		return
	}
	if delivery != nil {
		if err := api.delivery.DeliverEmailVerification(notification.WithActionOrigin(r.Context(), r.Header.Get("Origin")), *delivery); err != nil {
			api.logger.Error("identity delivery failed", append(requestLogAttributes(r), "kind", "email_verification", "error", err)...)
		}
	}
	api.observeSecurity(r, identity.SecurityOperationEmailVerificationRequest, identity.SecurityReasonRequestAccepted, nil)
	writeAccepted(w)
}

type tokenRequest struct {
	Token string `json:"token"`
}

func (api *IdentityAPI) confirmEmailVerification(w http.ResponseWriter, r *http.Request) {
	var request tokenRequest
	if !decodeIdentityJSON(w, r, &request) {
		return
	}
	user, err := api.recovery.VerifyEmail(r.Context(), request.Token)
	request.Token = ""
	if err != nil {
		api.observeSecurity(r, identity.SecurityOperationEmailVerificationConfirm, identity.SecurityReasonEmailVerified, err)
		api.writeError(w, r, "confirm_email_verification", err)
		return
	}
	api.observeSecurity(r, identity.SecurityOperationEmailVerificationConfirm, identity.SecurityReasonEmailVerified, nil, "user_id", user.ID)
	WriteSuccess(w, http.StatusOK, map[string]any{"user": userResponse(user)})
}

type issueInvitationRequest struct {
	Relationship workforce.RelationshipKind `json:"relationship"`
	Email        string                     `json:"email"`
	Target       identity.InvitationTarget  `json:"target"`
}

func (api *IdentityAPI) issueInvitation(w http.ResponseWriter, r *http.Request) {
	principal, ok := gatewayauth.PrincipalFromContext(r.Context())
	if !ok {
		api.writeUnavailable(w, r, "missing_principal", ErrInvalidIdentityAPI)
		return
	}
	var request issueInvitationRequest
	if !decodeIdentityJSON(w, r, &request) {
		return
	}
	if request.Target == identity.InvitationTargetWorkforceMember {
		WriteError(w, http.StatusBadRequest, APIError{Code: "VALIDATION_FAILED", Message: "The request is invalid."})
		return
	}
	if !api.deliveryReady(w, r, "invitation_delivery_ready") {
		api.observeSecurity(r, identity.SecurityOperationInvitationIssue, identity.SecurityReasonInvitationIssued, ErrIdentityDeliveryOffline, "actor_id", principal.UserID)
		return
	}
	input := identity.IssueInvitationInput{InvitedBy: identity.UserID(principal.UserID), Email: request.Email, Target: request.Target}
	if request.Relationship == "" {
		request.Relationship = workforce.RelationshipEmployee
	}
	if !request.Relationship.Valid() {
		WriteError(w, http.StatusBadRequest, APIError{Code: "VALIDATION_FAILED", Message: "Choose employee or contractor for the staff relationship."})
		return
	}
	var created identity.CreatedInvitation
	var err error
	if staff, ok := api.invitations.(interface {
		IssueWithRelationship(context.Context, identity.IssueInvitationInput, workforce.RelationshipKind) (identity.CreatedInvitation, error)
	}); ok {
		created, err = staff.IssueWithRelationship(r.Context(), input, request.Relationship)
	} else {
		created, err = api.invitations.Issue(r.Context(), input)
	}

	if err != nil {
		api.observeSecurity(r, identity.SecurityOperationInvitationIssue, identity.SecurityReasonInvitationIssued, err, "actor_id", principal.UserID)
		api.writeError(w, r, "issue_invitation", err)
		return
	}
	if err := api.delivery.DeliverInvitation(r.Context(), created); err != nil {
		api.logger.Error("identity delivery failed", append(requestLogAttributes(r), "kind", "invitation", "error", err)...)
		api.observeSecurity(r, identity.SecurityOperationInvitationIssue, identity.SecurityReasonInvitationIssued, ErrIdentityDeliveryOffline, "actor_id", principal.UserID, "user_id", created.User.ID, "invitation_id", created.Invitation.OneTimeSecretID)
		api.writeUnavailable(w, r, "deliver_invitation", ErrIdentityDeliveryOffline)
		return
	}
	api.observeSecurity(r, identity.SecurityOperationInvitationIssue, identity.SecurityReasonInvitationIssued, nil, "actor_id", principal.UserID, "user_id", created.User.ID, "invitation_id", created.Invitation.OneTimeSecretID)
	WriteSuccess(w, http.StatusCreated, map[string]any{
		"invitation": map[string]any{
			"id":        string(created.Invitation.OneTimeSecretID),
			"user":      userResponse(created.User),
			"role":      map[string]string{"key": created.Role.Key, "name": created.Role.Name},
			"expiresAt": created.Secret.ExpiresAt,
		},
	})
}

type acceptInvitationRequest struct {
	CurrentPassword string `json:"currentPassword"`
	Token           string `json:"token"`
	Password        string `json:"password"`
}

func (api *IdentityAPI) acceptInvitation(w http.ResponseWriter, r *http.Request) {
	var request acceptInvitationRequest
	if !decodeIdentityJSON(w, r, &request) {
		return
	}
	password := []byte(request.Password)
	currentPassword := []byte(request.CurrentPassword)
	request.CurrentPassword = ""
	defer clear(currentPassword)
	token := request.Token
	request.Password, request.Token = "", ""
	defer clear(password)
	user, err := api.invitations.Accept(r.Context(), identity.AcceptInvitationInput{
		Token: token, Password: password, CurrentPassword: currentPassword,
		ExcludedTarget: identity.InvitationTargetWorkforceMember,
	})
	token = ""
	if err != nil {
		api.observeSecurity(r, identity.SecurityOperationInvitationAccept, identity.SecurityReasonInvitationAccepted, err)
		api.writeError(w, r, "accept_invitation", err)
		return
	}
	api.observeSecurity(r, identity.SecurityOperationInvitationAccept, identity.SecurityReasonInvitationAccepted, nil, "user_id", user.ID)
	WriteSuccess(w, http.StatusOK, map[string]any{
		"user": userResponse(user), "mustChangePassword": len(currentPassword) == 0,
	})
}

type revokeInvitationRequest struct {
	Reason string `json:"reason"`
}

func (api *IdentityAPI) revokeInvitation(w http.ResponseWriter, r *http.Request) {
	principal, ok := gatewayauth.PrincipalFromContext(r.Context())
	if !ok {
		api.writeUnavailable(w, r, "missing_principal", ErrInvalidIdentityAPI)
		return
	}
	var request revokeInvitationRequest
	if !decodeIdentityJSON(w, r, &request) {
		return
	}
	err := api.invitations.Revoke(r.Context(), identity.RevokeInvitationInput{
		RevokedBy:    identity.UserID(principal.UserID),
		InvitationID: identity.OneTimeSecretID(r.PathValue("invitationID")),
		Reason:       request.Reason,
	})
	if err != nil {
		api.observeSecurity(r, identity.SecurityOperationInvitationRevoke, identity.SecurityReasonInvitationRevoked, err, "actor_id", principal.UserID)
		api.writeError(w, r, "revoke_invitation", err)
		return
	}
	api.observeSecurity(r, identity.SecurityOperationInvitationRevoke, identity.SecurityReasonInvitationRevoked, nil, "actor_id", principal.UserID, "invitation_id", r.PathValue("invitationID"))
	WriteSuccess(w, http.StatusNoContent, nil)
}

func (api *IdentityAPI) writeCreatedSession(w http.ResponseWriter, r *http.Request, created identity.CreatedSession) error {
	return api.policy.WriteSessionCookie(
		w, created.Secret.Encoded(), created.Session.CreatedAt, created.Session.AbsoluteExpiresAt, r,
	)
}

func (api *IdentityAPI) deliveryReady(w http.ResponseWriter, r *http.Request, operation string) bool {
	if api.delivery == nil {
		api.writeUnavailable(w, r, operation, ErrIdentityDeliveryOffline)
		return false
	}
	if err := api.delivery.Ready(r.Context()); err != nil {
		api.writeUnavailable(w, r, operation, err)
		return false
	}
	return true
}

func (api *IdentityAPI) writeError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	switch {
	case errors.Is(err, identity.ErrInvalidModel),
		errors.Is(err, identity.ErrNewPasswordTooShort),
		errors.Is(err, identity.ErrNewPasswordTooLong),
		errors.Is(err, identity.ErrCompromisedPassword),
		errors.Is(err, identity.ErrInvalidCurrentPassword),
		errors.Is(err, identity.ErrPasswordReuse),
		errors.Is(err, identity.ErrPasswordChangeNotRequired):
		WriteError(w, http.StatusBadRequest, APIError{Code: "VALIDATION_FAILED", Message: "The request is invalid."})
	case errors.Is(err, identity.ErrInvalidCredentials):
		WriteError(w, http.StatusUnauthorized, APIError{Code: "INVALID_CREDENTIALS", Message: "The email or password is invalid."})
	case errors.Is(err, identity.ErrInvalidSession), errors.Is(err, identity.ErrSessionReplayDetected):
		_ = api.policy.ClearSessionCookie(w, r)
		WriteError(w, http.StatusUnauthorized, APIError{Code: ErrorCodeAuthenticationRequired, Message: "Authentication is required."})
	case errors.Is(err, identity.ErrInvitationForbidden):
		WriteError(w, http.StatusForbidden, APIError{Code: "INVITATION_FORBIDDEN", Message: "You are not permitted to manage this invitation."})
	case errors.Is(err, identity.ErrInvitationConflict), errors.Is(err, identity.ErrAuthenticationConflict):
		WriteError(w, http.StatusConflict, APIError{Code: "IDENTITY_CONFLICT", Message: "Identity state changed or conflicts with an existing record."})
	case errors.Is(err, identity.ErrInvalidInvitation):
		WriteError(w, http.StatusBadRequest, APIError{Code: "INVALID_INVITATION", Message: "The invitation is invalid or expired."})
	case errors.Is(err, identity.ErrInvalidPasswordReset):
		WriteError(w, http.StatusBadRequest, APIError{Code: "INVALID_PASSWORD_RESET", Message: "The password reset is invalid or expired."})
	case errors.Is(err, identity.ErrInvalidPasswordSetup):
		WriteError(w, http.StatusBadRequest, APIError{Code: "INVALID_PASSWORD_SETUP", Message: "The password setup is invalid or expired."})
	case errors.Is(err, identity.ErrInvalidEmailVerification):
		WriteError(w, http.StatusBadRequest, APIError{Code: "INVALID_EMAIL_VERIFICATION", Message: "The email verification is invalid or expired."})
	default:
		api.writeUnavailable(w, r, operation, err)
	}
}

func (api *IdentityAPI) writeUnavailable(w http.ResponseWriter, r *http.Request, operation string, err error) {
	api.logger.Error("identity HTTP operation unavailable", append(requestLogAttributes(r), "operation", operation, "error", err)...)
	WriteError(w, http.StatusServiceUnavailable, APIError{Code: "IDENTITY_UNAVAILABLE", Message: "Identity is temporarily unavailable."})
}

func decodeIdentityJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	return decodeStrictJSON(w, r, target, maximumIdentityRequestBytes)
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, target any, maximumBytes int64) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		WriteError(w, http.StatusUnsupportedMediaType, APIError{Code: "UNSUPPORTED_MEDIA_TYPE", Message: "Content-Type must be application/json."})
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maximumBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		WriteError(w, http.StatusBadRequest, APIError{Code: "INVALID_JSON", Message: "The JSON request body is invalid."})
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		WriteError(w, http.StatusBadRequest, APIError{Code: "INVALID_JSON", Message: "The JSON request body must contain exactly one value."})
		return false
	}
	return true
}

func (api *IdentityAPI) observeSecurity(
	r *http.Request,
	operation identity.SecurityOperation,
	successReason string,
	err error,
	stableAttributes ...any,
) {
	outcome := identity.SecurityOutcomeSuccess
	reason := successReason
	if err != nil {
		outcome = identity.SecurityOutcomeFailure
		reason = identitySecurityReason(err)
		if errors.Is(err, identity.ErrSessionReplayDetected) {
			outcome = identity.SecurityOutcomeDetected
		}
	}
	if api.securityTelemetry != nil {
		api.securityTelemetry.RecordIdentitySecurity(
			r.Context(), string(operation), string(outcome), reason,
		)
	}
	attributes := append(
		requestLogAttributes(r),
		"operation", string(operation),
		"outcome", string(outcome),
		"reason", reason,
	)
	attributes = append(attributes, stableAttributes...)
	if outcome == identity.SecurityOutcomeSuccess {
		api.logger.Info("identity security operation", attributes...)
		return
	}
	api.logger.Warn("identity security operation", attributes...)
}

func identitySecurityReason(err error) string {
	switch {
	case errors.Is(err, identity.ErrInvalidCredentials),
		errors.Is(err, identity.ErrInvalidCurrentPassword):
		return identity.SecurityReasonInvalidCredentials
	case errors.Is(err, identity.ErrSessionReplayDetected):
		return identity.SecurityReasonRefreshReplay
	case errors.Is(err, identity.ErrInvalidCSRF):
		return identity.SecurityReasonInvalidCSRF
	case errors.Is(err, identity.ErrInvalidSession):
		return identity.SecurityReasonInvalidSession
	case errors.Is(err, identity.ErrInvalidInvitation):
		return identity.SecurityReasonInvalidInvitation
	case errors.Is(err, identity.ErrInvalidPasswordReset):
		return identity.SecurityReasonInvalidPasswordReset
	case errors.Is(err, identity.ErrInvalidPasswordSetup):
		return identity.SecurityReasonInvalidPasswordSetup
	case errors.Is(err, identity.ErrInvalidEmailVerification):
		return identity.SecurityReasonInvalidEmailVerification
	case errors.Is(err, identity.ErrInvitationForbidden):
		return identity.SecurityReasonForbidden
	case errors.Is(err, identity.ErrAuthenticationConflict),
		errors.Is(err, identity.ErrInvitationConflict):
		return identity.SecurityReasonConflict
	case errors.Is(err, identity.ErrAuthenticationBusy):
		return identity.SecurityReasonCapacity
	case errors.Is(err, identity.ErrInvalidModel),
		errors.Is(err, identity.ErrNewPasswordTooShort),
		errors.Is(err, identity.ErrNewPasswordTooLong),
		errors.Is(err, identity.ErrCompromisedPassword),
		errors.Is(err, identity.ErrPasswordReuse),
		errors.Is(err, identity.ErrPasswordChangeNotRequired):
		return identity.SecurityReasonValidation
	case errors.Is(err, identity.ErrAuthenticationUnavailable),
		errors.Is(err, identity.ErrInvitationUnavailable),
		errors.Is(err, identity.ErrRecoveryUnavailable),
		errors.Is(err, ErrIdentityDeliveryOffline):
		return identity.SecurityReasonUnavailable
	default:
		return identity.SecurityReasonUnexpected
	}
}

func directPeerIP(r *http.Request) string {
	value := r.RemoteAddr
	if host, _, err := net.SplitHostPort(value); err == nil {
		value = host
	}
	address, err := netip.ParseAddr(value)
	if err != nil {
		return ""
	}
	return address.Unmap().String()
}

func userResponse(user identity.User) map[string]any {
	response := map[string]any{
		"id": string(user.ID), "email": user.Email, "status": string(user.Status),
		"createdAt": user.CreatedAt, "updatedAt": user.UpdatedAt,
	}
	if user.EmailVerifiedAt != nil {
		response["emailVerifiedAt"] = *user.EmailVerifiedAt
	}
	return response
}

func writeAccepted(w http.ResponseWriter) {
	WriteSuccess(w, http.StatusAccepted, map[string]bool{"accepted": true})
}
