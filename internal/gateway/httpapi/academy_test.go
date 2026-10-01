package httpapi

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
)

const academyAPIUserID = academy.UserID("81000000-0000-4000-8000-000000000001")

func TestAcademyAPIRegistersSharedPathsAndPublicCatalog(t *testing.T) {
	stub := &academyAPIStub{cohorts: academy.PublicCatalogPage[academy.Cohort]{
		Items: []academy.Cohort{{ID: "82000000-0000-4000-8000-000000000001", Code: "cohort-two", Name: "Cohort Two", Status: academy.CohortStatusAcceptingApplications}}, Total: 1, Limit: 20,
	}}
	api := newAcademyAPIForTest(t, stub)
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/academy/cohorts", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"code":"cohort-two"`) || !strings.Contains(recorder.Body.String(), `"total":1`) {
		t.Fatalf("catalog response = %d %s", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/v1/academy/cohorts", nil))
	if recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("method response = %d Allow=%q", recorder.Code, recorder.Header().Get("Allow"))
	}
}

func TestAcademyAPICheckoutReturnsOnlyBrowserSafeProviderState(t *testing.T) {
	stub := &academyAPIStub{checkout: billing.PaymentInitialization{
		Payment:     billing.Payment{ID: "83000000-0000-4000-8000-000000000001"},
		Transaction: billing.Transaction{ID: "84000000-0000-4000-8000-000000000001", Amount: billing.Money{MinorUnits: 25_000_000, Currency: billing.CurrencyNGN}},
		Checkout:    billing.CheckoutSession{AuthorizationURL: "https://checkout.paystack.com/safe", AccessCode: "must-not-be-returned", Provider: billing.PaymentProviderPaystack},
	}}
	api := newAcademyAPIForTest(t, stub)
	request := httptest.NewRequest(http.MethodPost, "/v1/academy/applications/85000000-0000-4000-8000-000000000001/checkout", nil)
	request.SetPathValue("applicationID", "85000000-0000-4000-8000-000000000001")
	request = request.WithContext(gatewayauth.WithPrincipal(request.Context(), gatewayauth.Principal{UserID: string(academyAPIUserID), SessionID: sessionMiddlewareSessionID}))
	recorder := httptest.NewRecorder()
	api.initializeCheckout(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"amountMinor":25000000`) || !strings.Contains(recorder.Body.String(), `"authorizationUrl":"https://checkout.paystack.com/safe"`) {
		t.Fatalf("checkout response = %d %s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "must-not-be-returned") || stub.checkoutActor != academyAPIUserID {
		t.Fatalf("checkout leaked provider state or actor mismatch: %s actor=%s", recorder.Body.String(), stub.checkoutActor)
	}
}

func TestAcademyAPICoursePriceMustBePositiveBeforeDomainCall(t *testing.T) {
	stub := &academyAPIStub{}
	api := newAcademyAPIForTest(t, stub)
	request := httptest.NewRequest(http.MethodPost, "/v1/academy/cohorts/86000000-0000-4000-8000-000000000001/courses", strings.NewReader(`{"leadInstructorUserId":"87000000-0000-4000-8000-000000000001","code":"devops","name":"DevOps","description":"","tuitionAmountMinor":0}`))
	request.Header.Set("Content-Type", "application/json")
	request.SetPathValue("cohortID", "86000000-0000-4000-8000-000000000001")
	request = request.WithContext(gatewayauth.WithPrincipal(request.Context(), gatewayauth.Principal{UserID: string(academyAPIUserID), SessionID: sessionMiddlewareSessionID}))
	recorder := httptest.NewRecorder()
	api.createCourse(recorder, request)
	if recorder.Code != http.StatusBadRequest || stub.createCourseCalls != 0 {
		t.Fatalf("response/calls = %d/%d: %s", recorder.Code, stub.createCourseCalls, recorder.Body.String())
	}
}

func TestAcademyAPIAllowsEmailVerifiedApplicantSessionWithIndependentCSRF(t *testing.T) {
	stub := &academyAPIStub{}
	api := newAcademyAPIForTest(t, stub)
	policy, err := testBrowserPolicy()
	if err != nil {
		t.Fatalf("testBrowserPolicy() error = %v", err)
	}
	access := &applicantAccessStub{principal: identity.ApplicantSessionPrincipal{SessionID: sessionMiddlewareSessionID, UserID: identity.UserID(academyAPIUserID)}}
	if err := api.ConfigureApplicantAccess(policy, access, nil); err != nil {
		t.Fatalf("ConfigureApplicantAccess() error = %v", err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/academy/applications/start", strings.NewReader(`{"cohortId":"82000000-0000-4000-8000-000000000001","courseId":"83000000-0000-4000-8000-000000000001"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://localhost:3000")
	request.Header.Set(CSRFHeaderName, testCSRFSecret)
	request.AddCookie(&http.Cookie{Name: DefaultLocalApplicantCookieName, Value: testSessionSecret})
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || access.secret != testSessionSecret || access.csrf != testCSRFSecret || !access.mutation || stub.startActor != academyAPIUserID {
		t.Fatalf("applicant response=%d %s access=%+v actor=%s", recorder.Code, recorder.Body.String(), access, stub.startActor)
	}
}

func TestAcademyAPIApplicantAccessResponsesAreNotCacheable(t *testing.T) {
	stub := &academyAPIStub{}
	api := newAcademyAPIForTest(t, stub)
	policy, err := testBrowserPolicy()
	if err != nil {
		t.Fatalf("testBrowserPolicy() error = %v", err)
	}
	if err := api.ConfigureApplicantAccess(
		policy, &applicantAccessStub{}, nil,
	); err != nil {
		t.Fatalf("ConfigureApplicantAccess() error = %v", err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	request := httptest.NewRequest(
		http.MethodPost, "/v1/academy/application-access/request",
		strings.NewReader(`{"email":"learner@example.com"}`),
	)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable ||
		recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf(
			"applicant access response = %d Cache-Control:%q body:%s",
			recorder.Code, recorder.Header().Get("Cache-Control"), recorder.Body.String(),
		)
	}
}

func TestAcademyAPI_ListMyEnrollments(t *testing.T) {
	enrollmentID := academy.EnrollmentID("88000000-0000-4000-8000-000000000001")
	cohortID := academy.CohortID("82000000-0000-4000-8000-000000000001")
	courseID := academy.CourseID("83000000-0000-4000-8000-000000000001")
	stub := &academyAPIStub{
		learnerEnrollments: []academy.LearnerEnrollment{
			{
				Enrollment: academy.Enrollment{
					ID:       enrollmentID,
					UserID:   academyAPIUserID,
					CohortID: cohortID,
					CourseID: courseID,
					Status:   academy.EnrollmentStatusActive,
				},
				Course: academy.Course{
					ID:          courseID,
					CohortID:    cohortID,
					Code:        "backend-engineering",
					Name:        "Backend Engineering",
					Description: "Comprehensive backend systems",
				},
				Cohort: academy.Cohort{
					ID:   cohortID,
					Code: "cohort-two",
					Name: "Cohort Two",
				},
			},
		},
	}
	api := newAcademyAPIForTest(t, stub)
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/v1/academy/enrollments/me", nil)
	request.AddCookie(&http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret})
	recorder := httptest.NewRecorder()

	mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, string(enrollmentID)) || !strings.Contains(body, "backend-engineering") || !strings.Contains(body, "Cohort Two") {
		t.Fatalf("unexpected response body: %s", body)
	}
}

func newAcademyAPIForTest(t *testing.T, stub *academyAPIStub) *AcademyAPI {

	t.Helper()
	var logs bytes.Buffer
	middleware := newTestSessionMiddleware(t, &logs, &sessionVerifierStub{principal: gatewayauth.Principal{UserID: string(academyAPIUserID), SessionID: sessionMiddlewareSessionID}})
	api, err := NewAcademyAPI(slog.New(slog.NewTextHandler(&logs, nil)), middleware, stub, stub, stub, stub)
	if err != nil {
		t.Fatalf("NewAcademyAPI() error = %v", err)
	}
	api.clock = func() time.Time { return time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC) }
	return api
}

