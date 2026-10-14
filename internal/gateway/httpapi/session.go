package httpapi

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
)

var ErrInvalidSessionMiddleware = errors.New(
	"invalid Gateway session middleware",
)

// SessionMiddleware authenticates only routes that explicitly opt in through
// Require. Public and operational routes therefore never depend on session
// storage merely because a browser happens to carry a stale cookie.
type SessionMiddleware struct {
	logger            *slog.Logger
	policy            *BrowserPolicy
	verifier          gatewayauth.SessionVerifier
	securityTelemetry IdentitySecurityTelemetry
}

func NewSessionMiddleware(
	logger *slog.Logger,
	policy *BrowserPolicy,
	verifier gatewayauth.SessionVerifier,
) (*SessionMiddleware, error) {
	switch {
	case logger == nil:
		return nil, sessionMiddlewareField("logger", "is required")
	case policy == nil:
		return nil, sessionMiddlewareField("browser_policy", "is required")
	case verifier == nil:
		return nil, sessionMiddlewareField("session_verifier", "is required")
	default:
		return &SessionMiddleware{
			logger:   logger,
			policy:   policy,
			verifier: verifier,
		}, nil
	}
}

// Require verifies the opaque session cookie and adds the minimal Gateway
// principal to the request context before the protected handler is called.
func (middleware *SessionMiddleware) Require(next http.Handler) http.Handler {
	return middleware.require(next, false, false, false)
}

// RequireMutation additionally enforces trusted-origin and session-bound CSRF
// validation before propagating the authenticated principal.
func (middleware *SessionMiddleware) RequireMutation(next http.Handler) http.Handler {
	return middleware.require(next, true, false, false)
}

// OptionalMutation allows an anonymous mutation when no session cookie is
// present. If a browser presents a cookie, the request must pass the same
// session, trusted-origin, and CSRF checks as every authenticated mutation;
// an invalid credential is never silently downgraded to a guest request.
func (middleware *SessionMiddleware) OptionalMutation(next http.Handler) http.Handler {
	return middleware.require(next, true, true, false)
}

