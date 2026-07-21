package httpapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServerServesOpenAPIContract(t *testing.T) {
	t.Parallel()

	server := NewServer(8080, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	recorder := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(
		recorder,
		httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil),
	)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/yaml" {
		t.Errorf("Content-Type = %q, want application/yaml", got)
	}
	if !strings.HasPrefix(recorder.Body.String(), "openapi: 3.1.2\n") {
		t.Errorf("body does not contain the OpenAPI 3.1.2 contract")
	}
	if recorder.Header().Get("X-Request-ID") == "" {
		t.Error("X-Request-ID is empty")
	}
}

func TestServerServesSwaggerUI(t *testing.T) {
	t.Parallel()

	server := NewServer(8080, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	recorder := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(
		recorder,
		httptest.NewRequest(http.MethodGet, "/docs", nil),
	)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if got := recorder.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q, want text/html; charset=utf-8", got)
	}
	body := recorder.Body.String()
	for _, want := range []string{"SwaggerUIBundle", `url: "/openapi.yaml"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
}

func TestDocumentationRoutesRejectUnsupportedMethods(t *testing.T) {
	t.Parallel()

	server := NewServer(8080, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	for _, path := range []string{"/openapi.yaml", "/docs"} {
		t.Run(path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			server.httpServer.Handler.ServeHTTP(
				recorder,
				httptest.NewRequest(http.MethodPost, path, nil),
			)

			assertJSONResponse(
				t,
				recorder,
				http.StatusMethodNotAllowed,
				"{\"error\":{\"code\":\"METHOD_NOT_ALLOWED\",\"message\":\"The request method is not allowed for this resource.\"}}\n",
			)
			if got := recorder.Header().Get("Allow"); got != http.MethodGet {
				t.Errorf("Allow = %q, want GET", got)
			}
		})
	}
}
