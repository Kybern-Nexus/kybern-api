package httpapi

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultProductionSessionCookieName   = "__Host-kybern_session"
	DefaultLocalSessionCookieName        = "kybern_local_session"
	DefaultProductionApplicantCookieName = "__Host-kybern_application"
	DefaultLocalApplicantCookieName      = "kybern_local_application"
	CSRFHeaderName                       = "X-CSRF-Token"

	encodedBrowserSecretLength = 43
	maximumTrustedOrigins      = 64
)

var (
	ErrInvalidBrowserPolicy   = errors.New("invalid Gateway browser policy")
	ErrMissingSessionCookie   = errors.New("session cookie is missing")
	ErrInvalidSessionCookie   = errors.New("session cookie is invalid")
	ErrUntrustedBrowserOrigin = errors.New("browser origin is not trusted")
	ErrMissingCSRFToken       = errors.New("CSRF token is missing")
	ErrInvalidCSRFToken       = errors.New("CSRF token is invalid")
)

type BrowserPolicyConfig struct {
	Environment       string
	SessionCookie     string
	SecureCookie      bool
	SameSite          string
	TrustedOrigins    []string
	AppOrigins        map[string]string
	RequireAppSession bool
}

type BrowserPolicy struct {
	sessionCookie     string
	secureCookie      bool
	sameSite          http.SameSite
	trustedOrigins    map[string]struct{}
	appOrigins        map[string]string
	requireAppSession bool
}

func NewBrowserPolicy(config BrowserPolicyConfig) (*BrowserPolicy, error) {
	environment := strings.ToLower(strings.TrimSpace(config.Environment))
	if environment == "" {
		return nil, browserPolicyField("environment", "is required")
	}
	if !validCookieName(config.SessionCookie) {
		return nil, browserPolicyField("session_cookie", "is not a valid cookie name")
	}
	if environment == "production" {
		if !config.SecureCookie {
			return nil, browserPolicyField(
				"secure_cookie",
				"must be enabled in production",
			)
		}
		if !strings.HasPrefix(config.SessionCookie, "__Host-") {
			return nil, browserPolicyField(
				"session_cookie",
				"must use the __Host- prefix in production",
			)
		}
	} else if !config.SecureCookie && strings.HasPrefix(config.SessionCookie, "__Host-") {
		return nil, browserPolicyField(
			"session_cookie",
			"must use a distinct local name when Secure is disabled",
		)
	}

	sameSite, err := parseSameSite(config.SameSite)
	if err != nil {
		return nil, err
	}
	if len(config.TrustedOrigins) == 0 {
		return nil, browserPolicyField("trusted_origins", "requires at least one origin")
	}
	if len(config.TrustedOrigins) > maximumTrustedOrigins {
		return nil, browserPolicyField("trusted_origins", "contains too many origins")
	}
	trustedOrigins := make(map[string]struct{}, len(config.TrustedOrigins))
	for _, configured := range config.TrustedOrigins {
		origin, normalizeErr := normalizeOrigin(configured)
		if normalizeErr != nil {
			return nil, normalizeErr
		}
		if environment == "production" && !strings.HasPrefix(origin, "https://") {
			return nil, browserPolicyField(
				"trusted_origins",
				"must contain only HTTPS origins in production",
			)
		}
		if _, duplicate := trustedOrigins[origin]; duplicate {
			return nil, browserPolicyField("trusted_origins", "contains a duplicate origin")
		}
		trustedOrigins[origin] = struct{}{}
	}

	appOrigins := make(map[string]string)
	for configured, app := range config.AppOrigins {
		origin, err := normalizeOrigin(configured)
		if err != nil || (app != "admin" && app != "academy") {
			return nil, browserPolicyField("app_origins", "must map exact origins to admin or academy")
		}
		if existing, exists := appOrigins[origin]; exists && existing != app {
			return nil, browserPolicyField("app_origins", "an origin cannot belong to both apps")
		}
		if _, trusted := trustedOrigins[origin]; trusted {
			appOrigins[origin] = app
		}
	}
	if config.RequireAppSession && len(appOrigins) == 0 {
		return nil, browserPolicyField("app_origins", "requires a trusted app origin")
	}

	return &BrowserPolicy{
		sessionCookie:     config.SessionCookie,
		secureCookie:      config.SecureCookie,
		sameSite:          sameSite,
		trustedOrigins:    trustedOrigins,
		appOrigins:        appOrigins,
		requireAppSession: config.RequireAppSession,
	}, nil
}