func (middleware *SessionMiddleware) require(
	next http.Handler,
	mutation bool,
	optional bool,
	allowPasswordChange bool,
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		protectAuthenticatedResponse(w.Header())
		if middleware == nil || middleware.logger == nil ||
			middleware.policy == nil || middleware.verifier == nil || next == nil {
			WriteError(
				w,
				http.StatusServiceUnavailable,
				authenticationUnavailableError(),
			)
			return
		}

		rawSessionSecret, err := middleware.policy.ReadSessionSecret(r)
		switch {
		case errors.Is(err, ErrMissingSessionCookie):
			if optional {
				next.ServeHTTP(w, r)
				return
			}
			middleware.observeSecurity(r, false, "failure", "invalid_session")
			middleware.reject(w, r, false)
			return
		case errors.Is(err, ErrInvalidSessionCookie):
			middleware.observeSecurity(r, false, "failure", "invalid_session")
			middleware.reject(w, r, true)
			return
		case err != nil:
			middleware.unavailable(w, r, "read_cookie", err)
			return
		}

		var principal gatewayauth.Principal
		if mutation {
			rawCSRFSecret, csrfErr := middleware.policy.ReadBrowserMutationCSRF(r)
			switch {
			case errors.Is(csrfErr, ErrUntrustedBrowserOrigin):
				middleware.observeSecurity(r, true, "failure", "origin_denied")
				WriteError(w, http.StatusForbidden, APIError{
					Code: "ORIGIN_DENIED", Message: "The browser origin is not trusted.",
				})
				return
			case errors.Is(csrfErr, ErrMissingCSRFToken), errors.Is(csrfErr, ErrInvalidCSRFToken):
				middleware.observeSecurity(r, true, "failure", "csrf_missing")
				WriteError(w, http.StatusForbidden, APIError{
					Code: "CSRF_VALIDATION_FAILED", Message: "CSRF validation failed.",
				})
				return
			case csrfErr != nil:
				middleware.unavailable(w, r, "validate_csrf", csrfErr)
				return
			}
			principal, err = middleware.verifier.VerifyBrowserMutation(
				r.Context(), rawSessionSecret, rawCSRFSecret,
			)
		} else {
			principal, err = middleware.verifier.VerifySession(
				r.Context(), rawSessionSecret,
			)
		}
		switch {
		case errors.Is(err, gatewayauth.ErrInvalidCSRF):
			middleware.observeSecurity(r, true, "failure", "invalid_csrf")
			WriteError(w, http.StatusForbidden, APIError{
				Code: "CSRF_VALIDATION_FAILED", Message: "CSRF validation failed.",
			})
			return
		case errors.Is(err, gatewayauth.ErrMissingSession),
			errors.Is(err, gatewayauth.ErrInvalidSession):
			middleware.observeSecurity(r, mutation, "failure", "invalid_session")
			middleware.reject(w, r, true)
			return
		case err != nil:
			middleware.unavailable(w, r, "verify_session", err)
			return
		case !principal.Valid():
			middleware.unavailable(
				w,
				r,
				"invalid_principal",
				gatewayauth.ErrSessionVerificationUnavailable,
			)
			return
		}
		if principal.MustChangePassword && !allowPasswordChange {
			middleware.observeSecurity(r, mutation, "failure", "password_change_required")
			WriteError(w, http.StatusForbidden, APIError{Code: "PASSWORD_CHANGE_REQUIRED", Message: "Replace your temporary password before continuing."})
			return
		}
		middleware.observeSecurity(r, mutation, "success", "authenticated")

		ctx := gatewayauth.WithPrincipal(r.Context(), principal)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (middleware *SessionMiddleware) observeSecurity(
	r *http.Request,
	mutation bool,
	outcome string,
	reason string,
) {
	operation := "session_verify"
	if mutation {
		operation = "csrf_verify"
	}
	if middleware.securityTelemetry != nil {
		middleware.securityTelemetry.RecordIdentitySecurity(
			r.Context(), operation, outcome, reason,
		)
	}
	if outcome == "success" {
		return
	}
	attributes := append(
		requestLogAttributes(r),
		"operation", operation,
		"outcome", outcome,
		"reason", reason,
	)
	middleware.logger.Warn("identity security operation", attributes...)
}

func (middleware *SessionMiddleware) reject(
	w http.ResponseWriter,
	r *http.Request,
	clearCookie bool,
) {
	if clearCookie {
		if err := middleware.policy.ClearSessionCookie(w, r); err != nil {
			middleware.logger.Error(
				"clear rejected session cookie failed",
				append(requestLogAttributes(r), "error", err)...,
			)
		}
	}
	WriteError(
		w,
		http.StatusUnauthorized,
		APIError{
			Code:    ErrorCodeAuthenticationRequired,
			Message: "Authentication is required.",
		},
	)
}

func (middleware *SessionMiddleware) unavailable(
	w http.ResponseWriter,
	r *http.Request,
	operation string,
	err error,
) {
	middleware.logger.Error(
		"session authentication unavailable",
		append(
			requestLogAttributes(r),
			"operation", operation,
			"error", err,
		)...,
	)
	WriteError(
		w,
		http.StatusServiceUnavailable,
		authenticationUnavailableError(),
	)
}

func authenticationUnavailableError() APIError {
	return APIError{
		Code:    ErrorCodeAuthenticationOffline,
		Message: "Authentication is temporarily unavailable.",
	}
}

func protectAuthenticatedResponse(header http.Header) {
	header.Set("Cache-Control", "no-store")
	appendVary(header, "Cookie")
}

func sessionMiddlewareField(field string, message string) error {
	return fmt.Errorf("%w: %s %s", ErrInvalidSessionMiddleware, field, message)
}

// RequireSessionLifecycle permits session inspection while a temporary password
// is restricted. Product routes must use Require instead.
func (middleware *SessionMiddleware) RequireSessionLifecycle(next http.Handler) http.Handler {
	return middleware.require(next, false, false, true)
}

// RequireSessionLifecycleMutation retains origin and CSRF validation for password
// replacement, session renewal, and logout, including restricted sessions.
func (middleware *SessionMiddleware) RequireSessionLifecycleMutation(next http.Handler) http.Handler {
	return middleware.require(next, true, false, true)
}
