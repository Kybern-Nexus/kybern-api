package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
)

const (
	ErrorCodeInternal               = "INTERNAL_ERROR"
	ErrorCodeMethodNotAllowed       = "METHOD_NOT_ALLOWED"
	ErrorCodeNotFound               = "NOT_FOUND"
	ErrorCodeRateLimitExceeded      = "RATE_LIMIT_EXCEEDED"
	ErrorCodeRateLimitOffline       = "RATE_LIMIT_UNAVAILABLE"
	ErrorCodeServiceNotReady        = "SERVICE_NOT_READY"
	ErrorCodeOriginDenied           = "ORIGIN_DENIED"
	ErrorCodeCORSPreflightDenied    = "CORS_PREFLIGHT_DENIED"
	ErrorCodeAuthenticationRequired = "AUTHENTICATION_REQUIRED"
	ErrorCodeAuthenticationOffline  = "AUTHENTICATION_UNAVAILABLE"
)

type SuccessEnvelope struct {
	Data any `json:"data"`
	Meta any `json:"meta,omitempty"`
}

type ErrorEnvelope struct {
	Error APIError `json:"error"`
}

type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func WriteSuccess(w http.ResponseWriter, status int, data any) {
	WriteSuccessWithMeta(w, status, data, nil)
}

func WriteSuccessWithMeta(
	w http.ResponseWriter,
	status int,
	data any,
	meta any,
) {
	if status == http.StatusNoContent {
		w.WriteHeader(status)
		return
	}
	writeEnvelope(w, status, SuccessEnvelope{Data: data, Meta: meta})
}

func WriteError(w http.ResponseWriter, status int, apiError APIError) {
	writeEnvelope(w, status, ErrorEnvelope{Error: apiError})
}

func writeEnvelope(w http.ResponseWriter, status int, value any) {
	payload, err := json.Marshal(value)
	if err != nil {
		slog.Error("encode HTTP response", "error", err)
		status = http.StatusInternalServerError
		payload = []byte(
			`{"error":{"code":"INTERNAL_ERROR","message":"An unexpected error occurred."}}`,
		)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(append(payload, '\n')); err != nil {
		slog.Error("write HTTP response", "error", err)
	}
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	WriteError(
		w,
		http.StatusNotFound,
		APIError{
			Code:    ErrorCodeNotFound,
			Message: "The requested resource was not found.",
		},
	)
}

func methodNotAllowed(allowedMethods ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", strings.Join(allowedMethods, ", "))
		WriteError(
			w,
			http.StatusMethodNotAllowed,
			APIError{
				Code:    ErrorCodeMethodNotAllowed,
				Message: "The request method is not allowed for this resource.",
			},
		)
	}
}
