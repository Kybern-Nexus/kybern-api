package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/gateway/ratelimit"
	"go.opentelemetry.io/otel/trace"
)

type Server struct {
	httpServer *http.Server
}

type ReadinessChecker interface {
	Check(ctx context.Context) error
}

type DependencyCheck struct {
	Name     string
	Required bool
	Checker  ReadinessChecker
}

type Telemetry interface {
	WrapHTTPHandler(operation string, next http.Handler) http.Handler
	MetricsHandler() http.Handler
}

type Option func(*serverConfig)

type serverConfig struct {
	dependencies          []DependencyCheck
	rateLimiter           ratelimit.Limiter
	rateLimitPolicy       ratelimit.Policy
	telemetry             Telemetry
	browserPolicy         *BrowserPolicy
	identityAPI           *IdentityAPI
	billingAPI            *BillingAPI
	academyAPI            *AcademyAPI
	contentAPI            *ContentAPI
	blogAPI               *BlogAPI
	consultingAPI         *ConsultingAPI
	workforceAPI          *WorkforceAPI
	adminNotificationsAPI *AdminNotificationsAPI
}

func WithAdminNotificationsAPI(api *AdminNotificationsAPI) Option {
	return func(config *serverConfig) { config.adminNotificationsAPI = api }
}

func WithIdentityAPI(api *IdentityAPI) Option {
	return func(config *serverConfig) {
		config.identityAPI = api
	}
}

func WithBillingAPI(api *BillingAPI) Option {
	return func(config *serverConfig) { config.billingAPI = api }
}

func WithAcademyAPI(api *AcademyAPI) Option {
	return func(config *serverConfig) { config.academyAPI = api }
}

func WithContentAPI(api *ContentAPI) Option {
	return func(config *serverConfig) { config.contentAPI = api }
}

func WithBlogAPI(api *BlogAPI) Option {
	return func(config *serverConfig) { config.blogAPI = api }
}

func WithConsultingAPI(api *ConsultingAPI) Option {
	return func(config *serverConfig) { config.consultingAPI = api }
}

func WithWorkforceAPI(api *WorkforceAPI) Option {
	return func(config *serverConfig) { config.workforceAPI = api }
}

func WithDependencies(dependencies ...DependencyCheck) Option {
	return func(config *serverConfig) {
		config.dependencies = append(
			[]DependencyCheck(nil),
			dependencies...,
		)
	}
}

func WithRateLimiter(
	limiter ratelimit.Limiter,
	policy ratelimit.Policy,
) Option {
	return func(config *serverConfig) {
		config.rateLimiter = limiter
		config.rateLimitPolicy = policy
	}
}

func WithTelemetry(value Telemetry) Option {
	return func(config *serverConfig) {
		config.telemetry = value
	}
}

func WithBrowserPolicy(policy *BrowserPolicy) Option {
	return func(config *serverConfig) {
		config.browserPolicy = policy
	}
}