func (policy *BrowserPolicy) WriteSessionCookie(
	w http.ResponseWriter,
	secret string,
	issuedAt time.Time,
	absoluteExpiresAt time.Time,
	requests ...*http.Request,
) error {
	if err := policy.available(); err != nil {
		return err
	}
	if !validBrowserSecret(secret) {
		return ErrInvalidSessionCookie
	}
	if issuedAt.IsZero() || !absoluteExpiresAt.After(issuedAt) {
		return browserPolicyField(
			"session_cookie_expiry",
			"must follow a non-zero issue time",
		)
	}
	remainingSeconds := math.Ceil(absoluteExpiresAt.Sub(issuedAt).Seconds())
	if remainingSeconds < 1 || remainingSeconds > math.MaxInt32 {
		return browserPolicyField("session_cookie_expiry", "is outside the supported range")
	}

	name, err := policy.sessionCookieForRequest(firstRequest(requests))
	if err != nil {
		return err
	}

	w.Header().Set("Cache-Control", "no-store")
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    secret,
		Path:     "/",
		Expires:  absoluteExpiresAt.UTC(),
		MaxAge:   int(remainingSeconds),
		Secure:   policy.secureCookie,
		HttpOnly: true,
		SameSite: policy.sameSite,
	})
	return nil
}

func (policy *BrowserPolicy) ClearSessionCookie(w http.ResponseWriter, requests ...*http.Request) error {
	if err := policy.available(); err != nil {
		return err
	}
	name, err := policy.sessionCookieForRequest(firstRequest(requests))
	if err != nil {
		return err
	}

	w.Header().Set("Cache-Control", "no-store")
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(1, 0).UTC(),
		MaxAge:   -1,
		Secure:   policy.secureCookie,
		HttpOnly: true,
		SameSite: policy.sameSite,
	})
	return nil
}

func (policy *BrowserPolicy) ReadSessionSecret(
	r *http.Request,
) (string, error) {
	if err := policy.available(); err != nil {
		return "", err
	}
	if r == nil {
		return "", ErrMissingSessionCookie
	}
	name, err := policy.sessionCookieForRequest(r)
	if err != nil {
		return "", err
	}
	var value string
	matches := 0
	for _, cookie := range r.Cookies() {
		if cookie.Name != name {
			continue
		}
		matches++
		value = cookie.Value
	}
	if matches == 0 {
		return "", ErrMissingSessionCookie
	}
	if matches != 1 || !validBrowserSecret(value) {
		return "", ErrInvalidSessionCookie
	}
	return value, nil
}

func (policy *BrowserPolicy) WriteApplicantSessionCookie(w http.ResponseWriter, secret string, issuedAt, expiresAt time.Time, requests ...*http.Request) error {
	if err := policy.available(); err != nil {
		return err
	}
	if err := policy.requireAcademyRequest(firstRequest(requests)); err != nil {
		return err
	}

	if !validBrowserSecret(secret) || issuedAt.IsZero() || !expiresAt.After(issuedAt) {
		return ErrInvalidSessionCookie
	}
	remaining := math.Ceil(expiresAt.Sub(issuedAt).Seconds())
	if remaining < 1 || remaining > math.MaxInt32 {
		return ErrInvalidSessionCookie
	}
	http.SetCookie(w, &http.Cookie{Name: policy.applicantCookieName(), Value: secret, Path: "/", Expires: expiresAt.UTC(), MaxAge: int(remaining), Secure: policy.secureCookie, HttpOnly: true, SameSite: policy.sameSite})
	return nil
}

