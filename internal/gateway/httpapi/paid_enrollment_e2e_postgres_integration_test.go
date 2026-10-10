package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/mediastore"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/billing/paystack"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/enrollmentcheckout"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/enrollmentnotification"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/paidenrollment"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification/resend"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	platformworker "github.com/Kybern-Nexus/kybern-api/internal/platform/worker"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

const (
	enrollmentE2ENewPassword        = "learner-violet-compass-83"
	enrollmentE2EAdminEmail         = "admin-enrollment-e2e@example.com"
	enrollmentE2EAdminPassword      = "admin-copper-harbor-91"
	enrollmentE2EInstructorEmail    = "instructor-enrollment-e2e@example.com"
	enrollmentE2EInstructorPassword = "instructor-forest-compass-68"

	enrollmentE2EAdminUserID          identity.UserID           = "95000000-0000-4000-8000-000000000001"
	enrollmentE2EInstructorUserID     identity.UserID           = "95000000-0000-4000-8000-000000000002"
	enrollmentE2EAdminCredential      identity.CredentialID     = "95000000-0000-4000-8000-000000000011"
	enrollmentE2EInstructorCred       identity.CredentialID     = "95000000-0000-4000-8000-000000000012"
	enrollmentE2EAdminRole            identity.RoleID           = "36000000-0000-4000-8000-000000000006"
	enrollmentE2EInstructorRole       identity.RoleID           = "37000000-0000-4000-8000-000000000007"
	enrollmentE2ECohortPermission     identity.PermissionID     = "38000000-0000-4000-8000-000000000008"
	enrollmentE2ECoursePermission     identity.PermissionID     = "39000000-0000-4000-8000-000000000009"
	enrollmentE2EManagePermission     identity.PermissionID     = "3a000000-0000-4000-8000-00000000000a"
	enrollmentE2EReviewPermission     identity.PermissionID     = "3b000000-0000-4000-8000-00000000000b"
	enrollmentE2ESessionPermission    identity.PermissionID     = "3b100000-0000-4000-8000-00000000000b"
	enrollmentE2EAssignmentPermission identity.PermissionID     = "3b200000-0000-4000-8000-00000000000b"
	enrollmentE2ELabPermission        identity.PermissionID     = "3b300000-0000-4000-8000-00000000000b"
	enrollmentE2EDiscussionPermission identity.PermissionID     = "3b400000-0000-4000-8000-00000000000b"
	enrollmentE2EAdminAssignment      identity.RoleAssignmentID = "95000000-0000-4000-8000-000000000041"
	enrollmentE2EInstructorAssignment identity.RoleAssignmentID = "95000000-0000-4000-8000-000000000042"
)

func TestPaidEnrollmentEndToEndAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := testDatabase.OpenPool(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()

	identityPort := seedEnrollmentE2EIdentity(t, ctx, pool)
	administration, err := academy.NewPostgreSQLAdministrationService(pool, identityPort)
	if err != nil {
		t.Fatalf("construct Academy administration: %v", err)
	}
	applications, err := academy.NewPostgreSQLApplicationEnrollmentService(pool, identityPort)
	if err != nil {
		t.Fatalf("construct Academy applications: %v", err)
	}
	authenticationConfig := identity.DefaultAuthenticationConfig()
	authenticationConfig.MinimumActivityUpdateInterval = 0
	authentication, err := identity.NewPostgreSQLAuthenticationService(pool, authenticationConfig)
	if err != nil {
		t.Fatalf("construct Identity authentication: %v", err)
	}
	invitations, err := identity.NewPostgreSQLInvitationService(pool, identity.DefaultInvitationConfig())
	if err != nil {
		t.Fatalf("construct Identity invitations: %v", err)
	}
	recovery, err := identity.NewPostgreSQLRecoveryService(pool, identity.DefaultRecoveryConfig())
	if err != nil {
		t.Fatalf("construct Identity recovery: %v", err)
	}
	applicantAccess, err := identity.NewPostgreSQLApplicantAccessService(pool, recovery)
	if err != nil {
		t.Fatalf("construct applicant access: %v", err)
	}
	policy, err := NewBrowserPolicy(BrowserPolicyConfig{
		Environment: "test", SessionCookie: identityE2ECookieName,
		SameSite: "Lax", TrustedOrigins: []string{identityE2EOrigin},
	})
	if err != nil {
		t.Fatalf("construct browser policy: %v", err)
	}
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	sessions, err := NewSessionMiddleware(
		logger, policy, gatewayauth.NewIdentitySessionVerifier(authentication),
	)
	if err != nil {
		t.Fatalf("construct session middleware: %v", err)
	}
	delivery := newIdentityE2EDelivery()
	identityAPI, err := NewIdentityAPI(
		logger, policy, sessions, authentication, invitations, recovery,
		delivery, nil,
	)
	if err != nil {
		t.Fatalf("construct Identity API: %v", err)
	}

	provider := &academyHTTPPaystackStub{}
	checkout, err := enrollmentcheckout.NewPostgreSQLService(pool, provider)
	if err != nil {
		t.Fatalf("construct enrollment checkout: %v", err)
	}
	academyAPI, err := NewAcademyAPI(
		logger, sessions, administration, applications,
		academy.NewPostgreSQLAdministrationStore(pool), checkout,
	)
	if err != nil {
		t.Fatalf("construct Academy API: %v", err)
	}
	curriculumContent, err := academy.NewPostgreSQLCurriculumContentService(pool, identityPort)
	if err != nil {
		t.Fatalf("construct curriculum content service: %v", err)
	}
	if err := academyAPI.ConfigureCurriculumContent(curriculumContent); err != nil {
		t.Fatalf("configure curriculum content: %v", err)
	}
	classSessions, err := academy.NewPostgreSQLClassSessionService(pool, identityPort)
	if err != nil {
		t.Fatalf("construct class session service: %v", err)
	}
	if err := academyAPI.ConfigureClassSessions(classSessions); err != nil {
		t.Fatalf("configure class sessions: %v", err)
	}
	attendanceClock := &enrollmentE2EAcademyClock{now: time.Now().UTC()}
	attendance, err := academy.NewAttendanceService(
		academy.NewPostgreSQLAttendanceStore(pool), identityPort,
		enrollmentE2EAcademyIDs{}, attendanceClock,
	)
	if err != nil {
		t.Fatalf("construct attendance service: %v", err)
	}
	if err := academyAPI.ConfigureAttendance(attendance); err != nil {
		t.Fatalf("configure attendance: %v", err)
	}
	assignmentClock := &enrollmentE2EAcademyClock{now: time.Now().UTC()}
	assignments, err := academy.NewAssignmentService(
		academy.NewPostgreSQLAssignmentStore(pool), identityPort,
		enrollmentE2EAcademyIDs{}, assignmentClock,
	)
	if err != nil {
		t.Fatalf("construct assignment service: %v", err)
	}
	assignments.ConfigureMedia(mediastore.New(t))
	academyAPI.ConfigureAssignmentMedia(assignments)
	if err := academyAPI.ConfigureAssignments(assignments); err != nil {
		t.Fatalf("configure assignments: %v", err)
	}
	labClock := &enrollmentE2EAcademyClock{now: time.Now().UTC()}
	labs, err := academy.NewLabService(
		academy.NewPostgreSQLLabStore(pool), identityPort,
		enrollmentE2EAcademyIDs{}, labClock,
	)
	if err != nil {
		t.Fatalf("construct lab service: %v", err)
	}
	if err := academyAPI.ConfigureLabs(labs); err != nil {
		t.Fatalf("configure labs: %v", err)
	}
	discussionClock := &enrollmentE2EAcademyClock{now: time.Now().UTC()}
	discussions, err := academy.NewDiscussionService(
		academy.NewPostgreSQLDiscussionStore(pool), identityPort,
		enrollmentE2EAcademyIDs{}, discussionClock,
	)
	if err != nil {
		t.Fatalf("construct discussion service: %v", err)
	}
	if err := academyAPI.ConfigureDiscussions(discussions); err != nil {
		t.Fatalf("configure discussions: %v", err)
	}
	if err := academyAPI.ConfigureApplicantAccess(policy, applicantAccess, delivery); err != nil {
		t.Fatalf("configure applicant access: %v", err)
	}
	verifier, err := paystack.NewWebhookVerifier(webhookIntegrationSecret)
	if err != nil {
		t.Fatalf("construct Paystack verifier: %v", err)
	}
	webhooks, err := billing.NewPostgreSQLPaystackWebhookService(pool)
	if err != nil {
		t.Fatalf("construct Paystack webhook service: %v", err)
	}
	billingAPI, err := NewBillingAPI(logger, verifier, webhooks, nil)
	if err != nil {
		t.Fatalf("construct Billing API: %v", err)
	}
	gateway := NewServer(
		0, logger, WithBrowserPolicy(policy), WithIdentityAPI(identityAPI),
		WithAcademyAPI(academyAPI), WithBillingAPI(billingAPI),
	)
	testServer := httptest.NewServer(gateway.httpServer.Handler)
	defer testServer.Close()
	harness := &identityE2EHarness{
		ctx: ctx, pool: pool, server: testServer, delivery: delivery, logs: logs,
	}
	adminClient := harness.newClient(t)
	adminLogin := harness.login(
		t, adminClient, enrollmentE2EAdminEmail, enrollmentE2EAdminPassword,
		http.StatusOK,
	)
	instructorClient := harness.newClient(t)
	instructorLogin := harness.login(
		t, instructorClient, enrollmentE2EInstructorEmail,
		enrollmentE2EInstructorPassword, http.StatusOK,
	)
	cohort, course, classSessionID := createEnrollmentE2ECatalogueOverHTTP(
		t, harness, adminClient, adminLogin.CSRFToken,
		instructorClient, instructorLogin.CSRFToken,
	)
	var curriculumWeekID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM academy.curriculum_weeks WHERE curriculum_version_id=$1::uuid ORDER BY position LIMIT 1`, *course.PublishedCurriculumVersionID).Scan(&curriculumWeekID); err != nil {
		t.Fatalf("read published curriculum week: %v", err)
	}
	assignmentClock.now = time.Now().UTC()
	assignmentOpensAt := cohort.StartsAt.Add(time.Minute).Truncate(time.Microsecond)
	createdAssignment := harness.requestJSON(
		t, instructorClient, http.MethodPost,
		"/v1/academy/courses/"+string(course.ID)+"/weeks/"+curriculumWeekID+"/assignments",
		map[string]any{
			"position": 1, "title": "Ship a secure service",
			"instructions": "Submit a repository and deployment evidence.",
			"opensAt":      assignmentOpensAt, "dueAt": assignmentOpensAt.Add(24 * time.Hour),
			"maximumScore": 100, "passingScore": 70, "repositoryRequired": true,
			"filesAllowed": true, "maximumFiles": 2,
		}, instructorLogin.CSRFToken,
	)
	createdAssignment.assertStatus(t, http.StatusCreated)
	assignmentID := responseNestedString(t, createdAssignment.body, "data", "id")
	labClock.now = time.Now().UTC()
	labOpensAt := cohort.StartsAt.Add(time.Minute).Truncate(time.Microsecond)
	createdLab := harness.requestJSON(
		t, instructorClient, http.MethodPost,
		"/v1/academy/courses/"+string(course.ID)+"/labs",
		map[string]any{
			"title": "Recover the failing deployment", "scenario": "A production rollout is unavailable.",
			"brokenArtifact": "kind: Deployment\nspec: {}", "officialSolution": "Restore the selector and verify health.",
			"opensAt": labOpensAt, "closesAt": labOpensAt.Add(24 * time.Hour),
		}, instructorLogin.CSRFToken,
	)
	createdLab.assertStatus(t, http.StatusCreated)
	labID := responseNestedString(t, createdLab.body, "data", "id")
	labClock.now = labClock.now.Add(time.Millisecond)
	publishedLab := harness.request(t, instructorClient, http.MethodPost, "/v1/academy/labs/"+labID+"/publish", nil, instructorLogin.CSRFToken)
	publishedLab.assertStatus(t, http.StatusOK)
	scheduledSession, _, err := academy.NewPostgreSQLClassSessionStore(pool).FindClassSession(ctx, academy.ClassSessionID(classSessionID))
	if err != nil {
		t.Fatalf("read HTTP-created class session: %v", err)
	}
	attendanceClock.now = scheduledSession.StartsAt.Add(time.Minute)
	client := harness.newClient(t)

	catalogue := harness.request(
		t, client, http.MethodGet,
		"/v1/academy/cohorts/"+string(cohort.ID)+"/courses", nil, "",
	)
	catalogue.assertStatus(t, http.StatusOK)
	if !bytes.Contains(catalogue.body, []byte(`"tuitionAmountMinor":25000000`)) {
		t.Fatalf("published catalogue omitted course tuition: %s", catalogue.body)
	}

	accessRequest := harness.requestJSON(
		t, client, http.MethodPost, "/v1/academy/application-access/request",
		map[string]string{"email": "learner-e2e@example.com"}, "",
	)
	accessRequest.assertStatus(t, http.StatusAccepted)
	verification, ok := delivery.verificationFor("learner-e2e@example.com")
	if !ok {
		t.Fatal("applicant verification was not handed to the delivery boundary")
	}
	harness.rememberSensitive(verification.Token.Encoded())
	accessConfirm := harness.requestJSON(
		t, client, http.MethodPost, "/v1/academy/application-access/confirm",
		map[string]string{"token": verification.Token.Encoded()}, "",
	)
	accessConfirm.assertStatus(t, http.StatusOK)
	var accessEnvelope struct {
		Data struct {
			CSRFToken string `json:"csrfToken"`
		} `json:"data"`
	}
	accessConfirm.decode(t, &accessEnvelope)
	if accessEnvelope.Data.CSRFToken == "" {
		t.Fatal("applicant access confirmation omitted CSRF token")
	}
	harness.rememberSensitive(accessEnvelope.Data.CSRFToken)

	startPayload := map[string]string{
		"cohortId": string(cohort.ID), "courseId": string(course.ID),
	}
	started := harness.requestJSON(
		t, client, http.MethodPost, "/v1/academy/applications/start",
		startPayload, accessEnvelope.Data.CSRFToken,
	)
	started.assertStatus(t, http.StatusOK)
	applicationID := responseNestedString(t, started.body, "data", "application", "id")
	resumed := harness.requestJSON(
		t, client, http.MethodPost, "/v1/academy/applications/start",
		startPayload, accessEnvelope.Data.CSRFToken,
	)
	resumed.assertStatus(t, http.StatusOK)
	if got := responseNestedString(t, resumed.body, "data", "application", "id"); got != applicationID {
		t.Fatalf("resumed application ID = %s, want %s", got, applicationID)
	}

	draft := harness.requestJSON(
		t, client, http.MethodPut, "/v1/academy/applications/"+applicationID+"/draft",
		map[string]any{
			"firstName": "Ada", "lastName": "Lovelace",
			"phone": "+2348000000000", "currentRole": "Engineer",
			"learningGoal": "Run reliable systems", "experienceLevel": "intermediate",
			"hasLaptop": true,
		}, accessEnvelope.Data.CSRFToken,
	)
	draft.assertStatus(t, http.StatusOK)
	submitted := harness.request(
		t, client, http.MethodPost,
		"/v1/academy/applications/"+applicationID+"/submit", nil,
		accessEnvelope.Data.CSRFToken,
	)
	submitted.assertStatus(t, http.StatusOK)
	firstCheckout := harness.request(
		t, client, http.MethodPost,
		"/v1/academy/applications/"+applicationID+"/checkout", nil,
		accessEnvelope.Data.CSRFToken,
	)
	secondCheckout := harness.request(
		t, client, http.MethodPost,
		"/v1/academy/applications/"+applicationID+"/checkout", nil,
		accessEnvelope.Data.CSRFToken,
	)
	firstCheckout.assertStatus(t, http.StatusOK)
	secondCheckout.assertStatus(t, http.StatusOK)
	if provider.calls != 1 || provider.reference == "" ||
		!bytes.Equal(firstCheckout.body, secondCheckout.body) {
		t.Fatalf(
			"checkout idempotency = provider calls:%d reference:%q first:%s second:%s",
			provider.calls, provider.reference, firstCheckout.body, secondCheckout.body,
		)
	}

	paidAt := time.Now().UTC().Truncate(time.Microsecond).
		Add(789 * time.Nanosecond)
	webhook := webhookBody(provider.reference, 25_000_000, paidAt, "5099260599")
	invalidWebhook := performEnrollmentE2EWebhook(t, harness, client, webhook, "00")
	invalidWebhook.assertStatus(t, http.StatusUnauthorized)
	validWebhook := performEnrollmentE2EWebhook(
		t, harness, client, webhook, webhookSignature(webhook),
	)
	validWebhook.assertStatus(t, http.StatusOK)

	providerEmails := make(chan string, 1)
	emailProvider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var message struct {
			Text string
			To   []string
		}
		if r.URL.Path != "/emails" || r.Header.Get("Authorization") != "Bearer re_enrollment_synthetic" || json.NewDecoder(r.Body).Decode(&message) != nil {
			t.Error("invalid enrollment email provider handoff")
			w.WriteHeader(400)
			return
		}
		if len(message.To) != 1 || message.To[0] != "learner-e2e@example.com" {
			t.Error("incorrect learner email recipient")
		}
		found := false
		for _, line := range strings.Split(message.Text, "\n") {
			if !strings.HasPrefix(line, "https://") {
				continue
			}
			u, err := url.Parse(line)
			if err != nil || u.Host != "academy.example.test" || u.Path != "/set-password" || u.RawQuery != "" {
				t.Error("enrollment setup link routed incorrectly")
				continue
			}
			fragment, _ := url.ParseQuery(u.Fragment)
			providerEmails <- fragment.Get("token")
			found = true
		}
		if !found {
			t.Error("enrollment email omitted setup link")
		}
		_, _ = io.WriteString(w, `{"id":"74000000-0000-4000-8000-000000000003"}`)
	}))
	defer emailProvider.Close()
	emailEndpoint, _ := url.Parse(emailProvider.URL)
	emailSender, err := resend.New(resend.Config{APIKey: "re_enrollment_synthetic", From: "Kybern <security@example.test>", ActionBaseURL: "https://admin.example.test", AdminActionBaseURL: "https://admin.example.test", AcademyActionBaseURL: "https://academy.example.test"}, &http.Client{Transport: identityResendTestTransport{emailEndpoint}})
	if err != nil {
		t.Fatal(err)
	}
	sender := newEnrollmentE2ERetryingSender()
	sender.forward = emailSender
	paidHandler, err := paidenrollment.NewPostgreSQLHandler(pool)
	if err != nil {
		t.Fatalf("construct paid-enrollment handler: %v", err)
	}
	notificationHandler, err := enrollmentnotification.NewPostgreSQLHandler(pool, sender)
	if err != nil {
		t.Fatalf("construct enrollment-notification handler: %v", err)
	}
	registry := platformworker.NewRegistry()
	if err := registry.Register(billing.PaymentReceivedEventType, paidHandler); err != nil {
		t.Fatalf("register payment handler: %v", err)
	}
	if err := registry.Register(
		academy.AcademyEnrollmentActivatedEventType, notificationHandler,
	); err != nil {
		t.Fatalf("register notification handler: %v", err)
	}
	workerConfig := platformworker.DefaultConfig("paid-enrollment-e2e")
	workerConfig.PollInterval = 5 * time.Millisecond
	workerConfig.RetryBaseDelay = 5 * time.Millisecond
	workerConfig.RetryMaxDelay = 10 * time.Millisecond
	runtime, err := platformworker.NewRuntime(
		outbox.NewDeliveryRepository(pool), registry, logger, workerConfig,
	)
	if err != nil {
		t.Fatalf("construct outbox runtime: %v", err)
	}
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerResult := make(chan error, 1)
	go func() { workerResult <- runtime.Run(workerCtx) }()

	var delivered notification.Message
	select {
	case delivered = <-sender.delivered:
	case <-ctx.Done():
		t.Fatalf("wait for enrollment notification: %v", ctx.Err())
	}
	waitForEnrollmentE2EEvent(t, ctx, pool, delivered.CorrelationID)
	stopWorker()
	if err := <-workerResult; err != nil {
		t.Fatalf("outbox runtime stopped: %v", err)
	}
	if delivered.Action == nil ||
		delivered.Action.Kind != enrollmentnotification.PasswordSetupAction ||
		delivered.Recipient != "learner-e2e@example.com" ||
		delivered.Parameters["course_name"] != course.Name ||
		delivered.Parameters["cohort_name"] != cohort.Name {
		t.Fatalf("enrollment notification = %+v", delivered)
	}
	failedToken := sender.failedToken()
	deliveredToken := delivered.Action.Secret.Encoded()
	select {
	case sent := <-providerEmails:
		if sent != deliveredToken {
			t.Fatal("provider email did not carry the delivered setup action")
		}
	case <-ctx.Done():
		t.Fatal("provider enrollment email missing")
	}
	if failedToken == "" || failedToken == deliveredToken {
		t.Fatal("notification retry did not rotate its first-password setup token")
	}
	harness.rememberSensitive(failedToken, deliveredToken, enrollmentE2ENewPassword)

	failedSetup := harness.requestJSON(
		t, client, http.MethodPost, "/v1/auth/password-setup/confirm",
		map[string]string{"token": failedToken, "newPassword": enrollmentE2ENewPassword}, "",
	)
	failedSetup.assertError(t, http.StatusBadRequest, "INVALID_PASSWORD_SETUP")
	completedSetup := harness.requestJSON(
		t, client, http.MethodPost, "/v1/auth/password-setup/confirm",
		map[string]string{"token": deliveredToken, "newPassword": enrollmentE2ENewPassword}, "",
	)
	completedSetup.assertStatus(t, http.StatusNoContent)
	replayedSetup := harness.requestJSON(
		t, client, http.MethodPost, "/v1/auth/password-setup/confirm",
		map[string]string{"token": deliveredToken, "newPassword": enrollmentE2ENewPassword}, "",
	)
	replayedSetup.assertError(t, http.StatusBadRequest, "INVALID_PASSWORD_SETUP")

	login := harness.login(
		t, client, "learner-e2e@example.com", enrollmentE2ENewPassword,
		http.StatusOK,
	)
	me := harness.request(t, client, http.MethodGet, "/v1/auth/me", nil, "")
	me.assertStatus(t, http.StatusOK)
	learnerUserID := responseNestedString(t, me.body, "data", "user", "id")
	progress := harness.request(
		t, client, http.MethodGet,
		"/v1/academy/applications/progress?courseId="+string(course.ID), nil,
		login.CSRFToken,
	)
	progress.assertStatus(t, http.StatusOK)
	if !bytes.Contains(progress.body, []byte(`"nextAction":"enrolled"`)) {
		t.Fatalf("paid learner cannot access enrolled course progress: %s", progress.body)
	}
	discussionClock.now = time.Now().UTC().Add(time.Minute)
	createdThread := harness.requestJSON(
		t, client, http.MethodPost, "/v1/academy/courses/"+string(course.ID)+"/discussions",
		map[string]any{
			"title": "Why is the readiness probe failing?", "content": "The deployment is running but never becomes ready.", "category": "debugging",
			"media": []map[string]any{{
				"objectKey": "discussions/" + learnerUserID + "/e2e-readiness-log", "filename": "readiness.log",
				"contentType": "text/plain", "sizeBytes": 512, "sha256": strings.Repeat("d", 64),
			}},
		}, login.CSRFToken,
	)
	createdThread.assertStatus(t, http.StatusCreated)
	if bytes.Contains(createdThread.body, []byte(`"objectKey"`)) || !bytes.Contains(createdThread.body, []byte(`"revisionCount":1`)) {
		t.Fatalf("discussion thread response visibility = %s", createdThread.body)
	}
	discussionThreadID := responseNestedString(t, createdThread.body, "data", "id")
	discussionClock.now = discussionClock.now.Add(time.Minute)
	createdReply := harness.requestJSON(
		t, instructorClient, http.MethodPost, "/v1/academy/discussions/"+discussionThreadID+"/replies",
		map[string]any{"content": "Check that the probe path and container port match."}, instructorLogin.CSRFToken,
	)
	createdReply.assertStatus(t, http.StatusCreated)
	discussionReplyID := responseNestedString(t, createdReply.body, "data", "id")
	discussionClock.now = discussionClock.now.Add(time.Minute)
	endorsedReply := harness.request(
		t, instructorClient, http.MethodPost,
		"/v1/academy/discussion-replies/"+discussionReplyID+"/endorsements", nil, instructorLogin.CSRFToken,
	)
	endorsedReply.assertStatus(t, http.StatusCreated)
	discussionClock.now = discussionClock.now.Add(time.Minute)
	reacted := harness.request(
		t, client, http.MethodPut,
		"/v1/academy/discussion-entities/thread/"+discussionThreadID+"/reactions/helpful", nil, login.CSRFToken,
	)
	reacted.assertStatus(t, http.StatusOK)
	if !bytes.Contains(reacted.body, []byte(`"active":true`)) || !bytes.Contains(reacted.body, []byte(`"changed":true`)) {
		t.Fatalf("discussion reaction response = %s", reacted.body)
	}
	discussionDetail := harness.request(t, client, http.MethodGet, "/v1/academy/discussions/"+discussionThreadID, nil, "")
	discussionDetail.assertStatus(t, http.StatusOK)
	if !bytes.Contains(discussionDetail.body, []byte(`"helpful":1`)) || !bytes.Contains(discussionDetail.body, []byte(`"endorsement"`)) || bytes.Contains(discussionDetail.body, []byte(`"objectKey"`)) {
		t.Fatalf("discussion detail = %s", discussionDetail.body)
	}
	publishedCurriculum := harness.request(
		t, client, http.MethodGet,
		"/v1/academy/courses/"+string(course.ID)+"/curriculum", nil, "",
	)
	publishedCurriculum.assertStatus(t, http.StatusOK)
	if !bytes.Contains(publishedCurriculum.body, []byte(`"title":"DevOps foundations"`)) ||
		!bytes.Contains(publishedCurriculum.body, []byte(`"kind":"repository"`)) {
		t.Fatalf("paid learner curriculum response = %s", publishedCurriculum.body)
	}
	publishedSessions := harness.request(
		t, client, http.MethodGet,
		"/v1/academy/courses/"+string(course.ID)+"/sessions", nil, "",
	)
	publishedSessions.assertStatus(t, http.StatusOK)
	if !bytes.Contains(publishedSessions.body, []byte(`"title":"Live platform foundations"`)) ||
		bytes.Contains(publishedSessions.body, []byte(`"meetingUrl"`)) {
		t.Fatalf("paid learner session list = %s", publishedSessions.body)
	}
	publishedSession := harness.request(
		t, client, http.MethodGet,
		"/v1/academy/sessions/"+classSessionID, nil, "",
	)
	publishedSession.assertStatus(t, http.StatusOK)
	if bytes.Contains(publishedSession.body, []byte(`"meetingUrl"`)) {
		t.Fatalf("learner session detail bypasses attendance join: %s", publishedSession.body)
	}
	joinWithoutCSRF := harness.request(
		t, client, http.MethodPost,
		"/v1/academy/sessions/"+classSessionID+"/join", nil, "",
	)
	joinWithoutCSRF.assertError(t, http.StatusForbidden, "CSRF_VALIDATION_FAILED")
	joined := harness.request(
		t, client, http.MethodPost,
		"/v1/academy/sessions/"+classSessionID+"/join", nil, login.CSRFToken,
	)
	joined.assertStatus(t, http.StatusOK)
	if !bytes.Contains(joined.body, []byte(`"meetingUrl":"https://meet.example.test/e2e?pwd=private"`)) ||
		!bytes.Contains(joined.body, []byte(`"recorded":true`)) {
		t.Fatalf("first learner join = %s", joined.body)
	}
	attendanceID := responseNestedString(t, joined.body, "data", "attendance", "id")
	firstJoinedAt := responseNestedString(t, joined.body, "data", "attendance", "firstJoinedAt")
	rejoined := harness.request(
		t, client, http.MethodPost,
		"/v1/academy/sessions/"+classSessionID+"/join", nil, login.CSRFToken,
	)
	rejoined.assertStatus(t, http.StatusOK)
	if responseNestedString(t, rejoined.body, "data", "attendance", "id") != attendanceID ||
		responseNestedString(t, rejoined.body, "data", "attendance", "firstJoinedAt") != firstJoinedAt ||
		!bytes.Contains(rejoined.body, []byte(`"recorded":false`)) {
		t.Fatalf("repeat learner join = %s", rejoined.body)
	}
	history := harness.request(
		t, client, http.MethodGet,
		"/v1/academy/courses/"+string(course.ID)+"/attendance/me", nil, "",
	)
	history.assertStatus(t, http.StatusOK)
	if !bytes.Contains(history.body, []byte(`"evidence":"recorded"`)) || !bytes.Contains(history.body, []byte(attendanceID)) {
		t.Fatalf("learner attendance history = %s", history.body)
	}
	roster := harness.request(
		t, instructorClient, http.MethodGet,
		"/v1/academy/sessions/"+classSessionID+"/attendance", nil, "",
	)
	roster.assertStatus(t, http.StatusOK)
	if !bytes.Contains(roster.body, []byte(`"firstName":"Ada"`)) || !bytes.Contains(roster.body, []byte(attendanceID)) {
		t.Fatalf("instructor attendance roster = %s", roster.body)
	}

	assignmentClock.now = assignmentOpensAt.Add(time.Minute)
	assignmentList := harness.request(t, client, http.MethodGet, "/v1/academy/courses/"+string(course.ID)+"/assignments", nil, "")
	assignmentList.assertStatus(t, http.StatusOK)
	if !bytes.Contains(assignmentList.body, []byte(`"title":"Ship a secure service"`)) {
		t.Fatalf("learner assignment list = %s", assignmentList.body)
	}
	uploadedFile := performAssignmentUpload(t, harness, client, assignmentID, login.CSRFToken, "evidence.pdf", []byte("%PDF-1.7\nSynthetic learner evidence\n%%EOF"))
	uploadedFile.assertStatus(t, http.StatusCreated)
	var uploadEnvelope struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(uploadedFile.body, &uploadEnvelope); err != nil {
		t.Fatal(err)
	}
	blockedUpload := performAssignmentUpload(t, harness, instructorClient, assignmentID, instructorLogin.CSRFToken, "evidence.pdf", []byte("%PDF-1.7"))
	blockedUpload.assertStatus(t, http.StatusForbidden)
	invalidUpload := performAssignmentUpload(t, harness, client, assignmentID, login.CSRFToken, "evidence.pdf", []byte("not a PDF"))
	invalidUpload.assertStatus(t, http.StatusBadRequest)
	csrfUpload := performAssignmentUpload(t, harness, client, assignmentID, "", "evidence.pdf", []byte("%PDF-1.7"))
	csrfUpload.assertStatus(t, http.StatusForbidden)
	tampered := make(map[string]any)
	for key, value := range uploadEnvelope.Data {
		tampered[key] = value
	}
	tampered["sha256"] = strings.Repeat("f", 64)
	rejected := harness.requestJSON(t, client, http.MethodPost, "/v1/academy/assignments/"+assignmentID+"/submissions", map[string]any{"repositoryUrl": "https://github.com/example/e2e-assignment", "comment": "", "files": []map[string]any{tampered}}, login.CSRFToken)
	rejected.assertStatus(t, http.StatusBadRequest)
	wrongAssignment := make(map[string]any)
	for key, value := range uploadEnvelope.Data {
		wrongAssignment[key] = value
	}
	wrongAssignment["objectKey"] = "assignments/" + learnerUserID + "/ffffffff-ffff-4fff-8fff-ffffffffffff/object"
	wrongScope := harness.requestJSON(t, client, http.MethodPost, "/v1/academy/assignments/"+assignmentID+"/submissions", map[string]any{"repositoryUrl": "https://github.com/example/e2e-assignment", "comment": "", "files": []map[string]any{wrongAssignment}}, login.CSRFToken)
	wrongScope.assertStatus(t, http.StatusForbidden)
	submittedAssignment := harness.requestJSON(
		t, client, http.MethodPost, "/v1/academy/assignments/"+assignmentID+"/submissions",
		map[string]any{
			"repositoryUrl": "https://github.com/example/e2e-assignment", "comment": "Ready for review.",
			"files": []map[string]any{uploadEnvelope.Data},
		}, login.CSRFToken,
	)
	submittedAssignment.assertStatus(t, http.StatusCreated)
	if bytes.Contains(submittedAssignment.body, []byte(`"objectKey"`)) {
		t.Fatalf("assignment response leaked backing object key: %s", submittedAssignment.body)
	}
	assignmentSubmissionID := responseNestedString(t, submittedAssignment.body, "data", "id")
	assignmentRevisionID := responseNestedString(t, submittedAssignment.body, "data", "currentRevisionId")
	var submissionEnvelope struct {
		Data struct {
			Revisions []struct {
				Files []struct {
					ID string `json:"id"`
				} `json:"files"`
			} `json:"revisions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(submittedAssignment.body, &submissionEnvelope); err != nil {
		t.Fatal(err)
	}
	fileID := submissionEnvelope.Data.Revisions[0].Files[0].ID
	filePath := "/v1/academy/assignment-submissions/" + assignmentSubmissionID + "/files/" + fileID
	for _, authorizedClient := range []*http.Client{client, instructorClient} {
		opened := harness.request(t, authorizedClient, http.MethodGet, filePath, nil, "")
		opened.assertStatus(t, http.StatusOK)
		if string(opened.body) != "%PDF-1.7\nSynthetic learner evidence\n%%EOF" || opened.header.Get("Cache-Control") != "no-store" || opened.header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("private file bytes/headers mismatch")
		}
	}
	anonymous := harness.request(t, harness.newClient(t), http.MethodGet, filePath, nil, "")
	anonymous.assertStatus(t, http.StatusUnauthorized)

	assignmentClock.now = assignmentClock.now.Add(time.Minute)
	gradedAssignment := harness.requestJSON(
		t, instructorClient, http.MethodPost, "/v1/academy/assignment-submissions/"+assignmentSubmissionID+"/grades",
		map[string]any{"expectedRevisionId": assignmentRevisionID, "score": 85, "feedback": "Secure deployment evidence accepted."},
		instructorLogin.CSRFToken,
	)
	gradedAssignment.assertStatus(t, http.StatusCreated)
	if !bytes.Contains(gradedAssignment.body, []byte(`"outcome":"passed"`)) || !bytes.Contains(gradedAssignment.body, []byte(`"score":85`)) {
		t.Fatalf("graded assignment response = %s", gradedAssignment.body)
	}
	myAssignment := harness.request(t, client, http.MethodGet, "/v1/academy/assignments/"+assignmentID+"/submissions/me", nil, "")
	myAssignment.assertStatus(t, http.StatusOK)
	if !bytes.Contains(myAssignment.body, []byte(`"status":"passed"`)) || bytes.Contains(myAssignment.body, []byte(`"objectKey"`)) {
		t.Fatalf("learner graded assignment response = %s", myAssignment.body)
	}

	labClock.now = labOpensAt.Add(time.Minute)
	labList := harness.request(t, client, http.MethodGet, "/v1/academy/courses/"+string(course.ID)+"/labs", nil, "")
	labList.assertStatus(t, http.StatusOK)
	if !bytes.Contains(labList.body, []byte(`"title":"Recover the failing deployment"`)) || bytes.Contains(labList.body, []byte(`"officialSolution"`)) {
		t.Fatalf("learner lab list visibility = %s", labList.body)
	}
	privatePublicRead := harness.request(t, client, http.MethodGet, "/v1/academy/labs/"+labID, nil, "")
	privatePublicRead.assertError(t, http.StatusNotFound, "ACADEMY_NOT_FOUND")
	submittedLab := harness.requestJSON(
		t, client, http.MethodPost, "/v1/academy/labs/"+labID+"/submissions",
		map[string]any{"proposedFix": "Restore the selector, roll back, and verify health."}, login.CSRFToken,
	)
	submittedLab.assertStatus(t, http.StatusCreated)
	labSubmissionID := responseNestedString(t, submittedLab.body, "data", "id")
	labRevisionID := responseNestedString(t, submittedLab.body, "data", "currentRevisionId")
	labClock.now = labClock.now.Add(time.Minute)
	reviewedLab := harness.requestJSON(
		t, instructorClient, http.MethodPost, "/v1/academy/lab-submissions/"+labSubmissionID+"/reviews",
		map[string]any{"expectedRevisionId": labRevisionID, "decision": "accepted", "feedback": "Complete production-safe recovery."}, instructorLogin.CSRFToken,
	)
	reviewedLab.assertStatus(t, http.StatusCreated)
	if !bytes.Contains(reviewedLab.body, []byte(`"status":"accepted"`)) {
		t.Fatalf("reviewed lab response = %s", reviewedLab.body)
	}
	labClock.now = labOpensAt.Add(24*time.Hour + time.Minute)
	selectedWinner := harness.requestJSON(
		t, instructorClient, http.MethodPost, "/v1/academy/lab-submissions/"+labSubmissionID+"/winner",
		map[string]any{"citation": "Clear diagnosis and safe recovery."}, instructorLogin.CSRFToken,
	)
	selectedWinner.assertStatus(t, http.StatusCreated)
	publicLab := harness.request(t, client, http.MethodGet, "/v1/academy/labs/"+labID, nil, "")
	publicLab.assertStatus(t, http.StatusOK)
	if !bytes.Contains(publicLab.body, []byte(`"officialSolution":"Restore the selector and verify health."`)) || !bytes.Contains(publicLab.body, []byte(`"proposedFix":"Restore the selector, roll back, and verify health."`)) || !bytes.Contains(publicLab.body, []byte(`"firstName":"Ada"`)) {
		t.Fatalf("public winner showcase = %s", publicLab.body)
	}
	labClock.now = labClock.now.Add(time.Minute)
	archivedLab := harness.request(t, instructorClient, http.MethodPost, "/v1/academy/labs/"+labID+"/archive", nil, instructorLogin.CSRFToken)
	archivedLab.assertStatus(t, http.StatusOK)
	archivedPublicLab := harness.request(t, client, http.MethodGet, "/v1/academy/labs/"+labID, nil, "")
	archivedPublicLab.assertStatus(t, http.StatusOK)
	if !bytes.Contains(archivedPublicLab.body, []byte(`"phase":"archived"`)) || !bytes.Contains(archivedPublicLab.body, []byte(`"proposedFix":"Restore the selector, roll back, and verify health."`)) {
		t.Fatalf("archived public winner showcase = %s", archivedPublicLab.body)
	}

	replayedWebhook := performEnrollmentE2EWebhook(
		t, harness, client, webhook, webhookSignature(webhook),
	)
	replayedWebhook.assertStatus(t, http.StatusOK)
	assertEnrollmentE2EDurability(
		t, ctx, pool, academy.ApplicationID(applicationID),
		failedToken, deliveredToken,
	)
	harness.assertSensitiveValuesAbsentFromLogs(t)
}

