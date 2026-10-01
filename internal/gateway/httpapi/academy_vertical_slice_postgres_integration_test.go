package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/enrollmentcheckout"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestAcademyVerticalSliceHTTPAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	db := testDatabase.OpenPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	identityPort := academyHTTPIdentityPort{users: identity.NewUserRepository(db)}
	administration, err := academy.NewPostgreSQLAdministrationService(db, identityPort)
	if err != nil {
		t.Fatalf("administration service: %v", err)
	}
	applications, err := academy.NewPostgreSQLApplicationEnrollmentService(db, identityPort)
	if err != nil {
		t.Fatalf("application service: %v", err)
	}
	curriculumContent, err := academy.NewPostgreSQLCurriculumContentService(db, identityPort)
	if err != nil {
		t.Fatalf("curriculum content service: %v", err)
	}

	adminID := academy.UserID("91000000-0000-4000-8000-000000000001")
	instructorID := academy.UserID("91000000-0000-4000-8000-000000000002")
	now := time.Now().UTC()
	adminUser, err := identity.NewUser(identity.UserID(adminID), "vertical-admin@example.com", now.Add(-time.Minute))
	if err != nil {
		t.Fatalf("new admin user: %v", err)
	}
	adminUser, err = identity.NewUserRepository(db).Create(ctx, adminUser)
	if err != nil {
		t.Fatalf("create admin user: %v", err)
	}
	cohort, err := administration.CreateCohort(ctx, academy.CreateCohortInput{ActorID: adminID, Code: "cohort-two", Name: "Cohort Two", Description: "Live vertical slice", Capacity: 25, ApplicationsOpenAt: now.Add(-time.Hour), ApplicationsCloseAt: now.Add(time.Hour), StartsAt: now.Add(2 * time.Hour), EndsAt: now.Add(30 * 24 * time.Hour)})
	if err != nil {
		t.Fatalf("CreateCohort() error = %v", err)
	}
	course, _, err := administration.CreateCourse(ctx, academy.CreateCourseInput{ActorID: adminID, CohortID: cohort.ID, LeadInstructor: instructorID, Code: "devops", Name: "DevOps Engineering", Description: "Production DevOps", TuitionAmountMinor: 25_000_000})
	if err != nil {
		t.Fatalf("CreateCourse() error = %v", err)
	}
	curriculum, err := administration.CreateCurriculum(ctx, academy.CreateCurriculumInput{ActorID: instructorID, CourseID: course.ID})
	if err != nil {
		t.Fatalf("CreateCurriculum() error = %v", err)
	}
	content, err := curriculumContent.ReplaceVersionContent(ctx, academy.ReplaceCurriculumContentInput{
		ActorID: instructorID, VersionID: curriculum.ID, ExpectedUpdatedAt: curriculum.UpdatedAt,
		Weeks: []academy.CurriculumWeekDraft{{
			Title: "Production foundations", Materials: []academy.CurriculumMaterialDraft{{
				Kind: academy.CurriculumMaterialKindDocument, Title: "Course handbook",
				URL: "https://academy.kybern.example/handbook",
			}},
		}},
	})
	if err != nil {
		t.Fatalf("ReplaceVersionContent() error = %v", err)
	}
	curriculum = content.Version
	curriculum, err = administration.SubmitCurriculum(ctx, academy.CurriculumMutationInput{ActorID: instructorID, VersionID: curriculum.ID})
	if err != nil {
		t.Fatalf("SubmitCurriculum() error = %v", err)
	}
	curriculum, _, err = administration.ApproveCurriculum(ctx, academy.CurriculumMutationInput{ActorID: adminID, VersionID: curriculum.ID})
	if err != nil {
		t.Fatalf("ApproveCurriculum() error = %v", err)
	}
	if _, err := administration.PublishCourse(ctx, academy.CourseCurriculumInput{ActorID: adminID, CourseID: course.ID, VersionID: curriculum.ID}); err != nil {
		t.Fatalf("PublishCourse() error = %v", err)
	}
	if _, err := administration.OpenCohortApplications(ctx, academy.CohortMutationInput{ActorID: adminID, CohortID: cohort.ID}); err != nil {
		t.Fatalf("OpenCohortApplications() error = %v", err)
	}

	recovery, err := identity.NewPostgreSQLRecoveryService(db, identity.DefaultRecoveryConfig())
	if err != nil {
		t.Fatalf("recovery service: %v", err)
	}
	access, err := identity.NewPostgreSQLApplicantAccessService(db, recovery)
	if err != nil {
		t.Fatalf("applicant access service: %v", err)
	}
	provider := &academyHTTPPaystackStub{}
	checkout, err := enrollmentcheckout.NewPostgreSQLService(db, provider)
	if err != nil {
		t.Fatalf("checkout service: %v", err)
	}
	policy, err := testBrowserPolicy()
	if err != nil {
		t.Fatalf("browser policy: %v", err)
	}
	middleware := newTestSessionMiddleware(t, &bytes.Buffer{}, &sessionVerifierStub{principal: gatewayauth.Principal{UserID: string(adminID), SessionID: sessionMiddlewareSessionID}})
	api, err := NewAcademyAPI(slog.Default(), middleware, administration, applications, academy.NewPostgreSQLAdministrationStore(db), checkout)
	if err != nil {
		t.Fatalf("NewAcademyAPI() error = %v", err)
	}
	if err := api.ConfigureCurriculumContent(curriculumContent); err != nil {
		t.Fatalf("ConfigureCurriculumContent() error = %v", err)
	}
	discipline, err := academy.NewPostgreSQLDisciplineService(db, identityPort)
	if err != nil {
		t.Fatalf("discipline service: %v", err)
	}
	if err := api.ConfigureDiscipline(discipline); err != nil {
		t.Fatalf("ConfigureDiscipline() error = %v", err)
	}
	capstones, err := academy.NewPostgreSQLCapstoneService(db, identityPort)
	if err != nil {
		t.Fatalf("capstone service: %v", err)
	}
	if err := api.ConfigureCapstones(capstones); err != nil {
		t.Fatalf("ConfigureCapstones() error = %v", err)
	}
	reporting, err := academy.NewPostgreSQLReportingService(db, identityPort)
	if err != nil {
		t.Fatalf("reporting service: %v", err)
	}
	if err := api.ConfigureReporting(reporting); err != nil {
		t.Fatalf("ConfigureReporting() error = %v", err)
	}
	delivery := newIdentityE2EDelivery()
	if err := api.ConfigureApplicantAccess(policy, access, delivery); err != nil {
		t.Fatalf("ConfigureApplicantAccess() error = %v", err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	catalog := serveAcademyRequest(t, mux, http.MethodGet, "/v1/academy/cohorts/"+string(cohort.ID)+"/courses", "", nil, "")
	if catalog.Code != http.StatusOK || !strings.Contains(catalog.Body.String(), `"tuitionAmountMinor":25000000`) {
		t.Fatalf("catalog = %d %s", catalog.Code, catalog.Body.String())
	}

	requested := serveAcademyRequest(t, mux, http.MethodPost, "/v1/academy/application-access/request", `{"email":"learner@example.com"}`, nil, "")
	if requested.Code != http.StatusAccepted {
		t.Fatalf("access request = %d %s", requested.Code, requested.Body.String())
	}
	verification, ok := delivery.verificationFor("learner@example.com")
	if !ok {
		t.Fatal("verification delivery missing")
	}
	confirmed := serveAcademyRequest(t, mux, http.MethodPost, "/v1/academy/application-access/confirm", fmt.Sprintf(`{"token":%q}`, verification.Token.Encoded()), nil, "")
	if confirmed.Code != http.StatusOK {
		t.Fatalf("access confirm = %d %s", confirmed.Code, confirmed.Body.String())
	}
	var confirmBody struct {
		Data struct {
			CSRFToken string `json:"csrfToken"`
		} `json:"data"`
	}
	if err := json.Unmarshal(confirmed.Body.Bytes(), &confirmBody); err != nil {
		t.Fatalf("decode access confirmation: %v", err)
	}
	var applicantCookie *http.Cookie
	for _, cookie := range confirmed.Result().Cookies() {
		if cookie.Name == DefaultLocalApplicantCookieName {
			applicantCookie = cookie
		}
	}
	if applicantCookie == nil || confirmBody.Data.CSRFToken == "" {
		t.Fatalf("applicant browser credentials missing: %s", confirmed.Body.String())
	}

	started := serveAcademyRequest(t, mux, http.MethodPost, "/v1/academy/applications/start", fmt.Sprintf(`{"cohortId":%q,"courseId":%q}`, cohort.ID, course.ID), applicantCookie, confirmBody.Data.CSRFToken)
	if started.Code != http.StatusOK || !strings.Contains(started.Body.String(), `"nextAction":"complete_application"`) {
		t.Fatalf("start = %d %s", started.Code, started.Body.String())
	}
	applicationID := responseNestedString(t, started.Body.Bytes(), "data", "application", "id")
	draft := serveAcademyRequest(t, mux, http.MethodPut, "/v1/academy/applications/"+applicationID+"/draft", `{"firstName":"Ada","lastName":"Lovelace","phone":"+2348000000000","currentRole":"Engineer","learningGoal":"Run reliable systems","experienceLevel":"intermediate","hasLaptop":true}`, applicantCookie, confirmBody.Data.CSRFToken)
	if draft.Code != http.StatusOK || !strings.Contains(draft.Body.String(), `"missingFields":[]`) {
		t.Fatalf("draft = %d %s", draft.Code, draft.Body.String())
	}
	submitted := serveAcademyRequest(t, mux, http.MethodPost, "/v1/academy/applications/"+applicationID+"/submit", "", applicantCookie, confirmBody.Data.CSRFToken)
	if submitted.Code != http.StatusOK || !strings.Contains(submitted.Body.String(), `"nextAction":"payment_required"`) {
		t.Fatalf("submit = %d %s", submitted.Code, submitted.Body.String())
	}
	firstCheckout := serveAcademyRequest(t, mux, http.MethodPost, "/v1/academy/applications/"+applicationID+"/checkout", "", applicantCookie, confirmBody.Data.CSRFToken)
	secondCheckout := serveAcademyRequest(t, mux, http.MethodPost, "/v1/academy/applications/"+applicationID+"/checkout", "", applicantCookie, confirmBody.Data.CSRFToken)
	if firstCheckout.Code != http.StatusOK || secondCheckout.Code != http.StatusOK || provider.calls != 1 || firstCheckout.Body.String() != secondCheckout.Body.String() || !strings.Contains(firstCheckout.Body.String(), `"amountMinor":25000000`) {
		t.Fatalf("checkout first=%d %s second=%d %s provider calls=%d", firstCheckout.Code, firstCheckout.Body.String(), secondCheckout.Code, secondCheckout.Body.String(), provider.calls)
	}

	learner, err := identity.NewUserRepository(db).FindByEmail(ctx, "learner@example.com")
	if err != nil {
		t.Fatalf("find applicant user: %v", err)
	}
	billingEventID := academy.BillingEventID("92000000-0000-4000-8000-000000000001")
	_, pendingEnrollment, err := applications.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{
		ApplicationID: academy.ApplicationID(applicationID), BillingEventID: billingEventID,
		PayerUserID: academy.UserID(learner.ID), PaidAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("confirm vertical payment: %v", err)
	}
	activeEnrollment, err := applications.ActivateEnrollmentFromPayment(ctx, academy.ActivateEnrollmentFromPaymentInput{
		ApplicationID: academy.ApplicationID(applicationID), BillingEventID: billingEventID,
		PayerUserID: academy.UserID(learner.ID),
	})
	if err != nil || activeEnrollment.Status != academy.EnrollmentStatusActive || pendingEnrollment.ID != activeEnrollment.ID {
		t.Fatalf("activate vertical enrollment = %+v, %v", activeEnrollment, err)
	}

	myEnrollments := serveAcademyRequest(t, mux, http.MethodGet, "/v1/academy/enrollments/me", "", applicantCookie, "")
	if myEnrollments.Code != http.StatusOK || !strings.Contains(myEnrollments.Body.String(), string(activeEnrollment.ID)) || !strings.Contains(myEnrollments.Body.String(), course.Name) {
		t.Fatalf("my enrollments HTTP = %d %s", myEnrollments.Code, myEnrollments.Body.String())
	}

	adminCookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}

	warned := serveAcademyRequest(t, mux, http.MethodPost,
		"/v1/admin/academy/enrollments/"+string(activeEnrollment.ID)+"/disciplinary-actions",
		`{"type":"warning","reason":"Live authenticated warning verification."}`,
		adminCookie, testCSRFSecret)
	if warned.Code != http.StatusCreated || !strings.Contains(warned.Body.String(), `"status":"recorded"`) || !strings.Contains(warned.Body.String(), `"reason":"Live authenticated warning verification."`) {
		t.Fatalf("warning HTTP = %d %s", warned.Code, warned.Body.String())
	}
	suspended := serveAcademyRequest(t, mux, http.MethodPost,
		"/v1/admin/academy/enrollments/"+string(activeEnrollment.ID)+"/disciplinary-actions",
		`{"type":"suspension","reason":"Live authenticated suspension verification."}`,
		adminCookie, testCSRFSecret)
	if suspended.Code != http.StatusCreated || !strings.Contains(suspended.Body.String(), `"status":"active"`) {
		t.Fatalf("suspension HTTP = %d %s", suspended.Code, suspended.Body.String())
	}
	actionID := responseNestedString(t, suspended.Body.Bytes(), "data", "id")
	expectedUpdatedAt := responseNestedString(t, suspended.Body.Bytes(), "data", "updatedAt")
	resolved := serveAcademyRequest(t, mux, http.MethodPost,
		"/v1/admin/academy/enrollments/"+string(activeEnrollment.ID)+"/disciplinary-actions/"+actionID+"/resolve",
		fmt.Sprintf(`{"expectedUpdatedAt":%q,"resolutionNote":"Live authenticated resolution verification."}`, expectedUpdatedAt),
		adminCookie, testCSRFSecret)
	if resolved.Code != http.StatusOK || !strings.Contains(resolved.Body.String(), `"status":"resolved"`) {
		t.Fatalf("resolution HTTP = %d %s", resolved.Code, resolved.Body.String())
	}

	learnerPrincipal := gatewayauth.Principal{UserID: string(learner.ID), SessionID: sessionMiddlewareSessionID}
	if !learnerPrincipal.Valid() {
		t.Fatalf("invalid learner principal: %+v", learnerPrincipal)
	}
	var learnerLogs bytes.Buffer
	learnerVerifier := &sessionVerifierStub{principal: learnerPrincipal}
	learnerMiddleware := newTestSessionMiddleware(t, &learnerLogs, learnerVerifier)
	learnerAPI, err := NewAcademyAPI(slog.Default(), learnerMiddleware, administration, applications, academy.NewPostgreSQLAdministrationStore(db), checkout)
	if err != nil {
		t.Fatal(err)
	}
	if err := learnerAPI.ConfigureDiscipline(discipline); err != nil {
		t.Fatal(err)
	}
	if err := learnerAPI.ConfigureCapstones(capstones); err != nil {
		t.Fatal(err)
	}
	learnerMux := http.NewServeMux()
	if err := learnerAPI.Register(learnerMux); err != nil {
		t.Fatal(err)
	}
	history := serveAcademyRequest(t, learnerMux, http.MethodGet,
		"/v1/academy/enrollments/"+string(activeEnrollment.ID)+"/disciplinary-actions",
		"", adminCookie, "")
	if history.Code != http.StatusOK || !strings.Contains(history.Body.String(), "Live authenticated warning verification.") || !strings.Contains(history.Body.String(), "Live authenticated resolution verification.") {
		t.Fatalf("learner discipline history HTTP = %d %s verifier=%+v logs=%s", history.Code, history.Body.String(), learnerVerifier, learnerLogs.String())
	}
	capstonePath := "/v1/academy/enrollments/" + string(activeEnrollment.ID) + "/capstone"
	saved := serveAcademyRequest(t, learnerMux, http.MethodPut, capstonePath, `{"title":"Observable delivery platform","description":"A secure platform with tested recovery controls.","architectureDiagramUrl":"https://assets.example.test/diagram.png","liveDemoUrl":"https://demo.example.test","repositoryUrl":"https://github.com/example/platform","linkedinUrl":"https://linkedin.com/in/ada","githubUrl":"https://github.com/ada"}`, adminCookie, testCSRFSecret)
	if saved.Code != http.StatusOK || !strings.Contains(saved.Body.String(), `"status":"draft"`) {
		t.Fatalf("save capstone HTTP = %d %s", saved.Code, saved.Body.String())
	}
	capstoneID := responseNestedString(t, saved.Body.Bytes(), "data", "id")
	capstoneUpdated := responseNestedString(t, saved.Body.Bytes(), "data", "updatedAt")
	submittedCapstone := serveAcademyRequest(t, learnerMux, http.MethodPost, capstonePath+"/submit", fmt.Sprintf(`{"expectedUpdatedAt":%q}`, capstoneUpdated), adminCookie, testCSRFSecret)
	if submittedCapstone.Code != http.StatusOK || !strings.Contains(submittedCapstone.Body.String(), `"revisionCount":1`) {
		t.Fatalf("submit capstone HTTP = %d %s", submittedCapstone.Code, submittedCapstone.Body.String())
	}
	capstoneUpdated = responseNestedString(t, submittedCapstone.Body.Bytes(), "data", "updatedAt")
	queue := serveAcademyRequest(t, mux, http.MethodGet, "/v1/admin/academy/capstones", "", adminCookie, "")
	if queue.Code != http.StatusOK || !strings.Contains(queue.Body.String(), capstoneID) {
		t.Fatalf("capstone queue HTTP = %d %s", queue.Code, queue.Body.String())
	}
	changes := serveAcademyRequest(t, mux, http.MethodPost, "/v1/admin/academy/capstones/"+capstoneID+"/changes", fmt.Sprintf(`{"expectedUpdatedAt":%q,"feedback":"Add evidence for the recovery exercise."}`, capstoneUpdated), adminCookie, testCSRFSecret)
	if changes.Code != http.StatusOK || !strings.Contains(changes.Body.String(), `"status":"changes_requested"`) {
		t.Fatalf("capstone changes HTTP = %d %s", changes.Code, changes.Body.String())
	}
	capstoneUpdated = responseNestedString(t, changes.Body.Bytes(), "data", "updatedAt")
	reviewDetail := serveAcademyRequest(t, mux, http.MethodGet, "/v1/admin/academy/capstones/"+capstoneID, "", adminCookie, "")
	if reviewDetail.Code != http.StatusOK || !strings.Contains(reviewDetail.Body.String(), "Add evidence for the recovery exercise.") || !strings.Contains(reviewDetail.Body.String(), `"revisionNumber":1`) {
		t.Fatalf("capstone review detail HTTP = %d %s", reviewDetail.Code, reviewDetail.Body.String())
	}
	revised := serveAcademyRequest(t, learnerMux, http.MethodPut, capstonePath, fmt.Sprintf(`{"expectedUpdatedAt":%q,"title":"Observable delivery platform","description":"A secure platform with tested recovery controls and exercise evidence.","architectureDiagramUrl":"https://assets.example.test/diagram.png","liveDemoUrl":"https://demo.example.test","repositoryUrl":"https://github.com/example/platform","linkedinUrl":"https://linkedin.com/in/ada","githubUrl":"https://github.com/ada"}`, capstoneUpdated), adminCookie, testCSRFSecret)
	if revised.Code != http.StatusOK {
		t.Fatalf("revise capstone HTTP = %d %s", revised.Code, revised.Body.String())
	}
	capstoneUpdated = responseNestedString(t, revised.Body.Bytes(), "data", "updatedAt")
	resubmitted := serveAcademyRequest(t, learnerMux, http.MethodPost, capstonePath+"/submit", fmt.Sprintf(`{"expectedUpdatedAt":%q}`, capstoneUpdated), adminCookie, testCSRFSecret)
	if resubmitted.Code != http.StatusOK || !strings.Contains(resubmitted.Body.String(), `"revisionCount":2`) {
		t.Fatalf("resubmit capstone HTTP = %d %s", resubmitted.Code, resubmitted.Body.String())
	}
	capstoneUpdated = responseNestedString(t, resubmitted.Body.Bytes(), "data", "updatedAt")
	approved := serveAcademyRequest(t, mux, http.MethodPost, "/v1/admin/academy/capstones/"+capstoneID+"/approve", fmt.Sprintf(`{"expectedUpdatedAt":%q,"feedback":"Graduation criteria verified."}`, capstoneUpdated), adminCookie, testCSRFSecret)
	if approved.Code != http.StatusOK || !strings.Contains(approved.Body.String(), `"status":"published"`) {
		t.Fatalf("approve capstone HTTP = %d %s", approved.Code, approved.Body.String())
	}
	slug := responseNestedString(t, approved.Body.Bytes(), "data", "alumni", "slug")
	profileID := responseNestedString(t, approved.Body.Bytes(), "data", "alumni", "id")
	profileUpdated := responseNestedString(t, approved.Body.Bytes(), "data", "alumni", "updatedAt")
	publicProfile := serveAcademyRequest(t, mux, http.MethodGet, "/v1/academy/alumni/"+slug, "", nil, "")
	if publicProfile.Code != http.StatusOK || strings.Contains(publicProfile.Body.String(), string(learner.ID)) || strings.Contains(publicProfile.Body.String(), string(activeEnrollment.ID)) {
		t.Fatalf("public alumni HTTP = %d %s", publicProfile.Code, publicProfile.Body.String())
	}
	unpublished := serveAcademyRequest(t, mux, http.MethodPost, "/v1/admin/academy/alumni/"+profileID+"/unpublish", fmt.Sprintf(`{"expectedUpdatedAt":%q,"reason":"Graduate requested directory removal."}`, profileUpdated), adminCookie, testCSRFSecret)
	if unpublished.Code != http.StatusOK || !strings.Contains(unpublished.Body.String(), `"status":"unpublished"`) {
		t.Fatalf("unpublish alumni HTTP = %d %s", unpublished.Code, unpublished.Body.String())
	}
	missingProfile := serveAcademyRequest(t, mux, http.MethodGet, "/v1/academy/alumni/"+slug, "", nil, "")
	if missingProfile.Code != http.StatusNotFound {
		t.Fatalf("unpublished alumni lookup = %d %s", missingProfile.Code, missingProfile.Body.String())
	}
	overview := serveAcademyRequest(t, mux, http.MethodGet, "/v1/admin/academy/reports/overview?limit=20&offset=0", "", adminCookie, "")
	if overview.Code != http.StatusOK || !strings.Contains(overview.Body.String(), `"courses":1`) || !strings.Contains(overview.Body.String(), `"applications":1`) || !strings.Contains(overview.Body.String(), `"graduations":1`) {
		t.Fatalf("Academy report overview HTTP = %d %s", overview.Code, overview.Body.String())
	}
	courseReport := serveAcademyRequest(t, mux, http.MethodGet, "/v1/admin/academy/reports/courses/"+string(course.ID), "", adminCookie, "")
	if courseReport.Code != http.StatusOK || !strings.Contains(courseReport.Body.String(), `"name":"DevOps Engineering"`) || !strings.Contains(courseReport.Body.String(), `"completedEnrollments":1`) {
		t.Fatalf("Academy course report HTTP = %d %s", courseReport.Code, courseReport.Body.String())
	}
	enrollmentReports := serveAcademyRequest(t, mux, http.MethodGet, "/v1/admin/academy/reports/courses/"+string(course.ID)+"/enrollments?status=completed", "", adminCookie, "")
	if enrollmentReports.Code != http.StatusOK || !strings.Contains(enrollmentReports.Body.String(), `"displayName":"Ada Lovelace"`) || strings.Contains(enrollmentReports.Body.String(), "+2348000000000") || strings.Contains(enrollmentReports.Body.String(), "Run reliable systems") {
		t.Fatalf("Academy enrollment reports HTTP = %d %s", enrollmentReports.Code, enrollmentReports.Body.String())
	}
	enrollmentReport := serveAcademyRequest(t, mux, http.MethodGet, "/v1/admin/academy/reports/enrollments/"+string(activeEnrollment.ID), "", adminCookie, "")
	if enrollmentReport.Code != http.StatusOK || !strings.Contains(enrollmentReport.Body.String(), `"graduated":true`) || !strings.Contains(enrollmentReport.Body.String(), `"capstoneStatus":"approved"`) {
		t.Fatalf("Academy enrollment report HTTP = %d %s", enrollmentReport.Code, enrollmentReport.Body.String())
	}
}