func (policy *BrowserPolicy) ReadApplicantSessionSecret(r *http.Request) (string, error) {
	if err := policy.available(); err != nil {
		return "", err
	}
	if r == nil {
		return "", ErrMissingSessionCookie
	}
	if err := policy.requireAcademyRequest(r); err != nil {
		return "", err
	}
	name, value, matches := policy.applicantCookieName(), "", 0
	for _, cookie := range r.Cookies() {
		if cookie.Name == name {
			matches++
			value = cookie.Value
		}
	}
	if matches == 0 {
		return "", ErrMissingSessionCookie
	}
	if matches != 1 || !validBrowserSecret(value) {
		return "", ErrInvalidSessionCookie
	}
	return value, nil
}

func (policy *BrowserPolicy) ClearApplicantSessionCookie(w http.ResponseWriter, requests ...*http.Request) error {
	if err := policy.available(); err != nil {
		return err
	}
	if err := policy.requireAcademyRequest(firstRequest(requests)); err != nil {
		return err
	}

	http.SetCookie(w, &http.Cookie{Name: policy.applicantCookieName(), Value: "", Path: "/", Expires: time.Unix(1, 0).UTC(), MaxAge: -1, Secure: policy.secureCookie, HttpOnly: true, SameSite: policy.sameSite})
	return nil
}

func (policy *BrowserPolicy) applicantCookieName() string {
	if strings.HasPrefix(policy.sessionCookie, "__Host-") {
		return DefaultProductionApplicantCookieName
	}
	return DefaultLocalApplicantCookieName
}

// ValidateBrowserMutation enforces the session-bound synchronizer-token
// policy after session verification has provided the expected CSRF secret.
// Safe methods pass without requiring a token and must remain read-only.
func (policy *BrowserPolicy) ValidateBrowserMutation(
	r *http.Request,
	expectedCSRFSecret string,
) error {
	provided, err := policy.ReadBrowserMutationCSRF(r)
	if err != nil {
		return err
	}
	if provided == "" {
		return nil
	}
	if !validBrowserSecret(expectedCSRFSecret) {
		return ErrInvalidCSRFToken
	}
	if subtle.ConstantTimeCompare(
		[]byte(provided),
		[]byte(expectedCSRFSecret),
	) != 1 {
		return ErrInvalidCSRFToken
	}
	return nil
}

// ReadBrowserMutationCSRF validates the browser-origin requirements and
// returns the submitted synchronizer token. Identity performs the digest
// comparison so the Gateway never receives a durable CSRF digest.
func (policy *BrowserPolicy) ReadBrowserMutationCSRF(
	r *http.Request,
) (string, error) {
	if err := policy.available(); err != nil {
		return "", err
	}
	if r == nil {
		return "", ErrUntrustedBrowserOrigin
	}
	if safeHTTPMethod(r.Method) {
		return "", nil
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return "", ErrUntrustedBrowserOrigin
	}
	origin, present := browserRequestOrigin(r)
	if !present || !policy.trustsRequestOrigin(r, origin) {
		return "", ErrUntrustedBrowserOrigin
	}
	providedValues := r.Header.Values(CSRFHeaderName)
	if len(providedValues) == 0 || strings.TrimSpace(providedValues[0]) == "" {
		return "", ErrMissingCSRFToken
	}
	if len(providedValues) != 1 || !validBrowserSecret(providedValues[0]) {
		return "", ErrInvalidCSRFToken
	}
	return providedValues[0], nil
}

