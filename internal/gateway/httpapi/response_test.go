package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWriteSuccess(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	WriteSuccess(
		recorder,
		http.StatusCreated,
		map[string]string{"id": "resource-123"},
	)

	assertJSONResponse(
		t,
		recorder,
		http.StatusCreated,
		`{"data":{"id":"resource-123"}}`+"\n",
	)
}

func TestWriteSuccessWithMeta(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	WriteSuccessWithMeta(
		recorder,
		http.StatusOK,
		[]string{"first", "second"},
		map[string]int{"total": 2},
	)

	assertJSONResponse(
		t,
		recorder,
		http.StatusOK,
		`{"data":["first","second"],"meta":{"total":2}}`+"\n",
	)
}

func TestWriteSuccessPreservesNoContentSemantics(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	WriteSuccess(recorder, http.StatusNoContent, map[string]string{"ignored": "value"})

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", recorder.Code)
	}
	if recorder.Body.Len() != 0 {
		t.Errorf("body = %q, want empty", recorder.Body.String())
	}
}

func TestWriteError(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	WriteError(
		recorder,
		http.StatusBadRequest,
		APIError{
			Code:    "VALIDATION_FAILED",
			Message: "The request is invalid.",
			Details: map[string]string{"field": "is required"},
		},
	)

	assertJSONResponse(
		t,
		recorder,
		http.StatusBadRequest,
		`{"error":{"code":"VALIDATION_FAILED","message":"The request is invalid.","details":{"field":"is required"}}}`+"\n",
	)
}

func TestWriteEnvelopeFallsBackToInternalError(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	WriteSuccess(recorder, http.StatusOK, make(chan int))

	assertJSONResponse(
		t,
		recorder,
		http.StatusInternalServerError,
		`{"error":{"code":"INTERNAL_ERROR","message":"An unexpected error occurred."}}`+"\n",
	)
}

func assertJSONResponse(
	t *testing.T,
	recorder *httptest.ResponseRecorder,
	wantStatus int,
	wantBody string,
) {
	t.Helper()

	if recorder.Code != wantStatus {
		t.Errorf("status = %d, want %d", recorder.Code, wantStatus)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if got := recorder.Body.String(); got != wantBody {
		t.Errorf("body = %q, want %q", got, wantBody)
	}
}
