package httpapi

import (
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/gateway/ratelimit"
)

const (
	rateLimitHeaderLimit     = "X-RateLimit-Limit"
	rateLimitHeaderRemaining = "X-RateLimit-Remaining"
	rateLimitHeaderReset     = "X-RateLimit-Reset"
)

func rateLimit(
	logger *slog.Logger,
	limiter ratelimit.Limiter,
	policy ratelimit.Policy,
	next http.Handler,
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isOperationalProbe(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}

		decision, err := limiter.Allow(
			r.Context(),
			directPeerAddress(r),
			policy,
		)
		if err != nil {
			logger.Error(
				"rate limit check failed",
				"request_id", requestIDFromContext(r.Context()),
				"policy", policy.Name,
				"failure_mode", policy.FailureMode,
				"error", err,
			)
			if policy.FailureMode == ratelimit.FailOpen {
				next.ServeHTTP(w, r)
				return
			}
			writeJSON(
				w,
				http.StatusServiceUnavailable,
				map[string]any{
					"error": map[string]string{
						"code":    "RATE_LIMIT_UNAVAILABLE",
						"message": "Traffic policy is temporarily unavailable.",
					},
				},
			)
			return
		}

		setRateLimitHeaders(w.Header(), decision)
		if decision.Allowed {
			next.ServeHTTP(w, r)
			return
		}

		retryAfter := retryAfterSeconds(decision.ResetAt)
		w.Header().Set("Retry-After", strconv.FormatInt(retryAfter, 10))
		logger.Warn(
			"request rate limited",
			"request_id", requestIDFromContext(r.Context()),
			"policy", policy.Name,
			"retry_after_seconds", retryAfter,
		)
		writeJSON(
			w,
			http.StatusTooManyRequests,
			map[string]any{
				"error": map[string]string{
					"code":    "RATE_LIMIT_EXCEEDED",
					"message": "Too many requests. Retry later.",
				},
			},
		)
	})
}

func isOperationalProbe(path string) bool {
	return path == "/healthz" || path == "/readyz"
}

func directPeerAddress(r *http.Request) string {
	address := strings.TrimSpace(r.RemoteAddr)
	host, _, err := net.SplitHostPort(address)
	if err == nil && host != "" {
		return host
	}
	if address == "" {
		return "unknown"
	}
	return address
}

func setRateLimitHeaders(header http.Header, decision ratelimit.Decision) {
	header.Set(rateLimitHeaderLimit, strconv.Itoa(decision.Limit))
	header.Set(rateLimitHeaderRemaining, strconv.Itoa(decision.Remaining))
	header.Set(
		rateLimitHeaderReset,
		strconv.FormatInt(decision.ResetAt.Unix(), 10),
	)
}

func retryAfterSeconds(resetAt time.Time) int64 {
	seconds := int64(math.Ceil(time.Until(resetAt).Seconds()))
	if seconds < 1 {
		return 1
	}
	return seconds
}