func (policy *BrowserPolicy) CORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		appendVary(w.Header(), "Origin")
		origin, present := browserRequestOrigin(r)
		if !present && len(r.Header.Values("Origin")) == 0 {
			next.ServeHTTP(w, r)
			return
		}
		trustedOrigin, trusted := policy.trustedRequestOrigin(r, origin)
		if !present || !trusted {
			writeBrowserPolicyDenied(w, ErrorCodeOriginDenied)
			return
		}

		w.Header().Set("Access-Control-Allow-Origin", trustedOrigin)
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set(
			"Access-Control-Expose-Headers",
			"X-Request-ID, X-RateLimit-Limit, X-RateLimit-Remaining, X-RateLimit-Reset, Retry-After, ETag, Cache-Status",
		)
		if !isCORSPreflight(r) {
			next.ServeHTTP(w, r)
			return
		}
		appendVary(w.Header(), "Access-Control-Request-Method")
		appendVary(w.Header(), "Access-Control-Request-Headers")
		if !allowedCORSMethod(r.Header.Get("Access-Control-Request-Method")) ||
			!allowedCORSHeaders(r.Header.Get("Access-Control-Request-Headers")) {
			writeBrowserPolicyDenied(w, ErrorCodeCORSPreflightDenied)
			return
		}
		w.Header().Set(
			"Access-Control-Allow-Methods",
			"GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS",
		)
		w.Header().Set(
			"Access-Control-Allow-Headers",
			"Content-Type, Idempotency-Key, If-None-Match, X-CSRF-Token, X-Request-ID, traceparent, tracestate, baggage",
		)
		w.Header().Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
	})
}

func (policy *BrowserPolicy) trustsOrigin(value string) bool {
	_, trusted := policy.trustedOrigin(value)
	return trusted
}

func (policy *BrowserPolicy) trustsRequestOrigin(r *http.Request, value string) bool {
	_, trusted := policy.trustedRequestOrigin(r, value)
	return trusted
}

func (policy *BrowserPolicy) trustedRequestOrigin(
	r *http.Request,
	value string,
) (string, bool) {
	origin, trusted := policy.trustedOrigin(value)
	if trusted || r == nil || r.Host == "" {
		return origin, trusted
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	requestOrigin, err := normalizeOrigin(scheme + "://" + r.Host)
	if err != nil {
		return origin, false
	}
	return origin, origin == requestOrigin
}

func (policy *BrowserPolicy) trustedOrigin(value string) (string, bool) {
	origin, err := normalizeOrigin(value)
	if err != nil {
		return "", false
	}
	_, trusted := policy.trustedOrigins[origin]
	return origin, trusted
}

func (policy *BrowserPolicy) available() error {
	if policy == nil || policy.sessionCookie == "" || len(policy.trustedOrigins) == 0 {
		return ErrInvalidBrowserPolicy
	}
	return nil
}

func parseSameSite(value string) (http.SameSite, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "lax":
		return http.SameSiteLaxMode, nil
	case "strict":
		return http.SameSiteStrictMode, nil
	default:
		return 0, browserPolicyField(
			"same_site",
			"must be Lax or Strict; None requires an architecture review",
		)
	}
}

func normalizeOrigin(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || value == "*" || strings.EqualFold(value, "null") {
		return "", browserPolicyField("trusted_origins", "contains an invalid origin")
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Opaque != "" || parsed.User != nil ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Hostname() == "" ||
		(parsed.EscapedPath() != "" && parsed.EscapedPath() != "/") ||
		parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", browserPolicyField("trusted_origins", "contains an invalid origin")
	}

	scheme := strings.ToLower(parsed.Scheme)
	hostname := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	host := hostname
	if strings.Contains(hostname, ":") {
		host = "[" + hostname + "]"
	}
	if port != "" {
		host = net.JoinHostPort(hostname, port)
	}
	return scheme + "://" + host, nil
}

func validBrowserSecret(value string) bool {
	if len(value) != encodedBrowserSecretLength {
		return false
	}
	for _, character := range value {
		if character >= 'a' && character <= 'z' ||
			character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' ||
			character == '-' || character == '_' {
			continue
		}
		return false
	}
	return true
}

