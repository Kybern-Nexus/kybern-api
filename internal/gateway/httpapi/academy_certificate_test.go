package httpapi

import (
	"context"
	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"net/http"
	"strings"
	"testing"
	"time"
)

type certificateAPIStub struct {
	actor      academy.UserID
	enrollment academy.EnrollmentID
	calls      int
	err        error
}

func (s *certificateAPIStub) Mine(_ context.Context, actor academy.UserID, enrollment academy.EnrollmentID) (academy.Certificate, error) {
	s.actor, s.enrollment = actor, enrollment
	return s.Verify(context.Background(), "c1000000-0000-4000-8000-000000000001")
}
func (s *certificateAPIStub) Verify(_ context.Context, id string) (academy.Certificate, error) {
	s.calls++
	return academy.Certificate{ID: id, GraduateName: "Tomi Adeyemi", CourseName: "Cloud Engineering", AwardedAt: time.Now().UTC()}, s.err
}
func TestCertificateHTTPPrivacyOwnershipAndDownload(t *testing.T) {
	api := newAcademyAPIForTest(t, &academyAPIStub{})
	stub := &certificateAPIStub{}
	if err := api.ConfigureCertificates(stub); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	path := "/v1/academy/enrollments/c2000000-0000-4000-8000-000000000001/certificate"
	res := serveContentRequest(mux, "GET", path, "", nil, "")
	if res.Code != 401 || stub.calls != 0 {
		t.Fatalf("anonymous: %d", res.Code)
	}
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}
	res = serveContentRequest(mux, "GET", path, "", cookie, "")
	if res.Code != 200 || stub.actor != academyAPIUserID || stub.enrollment != "c2000000-0000-4000-8000-000000000001" || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("owner: %d %s actor=%s", res.Code, res.Body.String(), stub.actor)
	}
	res = serveContentRequest(mux, "GET", path+"/pdf", "", cookie, "")
	if res.Code != 200 || res.Header().Get("Content-Type") != "application/pdf" || !strings.HasPrefix(res.Body.String(), "%PDF-") || !strings.Contains(res.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("download: %d", res.Code)
	}
	res = serveContentRequest(mux, "GET", "/v1/academy/certificates/c1000000-0000-4000-8000-000000000001/verify", "", nil, "")
	if res.Code != 200 || strings.Contains(res.Body.String(), "userId") || strings.Contains(res.Body.String(), "enrollmentId") {
		t.Fatalf("public: %d %s", res.Code, res.Body.String())
	}
	stub.err = academy.ErrCapstoneNotFound
	res = serveContentRequest(mux, "GET", path, "", cookie, "")
	if res.Code != 404 {
		t.Fatalf("missing: %d", res.Code)
	}
	res = serveContentRequest(mux, "DELETE", path, "", cookie, "")
	if res.Code != 405 {
		t.Fatalf("method: %d", res.Code)
	}
}