type academyAPIStub struct {
	cohorts            academy.PublicCatalogPage[academy.Cohort]
	courses            academy.PublicCatalogPage[academy.Course]
	checkout           billing.PaymentInitialization
	learnerEnrollments []academy.LearnerEnrollment
	err                error
	checkoutActor      academy.UserID
	startActor         academy.UserID
	createCourseCalls  int
}

func (stub *academyAPIStub) ListPublicCohorts(context.Context, int, int, time.Time) (academy.PublicCatalogPage[academy.Cohort], error) {
	return stub.cohorts, stub.err
}
func (stub *academyAPIStub) ListPublicCourses(context.Context, academy.CohortID, int, int, time.Time) (academy.PublicCatalogPage[academy.Course], error) {
	return stub.courses, stub.err
}
func (stub *academyAPIStub) CreateCohort(context.Context, academy.CreateCohortInput) (academy.Cohort, error) {
	return academy.Cohort{}, stub.err
}
func (stub *academyAPIStub) CreateCourse(context.Context, academy.CreateCourseInput) (academy.Course, academy.CourseInstructorAssignment, error) {
	stub.createCourseCalls++
	return academy.Course{}, academy.CourseInstructorAssignment{}, stub.err
}
func (stub *academyAPIStub) CreateCurriculum(context.Context, academy.CreateCurriculumInput) (academy.CurriculumVersion, error) {
	return academy.CurriculumVersion{}, stub.err
}
func (stub *academyAPIStub) CloneCurriculum(context.Context, academy.CloneCurriculumInput) (academy.CurriculumVersion, error) {
	return academy.CurriculumVersion{}, stub.err
}
func (stub *academyAPIStub) SubmitCurriculum(context.Context, academy.CurriculumMutationInput) (academy.CurriculumVersion, error) {
	return academy.CurriculumVersion{}, stub.err
}
func (stub *academyAPIStub) RequestCurriculumChanges(context.Context, academy.RequestCurriculumChangesInput) (academy.CurriculumVersion, academy.CurriculumReview, error) {
	return academy.CurriculumVersion{}, academy.CurriculumReview{}, stub.err
}
func (stub *academyAPIStub) ApproveCurriculum(context.Context, academy.CurriculumMutationInput) (academy.CurriculumVersion, academy.CurriculumReview, error) {
	return academy.CurriculumVersion{}, academy.CurriculumReview{}, stub.err
}
func (stub *academyAPIStub) PublishCourse(context.Context, academy.CourseCurriculumInput) (academy.Course, error) {
	return academy.Course{}, stub.err
}
func (stub *academyAPIStub) OpenCohortApplications(context.Context, academy.CohortMutationInput) (academy.Cohort, error) {
	return academy.Cohort{}, stub.err
}