type enrollmentE2EAcademyIDs struct{}

func (enrollmentE2EAcademyIDs) NewID() (string, error) { return uuid.NewString(), nil }

type enrollmentE2EAcademyClock struct{ now time.Time }

func (clock *enrollmentE2EAcademyClock) Now() time.Time { return clock.now }

type enrollmentE2EIdentityPort struct {
	users         *identity.UserRepository
	authorization *identity.AuthorizationService
}

func (port enrollmentE2EIdentityPort) IsEligibleApplicant(
	ctx context.Context,
	userID academy.UserID,
) (bool, error) {
	user, err := port.users.FindByID(ctx, identity.UserID(userID))
	if errors.Is(err, identity.ErrUserNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return user.Status == identity.UserStatusPending ||
		user.Status == identity.UserStatusActive, nil
}

func (port enrollmentE2EIdentityPort) HasPermission(
	ctx context.Context,
	userID academy.UserID,
	permission string,
) (bool, error) {
	return port.authorization.HasPermission(ctx, identity.UserID(userID), permission)
}

func seedEnrollmentE2EIdentity(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
) enrollmentE2EIdentityPort {
	t.Helper()
	base := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Microsecond)
	seedHarness := &identityE2EHarness{ctx: ctx, pool: pool}
	seedHarness.createActiveUser(
		t, enrollmentE2EAdminUserID, enrollmentE2EAdminCredential,
		enrollmentE2EAdminEmail, enrollmentE2EAdminPassword, true, base,
	)
	seedHarness.createActiveUser(
		t, enrollmentE2EInstructorUserID, enrollmentE2EInstructorCred,
		enrollmentE2EInstructorEmail, enrollmentE2EInstructorPassword, true, base,
	)
	repository := identity.NewAuthorizationRepository(pool)
	for _, role := range []identity.Role{
		{ID: enrollmentE2EAdminRole, Key: identity.PrivilegedRoleAdministrator, Name: "Platform administrator", Description: "Administers the Academy paid-enrollment journey.", System: true, CreatedAt: base, UpdatedAt: base},
		{ID: enrollmentE2EInstructorRole, Key: identity.PrivilegedRoleInstructor, Name: "Academy instructor", Description: "Authors assigned course curriculum.", System: true, CreatedAt: base, UpdatedAt: base},
	} {
		if _, err := repository.CreateRole(ctx, role); err != nil && !errors.Is(err, identity.ErrRoleKeyAlreadyExists) && !errors.Is(err, identity.ErrRoleAlreadyExists) {
			t.Fatalf("create enrollment E2E role %s: %v", role.Key, err)
		}
	}
	permissions := []identity.Permission{
		{ID: enrollmentE2ECohortPermission, Key: academy.PermissionCohortAdminister, Name: "Administer cohorts", Description: "Controls cohort lifecycle.", CreatedAt: base, UpdatedAt: base},
		{ID: enrollmentE2ECoursePermission, Key: academy.PermissionCourseAdminister, Name: "Administer courses", Description: "Controls courses and instructors.", CreatedAt: base, UpdatedAt: base},
		{ID: enrollmentE2EManagePermission, Key: academy.PermissionCurriculumManage, Name: "Manage curriculum", Description: "Creates assigned course curriculum.", CreatedAt: base, UpdatedAt: base},
		{ID: enrollmentE2EReviewPermission, Key: academy.PermissionCurriculumReview, Name: "Review curriculum", Description: "Reviews submitted curriculum.", CreatedAt: base, UpdatedAt: base},
		{ID: enrollmentE2ESessionPermission, Key: academy.PermissionSessionManage, Name: "Manage class sessions", Description: "Manages assigned course class sessions.", CreatedAt: base, UpdatedAt: base},
		{ID: enrollmentE2EAssignmentPermission, Key: academy.PermissionAssignmentManage, Name: "Manage assignments", Description: "Manages assigned course assignments and grading.", CreatedAt: base, UpdatedAt: base},
		{ID: enrollmentE2ELabPermission, Key: academy.PermissionLabManage, Name: "Manage Break-It Labs", Description: "Manages assigned course labs and reviews.", CreatedAt: base, UpdatedAt: base},
		{ID: enrollmentE2EDiscussionPermission, Key: academy.PermissionDiscussionModerate, Name: "Moderate discussions", Description: "Moderates assigned course discussions.", CreatedAt: base, UpdatedAt: base},
	}
	for _, permission := range permissions {
		if _, err := repository.CreatePermission(ctx, permission); err != nil && !errors.Is(err, identity.ErrPermissionKeyAlreadyExists) && !errors.Is(err, identity.ErrPermissionAlreadyExists) {
			t.Fatalf("create enrollment E2E permission %s: %v", permission.Key, err)
		}
	}
	grantAt := base.Add(2 * time.Second)
	for _, permissionID := range []identity.PermissionID{
		enrollmentE2ECohortPermission, enrollmentE2ECoursePermission,
		enrollmentE2EReviewPermission,
	} {
		if _, err := repository.GrantPermission(ctx, identity.RolePermission{
			RoleID: enrollmentE2EAdminRole, PermissionID: permissionID,
			GrantedAt: grantAt,
		}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
			t.Fatalf("grant administrator permission %s: %v", permissionID, err)
		}
	}
	if _, err := repository.GrantPermission(ctx, identity.RolePermission{
		RoleID:       enrollmentE2EInstructorRole,
		PermissionID: enrollmentE2EManagePermission, GrantedAt: grantAt,
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant instructor curriculum permission: %v", err)
	}
	if _, err := repository.GrantPermission(ctx, identity.RolePermission{
		RoleID: enrollmentE2EInstructorRole, PermissionID: enrollmentE2ESessionPermission,
		GrantedAt: grantAt,
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant instructor class-session permission: %v", err)
	}
	if _, err := repository.GrantPermission(ctx, identity.RolePermission{
		RoleID: enrollmentE2EInstructorRole, PermissionID: enrollmentE2EAssignmentPermission,
		GrantedAt: grantAt,
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant instructor assignment permission: %v", err)
	}
	if _, err := repository.GrantPermission(ctx, identity.RolePermission{
		RoleID: enrollmentE2EInstructorRole, PermissionID: enrollmentE2ELabPermission,
		GrantedAt: grantAt,
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant instructor lab permission: %v", err)
	}
	if _, err := repository.GrantPermission(ctx, identity.RolePermission{
		RoleID: enrollmentE2EInstructorRole, PermissionID: enrollmentE2EDiscussionPermission,
		GrantedAt: grantAt,
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant instructor discussion permission: %v", err)
	}
	for _, assignment := range []identity.RoleAssignment{
		{ID: enrollmentE2EAdminAssignment, UserID: enrollmentE2EAdminUserID, RoleID: enrollmentE2EAdminRole, GrantedAt: grantAt},
		{ID: enrollmentE2EInstructorAssignment, UserID: enrollmentE2EInstructorUserID, RoleID: enrollmentE2EInstructorRole, GrantedAt: grantAt},
	} {
		if _, err := repository.AssignRole(ctx, assignment); err != nil {
			t.Fatalf("assign enrollment E2E role: %v", err)
		}
	}
	authorization, err := identity.NewPostgreSQLAuthorizationService(pool)
	if err != nil {
		t.Fatalf("construct enrollment E2E authorization: %v", err)
	}
	return enrollmentE2EIdentityPort{
		users: identity.NewUserRepository(pool), authorization: authorization,
	}
}

func createEnrollmentE2ECatalogueOverHTTP(
	t *testing.T,
	harness *identityE2EHarness,
	adminClient *http.Client,
	adminCSRF string,
	instructorClient *http.Client,
	instructorCSRF string,
) (academy.Cohort, academy.Course, string) {
	t.Helper()
	now := time.Now().UTC()
	cohortResponse := harness.requestJSON(
		t, adminClient, http.MethodPost, "/v1/academy/cohorts",
		map[string]any{
			"code": "cohort-enrollment-e2e", "name": "Cohort Enrollment E2E",
			"description": "Complete paid enrollment journey", "capacity": 25,
			"applicationsOpenAt":  now.Add(-time.Hour),
			"applicationsCloseAt": now.Add(5 * time.Minute),
			"startsAt":            now.Add(10 * time.Minute),
			"endsAt":              now.Add(30 * 24 * time.Hour),
		}, adminCSRF,
	)
	cohortResponse.assertStatus(t, http.StatusCreated)
	cohortID := academy.CohortID(responseNestedString(t, cohortResponse.body, "data", "id"))
	courseResponse := harness.requestJSON(
		t, adminClient, http.MethodPost,
		"/v1/academy/cohorts/"+string(cohortID)+"/courses",
		map[string]any{
			"leadInstructorUserId": enrollmentE2EInstructorUserID,
			"code":                 "devops-e2e", "name": "DevOps Engineering E2E",
			"description": "Production DevOps", "tuitionAmountMinor": 25_000_000,
		}, adminCSRF,
	)
	courseResponse.assertStatus(t, http.StatusCreated)
	courseID := academy.CourseID(responseNestedString(t, courseResponse.body, "data", "course", "id"))
	curriculumResponse := harness.requestJSON(
		t, instructorClient, http.MethodPost,
		"/v1/academy/courses/"+string(courseID)+"/curricula",
		map[string]any{}, instructorCSRF,
	)
	curriculumResponse.assertStatus(t, http.StatusCreated)
	curriculumID := responseNestedString(t, curriculumResponse.body, "data", "id")
	curriculumUpdatedAt := responseNestedString(t, curriculumResponse.body, "data", "updatedAt")
	content := harness.requestJSON(
		t, instructorClient, http.MethodPut,
		"/v1/academy/curricula/"+curriculumID+"/content",
		map[string]any{
			"expectedUpdatedAt": curriculumUpdatedAt,
			"weeks": []map[string]any{{
				"title": "DevOps foundations", "summary": "Build production-ready delivery foundations.",
				"materials": []map[string]any{{
					"kind": "repository", "title": "Course repository",
					"url": "https://github.com/Kybern-Nexus/course-platform", "description": "Starter exercises.",
				}},
			}},
		}, instructorCSRF,
	)
	content.assertStatus(t, http.StatusOK)
	if !bytes.Contains(content.body, []byte(`"title":"DevOps foundations"`)) {
		t.Fatalf("curriculum content response omitted week: %s", content.body)
	}
	var contentEnvelope struct {
		Data struct {
			Weeks []struct {
				ID string `json:"id"`
			} `json:"weeks"`
		} `json:"data"`
	}
	content.decode(t, &contentEnvelope)
	if len(contentEnvelope.Data.Weeks) != 1 || contentEnvelope.Data.Weeks[0].ID == "" {
		t.Fatalf("curriculum content omitted week identity: %s", content.body)
	}
	submitted := harness.request(
		t, instructorClient, http.MethodPost,
		"/v1/academy/curricula/"+curriculumID+"/submit", nil, instructorCSRF,
	)
	submitted.assertStatus(t, http.StatusOK)
	reviewed := harness.requestJSON(
		t, adminClient, http.MethodPost,
		"/v1/academy/curricula/"+curriculumID+"/reviews",
		map[string]string{"decision": "approved"}, adminCSRF,
	)
	reviewed.assertStatus(t, http.StatusOK)
	published := harness.requestJSON(
		t, adminClient, http.MethodPost,
		"/v1/academy/courses/"+string(courseID)+"/publish",
		map[string]string{"curriculumVersionId": curriculumID}, adminCSRF,
	)
	published.assertStatus(t, http.StatusOK)
	meetingURL := "https://meet.example.test/e2e?pwd=private"
	harness.rememberSensitive(meetingURL)
	scheduled := harness.requestJSON(
		t, instructorClient, http.MethodPost,
		"/v1/academy/courses/"+string(courseID)+"/sessions",
		map[string]any{
			"curriculumWeekId": contentEnvelope.Data.Weeks[0].ID,
			"title":            "Live platform foundations", "meetingUrl": meetingURL,
			"startsAt": now.Add(12 * time.Minute), "endsAt": now.Add(2 * time.Hour),
		}, instructorCSRF,
	)
	scheduled.assertStatus(t, http.StatusCreated)
	classSessionID := responseNestedString(t, scheduled.body, "data", "id")
	opened := harness.request(
		t, adminClient, http.MethodPost,
		"/v1/academy/cohorts/"+string(cohortID)+"/open-applications", nil,
		adminCSRF,
	)
	opened.assertStatus(t, http.StatusOK)

	store := academy.NewPostgreSQLAdministrationStore(harness.pool)
	cohort, err := store.FindCohort(harness.ctx, cohortID)
	if err != nil {
		t.Fatalf("read HTTP-created cohort: %v", err)
	}
	course, err := store.FindCourse(harness.ctx, courseID)
	if err != nil {
		t.Fatalf("read HTTP-created course: %v", err)
	}
	return cohort, course, classSessionID
}

func performEnrollmentE2EWebhook(
	t *testing.T,
	harness *identityE2EHarness,
	client *http.Client,
	body []byte,
	signature string,
) identityE2EResponse {
	t.Helper()
	request, err := http.NewRequestWithContext(
		harness.ctx, http.MethodPost, harness.server.URL+paystackWebhookPath,
		bytes.NewReader(body),
	)
	if err != nil {
		t.Fatalf("create Paystack webhook request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Paystack-Signature", signature)
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("perform Paystack webhook: %v", err)
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		t.Fatalf("read Paystack webhook response: %v", err)
	}
	return identityE2EResponse{
		status: response.StatusCode, header: response.Header.Clone(), body: responseBody,
		cookies: response.Cookies(),
	}
}

type enrollmentE2ERetryingSender struct {
	forward   notification.Sender
	mu        sync.Mutex
	failed    string
	delivered chan notification.Message
}

func newEnrollmentE2ERetryingSender() *enrollmentE2ERetryingSender {
	return &enrollmentE2ERetryingSender{delivered: make(chan notification.Message, 1)}
}

func (*enrollmentE2ERetryingSender) Ready(context.Context) error { return nil }

func (sender *enrollmentE2ERetryingSender) Send(
	ctx context.Context,
	message notification.Message,
) error {
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if message.Action == nil {
		return errors.New("passwordless learner notification omitted setup action")
	}
	if sender.failed == "" {
		sender.failed = message.Action.Secret.Encoded()
		return errors.New("forced first notification delivery failure")
	}
	if sender.forward != nil {
		if err := sender.forward.Send(ctx, message); err != nil {
			return err
		}
	}
	sender.delivered <- message
	return nil
}

func (sender *enrollmentE2ERetryingSender) failedToken() string {
	sender.mu.Lock()
	defer sender.mu.Unlock()
	return sender.failed
}

func waitForEnrollmentE2EEvent(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	eventID string,
) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var status string
		err := pool.QueryRow(ctx, `
			SELECT status FROM shared.outbox_events WHERE id = $1::uuid`, eventID,
		).Scan(&status)
		if err == nil && status == outbox.StatusCompleted {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("wait for notification event completion: %v (status %q, error %v)", ctx.Err(), status, err)
		case <-ticker.C:
		}
	}
}

func assertEnrollmentE2EDurability(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	applicationID academy.ApplicationID,
	failedToken string,
	deliveredToken string,
) {
	t.Helper()
	failedSecret, err := identity.NewOneTimeSecretToken(failedToken)
	if err != nil {
		t.Fatalf("parse failed setup token: %v", err)
	}
	failedDigest, _ := failedSecret.Digest()
	deliveredSecret, err := identity.NewOneTimeSecretToken(deliveredToken)
	if err != nil {
		t.Fatalf("parse delivered setup token: %v", err)
	}
	deliveredDigest, _ := deliveredSecret.Digest()
	failedBytes, deliveredBytes := failedDigest.Bytes(), deliveredDigest.Bytes()
	defer clear(failedBytes)
	defer clear(deliveredBytes)

	var enrollments, studentRoles, paymentEvents, activationEvents int
	var paymentAttempts, activationAttempts int
	var receipts, allocations, webhookReceipts, credentials, rawSecretLeaks int
	var enrollmentStatus, failedStatus, failedReason, deliveredStatus string
	if err := pool.QueryRow(ctx, `
		SELECT
		    (SELECT COUNT(*) FROM academy.enrollments WHERE application_id = $1::uuid),
		    (SELECT status FROM academy.enrollments WHERE application_id = $1::uuid),
		    (SELECT COUNT(*) FROM auth.role_assignments AS assignment
		       JOIN auth.roles AS role ON role.id = assignment.role_id
		       JOIN academy.applications AS application ON application.applicant_user_id = assignment.user_id
		      WHERE application.id = $1::uuid AND role.role_key = 'academy.student'
		        AND assignment.revoked_at IS NULL),
		    (SELECT COUNT(*) FROM shared.outbox_events
		      WHERE event_type = 'billing.payment.received.v1'
		        AND payload->>'subjectId' = $1::text),
		    (SELECT attempts FROM shared.outbox_events
		      WHERE event_type = 'billing.payment.received.v1'
		        AND payload->>'subjectId' = $1::text),
		    (SELECT COUNT(*) FROM shared.outbox_events
		      WHERE event_type = 'academy.enrollment.activated.v1'
		        AND payload->>'applicationId' = $1::text),
		    (SELECT attempts FROM shared.outbox_events
		      WHERE event_type = 'academy.enrollment.activated.v1'
		        AND payload->>'applicationId' = $1::text),
		    (SELECT COUNT(*) FROM billing.receipts AS receipt
		       JOIN billing.transactions AS transaction ON transaction.id = receipt.transaction_id
		       JOIN billing.payments AS payment ON payment.id = transaction.payment_id
		      WHERE payment.subject_id = $1::uuid),
		    (SELECT COUNT(*) FROM billing.allocations AS allocation
		       JOIN billing.transactions AS transaction ON transaction.id = allocation.transaction_id
		       JOIN billing.payments AS payment ON payment.id = transaction.payment_id
		      WHERE payment.subject_id = $1::uuid),
		    (SELECT COUNT(*) FROM billing.webhook_receipts AS webhook
		       JOIN billing.transactions AS transaction ON transaction.id = webhook.transaction_id
		       JOIN billing.payments AS payment ON payment.id = transaction.payment_id
		      WHERE payment.subject_id = $1::uuid),
		    (SELECT COUNT(*) FROM auth.credentials AS credential
		       JOIN academy.applications AS application ON application.applicant_user_id = credential.user_id
		      WHERE application.id = $1::uuid AND credential.status = 'active'),
		    (SELECT status FROM auth.one_time_secrets WHERE secret_digest = $2),
		    (SELECT revocation_reason FROM auth.one_time_secrets WHERE secret_digest = $2),
		    (SELECT status FROM auth.one_time_secrets WHERE secret_digest = $3),
		    (SELECT COUNT(*) FROM shared.outbox_events
		      WHERE payload::text LIKE '%' || $4 || '%'
		         OR payload::text LIKE '%' || $5 || '%')`,
		applicationID, failedBytes, deliveredBytes, failedToken, deliveredToken,
	).Scan(
		&enrollments, &enrollmentStatus, &studentRoles,
		&paymentEvents, &paymentAttempts, &activationEvents, &activationAttempts,
		&receipts, &allocations, &webhookReceipts, &credentials,
		&failedStatus, &failedReason, &deliveredStatus, &rawSecretLeaks,
	); err != nil {
		t.Fatalf("query full enrollment durability evidence: %v", err)
	}
	if enrollments != 1 || enrollmentStatus != "active" || studentRoles != 1 ||
		paymentEvents != 1 || paymentAttempts != 1 ||
		activationEvents != 1 || activationAttempts != 2 || receipts != 1 ||
		allocations != 1 || webhookReceipts != 1 || credentials != 1 ||
		failedStatus != "revoked" || failedReason != "notification_delivery_failed" ||
		deliveredStatus != "consumed" ||
		rawSecretLeaks != 0 {
		t.Fatalf(
			"enrollment durability = enrollments:%d/%s roles:%d events:%d/%d,%d/%d financial:%d/%d/%d credentials:%d setup:%s/%s/%s leaks:%d",
			enrollments, enrollmentStatus, studentRoles,
			paymentEvents, paymentAttempts, activationEvents, activationAttempts,
			receipts, allocations, webhookReceipts, credentials,
			failedStatus, failedReason, deliveredStatus, rawSecretLeaks,
		)
	}

	var applicantCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM academy.applications WHERE id = $1::uuid`, applicationID,
	).Scan(&applicantCount); err != nil || applicantCount != 1 {
		t.Fatalf("resumable application count/error = %d/%v", applicantCount, err)
	}
	var leakedEmail int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM shared.outbox_events
		WHERE payload::text LIKE '%learner-e2e@example.com%'`,
	).Scan(&leakedEmail); err != nil || leakedEmail != 0 {
		t.Fatalf("private applicant email leaks/error = %d/%v", leakedEmail, err)
	}
	if strings.Contains(failedSecret.String(), failedToken) ||
		strings.Contains(deliveredSecret.String(), deliveredToken) {
		t.Fatal("sensitive token String method exposed the raw value")
	}
}

func performAssignmentUpload(t *testing.T, harness *identityE2EHarness, client *http.Client, assignmentID, csrf, filename string, contents []byte) identityE2EResponse {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(contents); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(harness.ctx, http.MethodPost, harness.server.URL+"/v1/academy/assignments/"+assignmentID+"/files", &body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Origin", identityE2EOrigin)
	request.Header.Set("X-CSRF-Token", csrf)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	contents, err = io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	return identityE2EResponse{status: response.StatusCode, header: response.Header.Clone(), body: contents}
}
