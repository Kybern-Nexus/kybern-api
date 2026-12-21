package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
)

type learningHistoryStub struct {
	calls int
	actor academy.UserID
	err   error
}

func (s *learningHistoryStub) Mine(_ context.Context, a academy.UserID, _ academy.EnrollmentID, l, o int) (academy.HistoricalLearning, error) {
	s.calls++
	s.actor = a
	return academy.HistoricalLearning{Items: []academy.HistoricalSession{{ID: "d5000000-0000-4000-8000-000000000001", Title: "Historical class", Recordings: []academy.HistoricalRecording{}}}, Limit: l, Offset: o}, s.err
}
func TestHistoricalLearningHTTP(t *testing.T) {
	api := newAcademyAPIForTest(t, &academyAPIStub{})
	stub := &learningHistoryStub{}
	if err := api.ConfigureLearningHistory(stub); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mux)
	defer server.Close()
	path := server.URL + "/v1/academy/enrollments/d5000000-0000-4000-8000-000000000006/history/sessions"
	get := func(auth bool, query string, want int) {
		t.Helper()
		req, _ := http.NewRequest("GET", path+query, nil)
		if auth {
			req.AddCookie(&http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret})
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("HTTP status %d want %d", res.StatusCode, want)
		}
		if !strings.Contains(res.Header.Get("Cache-Control"), "no-store") {
			t.Fatal("private history cacheable")
		}
	}
	get(false, "", 401)
	if stub.calls != 0 {
		t.Fatal("anonymous reached data service")
	}
	get(true, "", 200)
	if stub.actor != academyAPIUserID {
		t.Fatal("actor not from verified session")
	}
	get(true, "?limit=invalid", 400)
	stub.err = academy.ErrEnrollmentNotFound
	get(true, "", 404)
}