func (stub *academyAPIStub) StartOrResumeApplication(_ context.Context, input academy.StartOrResumeApplicationInput) (academy.ApplicationProgress, error) {
	stub.startActor = input.ApplicantID
	return academy.ApplicationProgress{}, stub.err
}
func (stub *academyAPIStub) GetApplicationProgress(context.Context, academy.UserID, academy.CourseID) (academy.ApplicationProgress, error) {
	return academy.ApplicationProgress{}, stub.err
}
func (stub *academyAPIStub) SaveApplicationDraft(context.Context, academy.SaveApplicationDraftInput) (academy.ApplicationProgress, error) {
	return academy.ApplicationProgress{}, stub.err
}
func (stub *academyAPIStub) SubmitApplicationForPayment(context.Context, academy.ApplicationMutationInput) (academy.ApplicationSubmission, error) {
	return academy.ApplicationSubmission{}, stub.err
}
func (stub *academyAPIStub) RenewApplication(context.Context, academy.ApplicationMutationInput) (academy.Application, academy.SeatReservation, error) {
	return academy.Application{}, academy.SeatReservation{}, stub.err
}
func (stub *academyAPIStub) WithdrawApplication(context.Context, academy.ApplicationMutationInput) (academy.Application, error) {
	return academy.Application{}, stub.err
}
func (stub *academyAPIStub) Initialize(_ context.Context, actor academy.UserID, _ academy.ApplicationID) (billing.PaymentInitialization, error) {
	stub.checkoutActor = actor
	return stub.checkout, stub.err
}
func (stub *academyAPIStub) InitializeInstallment(_ context.Context, actor academy.UserID, _ academy.EnrollmentID) (billing.PaymentInitialization, error) {
	stub.checkoutActor = actor
	return stub.checkout, stub.err
}
func (stub *academyAPIStub) ListLearnerEnrollments(context.Context, academy.UserID, int) ([]academy.LearnerEnrollment, error) {
	return stub.learnerEnrollments, stub.err
}

type applicantAccessStub struct {
	principal identity.ApplicantSessionPrincipal
	secret    string
	csrf      string
	mutation  bool
	err       error
}

func (stub *applicantAccessStub) RequestVerification(context.Context, string) (*identity.ApplicantAccessDelivery, error) {
	return nil, stub.err
}
func (stub *applicantAccessStub) Confirm(context.Context, string) (identity.CreatedApplicantSession, error) {
	return identity.CreatedApplicantSession{}, stub.err
}
func (stub *applicantAccessStub) Verify(_ context.Context, secret, csrf string, mutation bool) (identity.ApplicantSessionPrincipal, error) {
	stub.secret, stub.csrf, stub.mutation = secret, csrf, mutation
	return stub.principal, stub.err
}
func (stub *applicantAccessStub) Revoke(context.Context, string) error { return stub.err }