type academyHTTPIdentityPort struct{ users *identity.UserRepository }

func (port academyHTTPIdentityPort) IsEligibleApplicant(ctx context.Context, id academy.UserID) (bool, error) {
	user, err := port.users.FindByID(ctx, identity.UserID(id))
	return err == nil && (user.Status == identity.UserStatusPending || user.Status == identity.UserStatusActive), err
}
func (academyHTTPIdentityPort) HasPermission(context.Context, academy.UserID, string) (bool, error) {
	return true, nil
}

type academyHTTPPaystackStub struct {
	calls     int
	reference string
}

func (stub *academyHTTPPaystackStub) Initialize(_ context.Context, request billing.ProviderInitializationRequest) (billing.ProviderInitialization, error) {
	stub.calls++
	stub.reference = request.Reference
	return billing.ProviderInitialization{AuthorizationURL: "https://checkout.paystack.com/vertical", AccessCode: "access_vertical", Reference: request.Reference}, nil
}

func serveAcademyRequest(t *testing.T, handler http.Handler, method, path, body string, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	if csrf != "" {
		request.Header.Set("Origin", "http://localhost:3000")
		request.Header.Set(CSRFHeaderName, csrf)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}
func responseNestedString(t *testing.T, body []byte, keys ...string) string {
	t.Helper()
	var current any
	if err := json.Unmarshal(body, &current); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	for _, key := range keys {
		object, ok := current.(map[string]any)
		if !ok {
			t.Fatalf("JSON path %v is not an object", keys)
		}
		current = object[key]
	}
	value, ok := current.(string)
	if !ok || value == "" {
		t.Fatalf("JSON path %v = %#v", keys, current)
	}
	return value
}