func validCookieName(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character < 0x21 || character > 0x7e ||
			strings.ContainsRune("()<>@,;:\\\"/[]?={} ", character) {
			return false
		}
	}
	return true
}

func safeHTTPMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead ||
		method == http.MethodOptions
}

func isCORSPreflight(r *http.Request) bool {
	return r.Method == http.MethodOptions &&
		r.Header.Get("Access-Control-Request-Method") != ""
}

func browserRequestOrigin(r *http.Request) (string, bool) {
	values := r.Header.Values("Origin")
	if len(values) != 1 || strings.TrimSpace(values[0]) == "" {
		return "", false
	}
	return values[0], true
}

func allowedCORSMethod(method string) bool {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case http.MethodGet,
		http.MethodHead,
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
		http.MethodOptions:
		return true
	default:
		return false
	}
}

func allowedCORSHeaders(value string) bool {
	if strings.TrimSpace(value) == "" {
		return true
	}
	allowed := map[string]struct{}{
		"content-type":    {},
		"idempotency-key": {},
		"x-csrf-token":    {},
		"x-request-id":    {},
		"traceparent":     {},
		"tracestate":      {},
		"baggage":         {},
	}
	for _, header := range strings.Split(value, ",") {
		if _, ok := allowed[strings.ToLower(strings.TrimSpace(header))]; !ok {
			return false
		}
	}
	return true
}

func appendVary(header http.Header, value string) {
	for _, existing := range header.Values("Vary") {
		for _, item := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(item), value) {
				return
			}
		}
	}
	header.Add("Vary", value)
}

func writeBrowserPolicyDenied(w http.ResponseWriter, code string) {
	WriteError(w, http.StatusForbidden, APIError{
		Code:    code,
		Message: "The browser request is not allowed by Gateway security policy.",
	})
}

func browserPolicyField(field string, reason string) error {
	return fmt.Errorf("%w: %s %s", ErrInvalidBrowserPolicy, field, reason)
}

// ValidateTokenRecoveryOrigin is stricter than CORS: even safe token reads need
// an explicit trusted Origin. Navigation and untrusted sibling origins fail closed.
func (policy *BrowserPolicy) ValidateTokenRecoveryOrigin(r *http.Request) error {
	if err := policy.available(); err != nil {
		return err
	}
	if r == nil || r.Header.Get("Sec-Fetch-Site") == "cross-site" || len(r.Header.Values("Origin")) != 1 {
		return ErrUntrustedBrowserOrigin
	}
	origin := r.Header.Get("Origin")
	if !policy.trustsRequestOrigin(r, origin) {
		return ErrUntrustedBrowserOrigin
	}
	return nil
}

func firstRequest(requests []*http.Request) *http.Request {
	if len(requests) == 0 {
		return nil
	}
	return requests[0]
}
func (policy *BrowserPolicy) requestApp(r *http.Request) (string, error) {
	if !policy.requireAppSession {
		return "", nil
	}
	if r == nil {
		return "", ErrUntrustedBrowserOrigin
	}
	origin, present := browserRequestOrigin(r)
	if !present {
		return "", ErrUntrustedBrowserOrigin
	}
	normalized, err := normalizeOrigin(origin)
	if err != nil {
		return "", ErrUntrustedBrowserOrigin
	}
	app, exists := policy.appOrigins[normalized]
	if !exists {
		return "", ErrUntrustedBrowserOrigin
	}
	return app, nil
}
func (policy *BrowserPolicy) sessionCookieForRequest(r *http.Request) (string, error) {
	app, err := policy.requestApp(r)
	if err != nil {
		return "", err
	}
	if app == "" {
		return policy.sessionCookie, nil
	}
	return policy.sessionCookie + "_" + app, nil
}
func (policy *BrowserPolicy) requireAcademyRequest(r *http.Request) error {
	app, err := policy.requestApp(r)
	if err != nil {
		return err
	}
	if app != "" && app != "academy" {
		return ErrUntrustedBrowserOrigin
	}
	return nil
}
