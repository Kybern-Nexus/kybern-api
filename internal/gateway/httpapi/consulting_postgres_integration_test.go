package httpapi

import (
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/consulting"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestConsultingLeadHTTPAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	service, err := consulting.NewPostgreSQLLeadService(testDatabase.OpenPool(t))
	if err != nil {
		t.Fatal(err)
	}
	api, err := NewConsultingAPI(slog.Default(), service)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	key := consultingHTTPKey(0x51)
	body := `{"firstName":"Ada","lastName":"Lovelace","email":"Ada@Example.com","company":"Analytical Engines","role":"Founder","message":"We need help designing a reliable consulting platform."}`

	missingKey := serveConsultingRequest(mux, http.MethodPost, body, "")
	if missingKey.Code != http.StatusBadRequest || !strings.Contains(missingKey.Body.String(), "VALIDATION_FAILED") {
		t.Fatalf("missing key = %d %s", missingKey.Code, missingKey.Body.String())
	}
	created := serveConsultingRequest(mux, http.MethodPost, body, key)
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"status":"new"`) || !strings.Contains(created.Body.String(), `"replayed":false`) || strings.Contains(created.Body.String(), "example.com") {
		t.Fatalf("created = %d %s", created.Code, created.Body.String())
	}
	if created.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", created.Header().Get("Cache-Control"))
	}
	replayed := serveConsultingRequest(mux, http.MethodPost, body, key)
	if replayed.Code != http.StatusOK || !strings.Contains(replayed.Body.String(), `"replayed":true`) {
		t.Fatalf("replayed = %d %s", replayed.Code, replayed.Body.String())
	}
	conflict := serveConsultingRequest(mux, http.MethodPost, strings.Replace(body, "reliable consulting", "secure consulting", 1), key)
	if conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), "IDEMPOTENCY_CONFLICT") {
		t.Fatalf("conflict = %d %s", conflict.Code, conflict.Body.String())
	}
	unknown := serveConsultingRequest(mux, http.MethodPost, strings.Replace(body, "}", `,"unexpected":true}`, 1), consultingHTTPKey(0x52))
	if unknown.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d %s", unknown.Code, unknown.Body.String())
	}
	oversized := serveConsultingRequest(mux, http.MethodPost, `{"firstName":"Ada","lastName":"Lovelace","email":"ada@example.com","message":"`+strings.Repeat("x", maximumConsultingRequestBytes)+`"}`, consultingHTTPKey(0x53))
	if oversized.Code != http.StatusBadRequest {
		t.Fatalf("oversized request = %d %s", oversized.Code, oversized.Body.String())
	}
	method := serveConsultingRequest(mux, http.MethodGet, "", "")
	if method.Code != http.StatusMethodNotAllowed || method.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("method = %d allow=%q %s", method.Code, method.Header().Get("Allow"), method.Body.String())
	}
}

func serveConsultingRequest(handler http.Handler, method, body, key string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "/v1/consulting/leads", strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		request.Header.Set(consultingIdempotencyHeader, key)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func consultingHTTPKey(value byte) string {
	raw := make([]byte, 32)
	for index := range raw {
		raw[index] = value
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}