func NewServer(
	port int,
	logger *slog.Logger,
	options ...Option,
) *Server {
	config := serverConfig{}
	for _, option := range options {
		option(&config)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", health)
	mux.HandleFunc("/healthz", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("GET /readyz", ready(logger, config.dependencies...))
	mux.HandleFunc("/readyz", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("GET /openapi.yaml", openAPI)
	mux.HandleFunc("/openapi.yaml", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("GET /docs", swagger)
	mux.HandleFunc("/docs", methodNotAllowed(http.MethodGet))
	if config.telemetry != nil {
		mux.Handle("GET /metrics", config.telemetry.MetricsHandler())
		mux.HandleFunc("/metrics", methodNotAllowed(http.MethodGet))
	}
	if config.identityAPI != nil {
		if err := config.identityAPI.Register(mux); err != nil {
			logger.Error("Identity routes unavailable", "error", err)
		}
	}
	if config.billingAPI != nil {
		if err := config.billingAPI.Register(mux); err != nil {
			logger.Error("Billing routes unavailable", "error", err)
		}
	}
	if config.academyAPI != nil {
		if err := config.academyAPI.Register(mux); err != nil {
			logger.Error("Academy routes unavailable", "error", err)
		}
	}
	if config.contentAPI != nil {
		if err := config.contentAPI.Register(mux); err != nil {
			logger.Error("Content routes unavailable", "error", err)
		}
	}
	if config.blogAPI != nil {
		if err := config.blogAPI.Register(mux); err != nil {
			logger.Error("Content blog routes unavailable", "error", err)
		}
	}
	if config.consultingAPI != nil {
		if err := config.consultingAPI.Register(mux); err != nil {
			logger.Error("Consulting routes unavailable", "error", err)
		}
	}
	if config.workforceAPI != nil {
		if err := config.workforceAPI.Register(mux); err != nil {
			logger.Error("Workforce routes unavailable", "error", err)
		}
	}
	if config.adminNotificationsAPI != nil {
		if err := config.adminNotificationsAPI.Register(mux); err != nil {
			logger.Error("Admin notification routes unavailable", "error", err)
		}
	}
	mux.HandleFunc("/", notFound)

	var gatewayHandler http.Handler = mux
	if config.rateLimiter != nil {
		gatewayHandler = rateLimit(
			logger,
			config.rateLimiter,
			config.rateLimitPolicy,
			gatewayHandler,
		)
	}
	if config.browserPolicy != nil {
		gatewayHandler = config.browserPolicy.CORS(gatewayHandler)
	}
	var handler http.Handler = requestID(
		requestLogger(logger, recoverer(logger, gatewayHandler)),
	)
	if config.telemetry != nil {
		handler = config.telemetry.WrapHTTPHandler("api-gateway", handler)
	}

	return &Server{
		httpServer: &http.Server{
			Addr:              ":" + strconv.Itoa(port),
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
		},
	}
}

func (s *Server) ListenAndServe() error {
	err := s.httpServer.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpServer.Shutdown(ctx)
}

func health(w http.ResponseWriter, _ *http.Request) {
	WriteSuccess(w, http.StatusOK, map[string]string{"status": "ok"})
}

func ready(
	logger *slog.Logger,
	dependencies ...DependencyCheck,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		response := readinessResponse{
			Status:       "ready",
			Dependencies: make(map[string]string, len(dependencies)),
		}
		for _, result := range checkDependencies(ctx, dependencies) {
			if result.err == nil {
				response.Dependencies[result.name] = "available"
				continue
			}

			response.Dependencies[result.name] = "unavailable"
			logger.Warn(
				"dependency health check failed",
				append(
					requestLogAttributes(r),
					"dependency", result.name,
					"required", result.required,
					"error", result.err,
				)...,
			)
			if result.required {
				response.Status = "not_ready"
			} else if response.Status == "ready" {
				response.Status = "degraded"
			}
		}

		if response.Status == "not_ready" {
			WriteError(
				w,
				http.StatusServiceUnavailable,
				APIError{
					Code:    ErrorCodeServiceNotReady,
					Message: "Required dependencies are unavailable.",
					Details: response,
				},
			)
			return
		}
		WriteSuccess(w, http.StatusOK, response)
	}
}

type readinessResponse struct {
	Status       string            `json:"status"`
	Dependencies map[string]string `json:"dependencies,omitempty"`
}

type dependencyResult struct {
	name     string
	required bool
	err      error
}

func checkDependencies(
	ctx context.Context,
	dependencies []DependencyCheck,
) []dependencyResult {
	results := make(chan dependencyResult, len(dependencies))
	for _, dependency := range dependencies {
		dependency := dependency
		go func() {
			var err error
			if dependency.Checker == nil {
				err = errors.New("dependency checker is required")
			} else {
				err = dependency.Checker.Check(ctx)
			}
			results <- dependencyResult{
				name:     dependency.Name,
				required: dependency.Required,
				err:      err,
			}
		}()
	}

	checked := make([]dependencyResult, 0, len(dependencies))
	for range dependencies {
		checked = append(checked, <-results)
	}
	return checked
}

type contextKey string

const requestIDKey contextKey = "request_id"

func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			id = newRequestID()
		}

		w.Header().Set("X-Request-ID", id)
		ctx := context.WithValue(r.Context(), requestIDKey, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func requestLogger(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		startedAt := time.Now()
		next.ServeHTTP(w, r)
		attributes := append(
			requestLogAttributes(r),
			"method", r.Method,
			"path", r.URL.Path,
			"duration_ms", time.Since(startedAt).Milliseconds(),
		)
		logger.Info(
			"HTTP request",
			attributes...,
		)
	})
}

func recoverer(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.Error(
					"panic recovered",
					append(
						requestLogAttributes(r),
						"panic", recovered,
					)...,
				)
				WriteError(
					w,
					http.StatusInternalServerError,
					APIError{
						Code:    ErrorCodeInternal,
						Message: "An unexpected error occurred.",
					},
				)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func requestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

func requestLogAttributes(r *http.Request) []any {
	attributes := []any{
		"request_id", requestIDFromContext(r.Context()),
	}
	spanContext := trace.SpanContextFromContext(r.Context())
	if spanContext.IsValid() {
		attributes = append(
			attributes,
			"trace_id", spanContext.TraceID().String(),
			"span_id", spanContext.SpanID().String(),
		)
	}
	return attributes
}

func newRequestID() string {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(bytes[:])
}
