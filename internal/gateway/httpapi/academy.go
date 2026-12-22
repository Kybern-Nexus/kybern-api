package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/enrollmentbilling"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/enrollmentcheckout"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/instructoradmin"
)

const (
	maximumAcademyRequestBytes           = 32 * 1024
	maximumCurriculumContentRequestBytes = 256 * 1024
)

var ErrInvalidAcademyAPI = errors.New("invalid Gateway Academy API")

type AcademyAdministrationUseCases interface {
	CreateCohort(context.Context, academy.CreateCohortInput) (academy.Cohort, error)
	CreateCourse(context.Context, academy.CreateCourseInput) (academy.Course, academy.CourseInstructorAssignment, error)
	CreateCurriculum(context.Context, academy.CreateCurriculumInput) (academy.CurriculumVersion, error)
	CloneCurriculum(context.Context, academy.CloneCurriculumInput) (academy.CurriculumVersion, error)
	SubmitCurriculum(context.Context, academy.CurriculumMutationInput) (academy.CurriculumVersion, error)
	RequestCurriculumChanges(context.Context, academy.RequestCurriculumChangesInput) (academy.CurriculumVersion, academy.CurriculumReview, error)
	ApproveCurriculum(context.Context, academy.CurriculumMutationInput) (academy.CurriculumVersion, academy.CurriculumReview, error)
	PublishCourse(context.Context, academy.CourseCurriculumInput) (academy.Course, error)
	OpenCohortApplications(context.Context, academy.CohortMutationInput) (academy.Cohort, error)
}

type AcademyApplicationUseCases interface {
	StartOrResumeApplication(context.Context, academy.StartOrResumeApplicationInput) (academy.ApplicationProgress, error)
	GetApplicationProgress(context.Context, academy.UserID, academy.CourseID) (academy.ApplicationProgress, error)
	SaveApplicationDraft(context.Context, academy.SaveApplicationDraftInput) (academy.ApplicationProgress, error)
	SubmitApplicationForPayment(context.Context, academy.ApplicationMutationInput) (academy.ApplicationSubmission, error)
	RenewApplication(context.Context, academy.ApplicationMutationInput) (academy.Application, academy.SeatReservation, error)
	WithdrawApplication(context.Context, academy.ApplicationMutationInput) (academy.Application, error)
	ListLearnerEnrollments(context.Context, academy.UserID, int) ([]academy.LearnerEnrollment, error)
}

type AcademyCatalogUseCases interface {
	ListPublicCohorts(context.Context, int, int, time.Time) (academy.PublicCatalogPage[academy.Cohort], error)
	ListPublicCourses(context.Context, academy.CohortID, int, int, time.Time) (academy.PublicCatalogPage[academy.Course], error)
}

type CurriculumContentUseCases interface {
	GetVersionContent(context.Context, academy.UserID, academy.CurriculumVersionID) (academy.CurriculumContentResult, error)
	ReplaceVersionContent(context.Context, academy.ReplaceCurriculumContentInput) (academy.CurriculumContentResult, error)
	GetPublishedCourseContent(context.Context, academy.UserID, academy.CourseID) (academy.CurriculumContentResult, error)
}

type CurriculumReviewReadUseCases interface {
	ListVersionReviews(context.Context, academy.UserID, academy.CurriculumVersionID, int, int) (academy.CurriculumReviewPage, error)
}

type ClassSessionUseCases interface {
	Create(context.Context, academy.CreateClassSessionInput) (academy.ClassSessionResult, error)
	Get(context.Context, academy.UserID, academy.ClassSessionID) (academy.ClassSessionResult, error)
	ListByCourse(context.Context, academy.UserID, academy.CourseID, int, int) (academy.ClassSessionPage, error)
	Reschedule(context.Context, academy.RescheduleClassSessionInput) (academy.ClassSessionResult, error)
	Cancel(context.Context, academy.CancelClassSessionInput) (academy.ClassSessionResult, error)
	PublishRecording(context.Context, academy.PublishSessionRecordingInput) (academy.ClassSessionResult, error)
}

type AttendanceUseCases interface {
	Join(context.Context, academy.UserID, academy.ClassSessionID) (academy.JoinClassSessionResult, error)
	History(context.Context, academy.UserID, academy.CourseID, int, int) (academy.AttendanceHistory, error)
	ListSession(context.Context, academy.UserID, academy.ClassSessionID, int, int) (academy.AttendancePage, error)
}

type AssignmentUseCases interface {
	Create(context.Context, academy.CreateAssignmentInput) (academy.AssignmentResult, error)
	Update(context.Context, academy.UpdateAssignmentInput) (academy.AssignmentResult, error)
	List(context.Context, academy.UserID, academy.CourseID, int, int) (academy.AssignmentPage, bool, error)
	Submit(context.Context, academy.SubmitAssignmentInput) (academy.AssignmentSubmissionResult, error)
	MySubmission(context.Context, academy.UserID, academy.AssignmentID) (academy.AssignmentSubmissionResult, error)
	ListSubmissions(context.Context, academy.UserID, academy.AssignmentID, int, int) (academy.AssignmentSubmissionPage, error)
	Grade(context.Context, academy.GradeAssignmentInput) (academy.AssignmentSubmissionResult, academy.AssignmentGrade, error)
}

type LabUseCases interface {
	Create(context.Context, academy.CreateLabInput) (academy.LabResult, error)
	Update(context.Context, academy.UpdateLabInput) (academy.LabResult, error)
	Publish(context.Context, academy.UserID, academy.BreakItLabID) (academy.LabResult, error)
	Archive(context.Context, academy.UserID, academy.BreakItLabID) (academy.LabResult, error)
	List(context.Context, academy.UserID, academy.CourseID, int, int) (academy.LabPage, bool, error)
	ListPublic(context.Context, int, int) (academy.LabPage, error)
	PublicDetail(context.Context, academy.BreakItLabID) (academy.PublicLabDetail, error)
	Submit(context.Context, academy.SubmitLabInput) (academy.LabSubmissionResult, error)
	MySubmission(context.Context, academy.UserID, academy.BreakItLabID) (academy.LabSubmissionResult, error)
	ListSubmissions(context.Context, academy.UserID, academy.BreakItLabID, int, int) (academy.LabSubmissionPage, error)
	Review(context.Context, academy.ReviewLabInput) (academy.LabSubmissionResult, academy.LabSubmissionReview, error)
	SelectWinner(context.Context, academy.SelectLabWinnerInput) (academy.LabSubmissionResult, academy.LabWinner, error)
}

type DiscussionUseCases interface {
	CreateThread(context.Context, academy.CreateDiscussionThreadInput) (academy.DiscussionThread, error)
	UpdateThread(context.Context, academy.UpdateDiscussionThreadInput) (academy.DiscussionThread, error)
	ResolveThread(context.Context, academy.DiscussionThreadMutationInput) (academy.DiscussionThread, error)
	RemoveThread(context.Context, academy.DiscussionThreadMutationInput) (academy.DiscussionThread, error)
	ListThreads(context.Context, academy.UserID, academy.CourseID, academy.DiscussionCategory, string, int, int) (academy.DiscussionPage, error)
	GetThread(context.Context, academy.UserID, academy.DiscussionThreadID, int, int) (academy.DiscussionDetail, int, error)
	CreateReply(context.Context, academy.CreateDiscussionReplyInput) (academy.DiscussionReply, error)
	UpdateReply(context.Context, academy.UpdateDiscussionReplyInput) (academy.DiscussionReply, error)
	RemoveReply(context.Context, academy.RemoveDiscussionReplyInput) (academy.DiscussionReply, error)
	SetReaction(context.Context, academy.DiscussionReactionInput) (academy.DiscussionReaction, bool, error)
	RemoveReaction(context.Context, academy.DiscussionReactionInput) (academy.DiscussionReaction, bool, error)
	EndorseReply(context.Context, academy.EndorseDiscussionReplyInput) (academy.DiscussionEndorsement, error)
}

type NotificationUseCases interface {
	List(context.Context, academy.UserID, bool, int, int, time.Time) (academy.NotificationPage, error)
	UnreadCount(context.Context, academy.UserID, time.Time) (int, error)
	MarkRead(context.Context, academy.UserID, academy.NotificationID, time.Time) (academy.Notification, error)
	MarkAllRead(context.Context, academy.UserID, time.Time) (int64, error)
	Preferences(context.Context, academy.UserID, time.Time) (academy.NotificationPreferences, error)
	ReplacePreferences(context.Context, academy.ReplaceNotificationPreferencesInput, time.Time) (academy.NotificationPreferences, error)
}

type EnrollmentCheckoutUseCases interface {
	Initialize(context.Context, academy.UserID, academy.ApplicationID) (billing.PaymentInitialization, error)
	InitializeInstallment(context.Context, academy.UserID, academy.EnrollmentID) (billing.PaymentInitialization, error)
}

type EnrollmentBillingUseCases interface {
	Get(context.Context, academy.UserID, academy.EnrollmentID) (enrollmentbilling.Summary, error)
}

type ApplicantAccessUseCases interface {
	RequestVerification(context.Context, string) (*identity.ApplicantAccessDelivery, error)
	Confirm(context.Context, string) (identity.CreatedApplicantSession, error)
	Verify(context.Context, string, string, bool) (identity.ApplicantSessionPrincipal, error)
	Revoke(context.Context, string) error
}

type ApplicantAccessDelivery interface {
	Ready(context.Context) error
	DeliverApplicantAccess(context.Context, identity.ApplicantAccessDelivery) error
}

type ManualPaymentUseCases interface {
	Record(context.Context, billing.RecordManualPaymentInput) (billing.ManualPaymentResult, error)
}

type DisciplineUseCases interface {
	Issue(context.Context, academy.IssueDisciplinaryActionInput) (academy.DisciplinaryAction, error)
	Resolve(context.Context, academy.ResolveDisciplinaryActionInput) (academy.DisciplinaryAction, error)
	List(context.Context, academy.UserID, academy.EnrollmentID, int) ([]academy.DisciplinaryAction, error)
}

type CapstoneUseCases interface {
	Save(context.Context, academy.SaveCapstoneInput) (academy.Capstone, error)
	Submit(context.Context, academy.SubmitCapstoneInput) (academy.Capstone, error)
	Mine(context.Context, academy.UserID, academy.EnrollmentID) (academy.Capstone, error)
	Queue(context.Context, academy.UserID, int, int) (academy.CapstonePage, error)
	ReviewDetail(context.Context, academy.UserID, academy.CapstoneID) (academy.Capstone, error)
	RequestChanges(context.Context, academy.ReviewCapstoneInput) (academy.Capstone, error)
	Approve(context.Context, academy.ReviewCapstoneInput) (academy.GraduationResult, error)
	PublicAlumni(context.Context, int, int) (academy.AlumniPage, error)
	PublicAlumniBySlug(context.Context, string) (academy.AlumniProfile, error)
	UnpublishAlumni(context.Context, academy.AlumniMutationInput) (academy.AlumniProfile, error)
}

type ReportingUseCases interface {
	Overview(context.Context, academy.UserID, *academy.CohortID, int, int) (academy.AcademyAdministrationOverview, error)
	Course(context.Context, academy.UserID, academy.CourseID) (academy.CourseAdministrationSnapshot, error)
	Enrollments(context.Context, academy.UserID, academy.CourseID, *academy.EnrollmentStatus, int, int) (academy.EnrollmentAdministrationPage, error)
	Enrollment(context.Context, academy.UserID, academy.EnrollmentID) (academy.EnrollmentAdministrationSnapshot, error)
}

type AcademyAPI struct {
	paymentRecovery interface {
		CheckEnrollment(context.Context, billing.UserID, billing.SubjectID) (string, error)
	}
	applicantEntry interface {
		HasPassword(context.Context, identity.UserID) (bool, error)
	}
	browserCSRFFetcher interface {
		BrowserCSRF(context.Context, string) (identity.CSRFSecret, error)
	}
	instructors       *instructoradmin.Service
	qaFixtures        AcademyQAFixtureUseCases
	workspace         AcademyWorkspaceUseCases
	logger            *slog.Logger
	sessions          *SessionMiddleware
	admin             AcademyAdministrationUseCases
	applications      AcademyApplicationUseCases
	catalog           AcademyCatalogUseCases
	checkout          EnrollmentCheckoutUseCases
	billingSummary    EnrollmentBillingUseCases
	curriculum        CurriculumContentUseCases
	classSessions     ClassSessionUseCases
	attendance        AttendanceUseCases
	assignments       AssignmentUseCases
	assignmentMedia   AssignmentMediaUseCases
	labs              LabUseCases
	discussions       DiscussionUseCases
	notifications     NotificationUseCases
	policy            *BrowserPolicy
	access            ApplicantAccessUseCases
	delivery          ApplicantAccessDelivery
	manualPayments    ManualPaymentUseCases
	discipline        DisciplineUseCases
	capstones         CapstoneUseCases
	certificates      CertificateUseCases
	learningHistory   LearningHistoryUseCases
	assignmentHistory AssignmentHistoryUseCases
	historicalFiles   HistoricalFileUseCases
	reporting         ReportingUseCases
	clock             func() time.Time
}

func (api *AcademyAPI) ConfigureEnrollmentBilling(service EnrollmentBillingUseCases) error {
	if api == nil || service == nil {
		return ErrInvalidAcademyAPI
	}
	api.billingSummary = service
	return nil
}

func (api *AcademyAPI) ConfigureManualPayments(service ManualPaymentUseCases) error {
	if api == nil || service == nil {
		return ErrInvalidAcademyAPI
	}
	api.manualPayments = service
	return nil
}

func (api *AcademyAPI) ConfigureDiscipline(service DisciplineUseCases) error {
	if api == nil || service == nil {
		return ErrInvalidAcademyAPI
	}
	api.discipline = service
	return nil
}

func (api *AcademyAPI) ConfigureCapstones(service CapstoneUseCases) error {
	if api == nil || service == nil {
		return ErrInvalidAcademyAPI
	}
	api.capstones = service
	return nil
}

func (api *AcademyAPI) ConfigureReporting(service ReportingUseCases) error {
	if api == nil || service == nil {
		return ErrInvalidAcademyAPI
	}
	api.reporting = service
	return nil
}

func (api *AcademyAPI) ConfigureNotifications(notifications NotificationUseCases) error {
	if api == nil || notifications == nil {
		return ErrInvalidAcademyAPI
	}
	api.notifications = notifications
	return nil
}

func (api *AcademyAPI) ConfigureAssignments(assignments AssignmentUseCases) error {
	if api == nil || assignments == nil {
		return ErrInvalidAcademyAPI
	}
	api.assignments = assignments
	return nil
}

func (api *AcademyAPI) ConfigureLabs(labs LabUseCases) error {
	if api == nil || labs == nil {
		return ErrInvalidAcademyAPI
	}
	api.labs = labs
	return nil
}

func (api *AcademyAPI) ConfigureDiscussions(discussions DiscussionUseCases) error {
	if api == nil || discussions == nil {
		return ErrInvalidAcademyAPI
	}
	api.discussions = discussions
	return nil
}

func (api *AcademyAPI) ConfigureAttendance(attendance AttendanceUseCases) error {
	if api == nil || attendance == nil {
		return ErrInvalidAcademyAPI
	}
	api.attendance = attendance
	return nil
}

func (api *AcademyAPI) ConfigureClassSessions(classSessions ClassSessionUseCases) error {
	if api == nil || classSessions == nil {
		return ErrInvalidAcademyAPI
	}
	api.classSessions = classSessions
	return nil
}

func (api *AcademyAPI) ConfigureCurriculumContent(curriculum CurriculumContentUseCases) error {
	if api == nil || curriculum == nil {
		return ErrInvalidAcademyAPI
	}
	api.curriculum = curriculum
	return nil
}

func (api *AcademyAPI) ConfigureApplicantAccess(policy *BrowserPolicy, access ApplicantAccessUseCases, delivery ApplicantAccessDelivery) error {
	if api == nil || policy == nil || access == nil {
		return ErrInvalidAcademyAPI
	}
	api.policy, api.access, api.delivery = policy, access, delivery
	return nil
}

func NewAcademyAPI(logger *slog.Logger, sessions *SessionMiddleware, admin AcademyAdministrationUseCases, applications AcademyApplicationUseCases, catalog AcademyCatalogUseCases, checkout EnrollmentCheckoutUseCases) (*AcademyAPI, error) {
	if logger == nil || sessions == nil || admin == nil || applications == nil || catalog == nil {
		return nil, ErrInvalidAcademyAPI
	}
	return &AcademyAPI{logger: logger, sessions: sessions, admin: admin, applications: applications, catalog: catalog, checkout: checkout, clock: time.Now}, nil
}

func (api *AcademyAPI) Register(mux *http.ServeMux) error {
	if api == nil || mux == nil {
		return ErrInvalidAcademyAPI
	}
	api.route(mux, "GET /v1/academy/cohorts", http.MethodGet, http.HandlerFunc(api.listCohorts), false)
	api.registerWorkspace(mux)
	api.registerInstructorAdministration(mux)
	api.route(mux, "GET /v1/academy/cohorts/{cohortID}/courses", http.MethodGet, http.HandlerFunc(api.listCourses), false)
	api.route(mux, "POST /v1/academy/cohorts", http.MethodPost, http.HandlerFunc(api.createCohort), true)
	api.route(mux, "POST /v1/academy/cohorts/{cohortID}/courses", http.MethodPost, http.HandlerFunc(api.createCourse), true)
	api.route(mux, "POST /v1/academy/cohorts/{cohortID}/open-applications", http.MethodPost, http.HandlerFunc(api.openApplications), true)
	api.route(mux, "POST /v1/academy/courses/{courseID}/curricula", http.MethodPost, http.HandlerFunc(api.createCurriculum), true)
	api.route(mux, "POST /v1/academy/curricula/{versionID}/submit", http.MethodPost, http.HandlerFunc(api.submitCurriculum), true)
	api.route(mux, "POST /v1/academy/curricula/{versionID}/reviews", http.MethodPost, http.HandlerFunc(api.reviewCurriculum), true)
	api.route(mux, "PUT /v1/admin/academy/courses/{courseID}/payment-options", http.MethodPut, http.HandlerFunc(api.changeCoursePaymentOptions), true)
	api.route(mux, "PUT /v1/admin/academy/courses/{courseID}/admissions", http.MethodPut, http.HandlerFunc(api.changeCourseAdmissions), true)
	api.route(mux, "POST /v1/academy/courses/{courseID}/publish", http.MethodPost, http.HandlerFunc(api.publishCourse), true)
	if api.curriculum != nil {
		api.curriculumRoute(mux, "GET /v1/academy/curricula/{versionID}/reviews", http.HandlerFunc(api.listCurriculumReviews), false)
		api.curriculumRoute(mux, "GET /v1/academy/curricula/{versionID}/content", http.HandlerFunc(api.getCurriculumContent), false)
		api.curriculumRoute(mux, "PUT /v1/academy/curricula/{versionID}/content", http.HandlerFunc(api.replaceCurriculumContent), true)
		api.curriculumRoute(mux, "GET /v1/academy/courses/{courseID}/curriculum", http.HandlerFunc(api.getPublishedCurriculum), false)
	}
	if api.classSessions != nil {
		api.curriculumRoute(mux, "POST /v1/academy/courses/{courseID}/sessions", http.HandlerFunc(api.createClassSession), true)
		api.curriculumRoute(mux, "GET /v1/academy/courses/{courseID}/sessions", http.HandlerFunc(api.listClassSessions), false)
		api.curriculumRoute(mux, "GET /v1/academy/sessions/{sessionID}", http.HandlerFunc(api.getClassSession), false)
		api.curriculumRoute(mux, "POST /v1/academy/sessions/{sessionID}/reschedule", http.HandlerFunc(api.rescheduleClassSession), true)
		api.curriculumRoute(mux, "POST /v1/academy/sessions/{sessionID}/cancel", http.HandlerFunc(api.cancelClassSession), true)
		api.curriculumRoute(mux, "POST /v1/academy/sessions/{sessionID}/recordings", http.HandlerFunc(api.publishSessionRecording), true)
	}
	if api.attendance != nil {
		api.curriculumRoute(mux, "POST /v1/academy/sessions/{sessionID}/join", http.HandlerFunc(api.joinClassSession), true)
		api.curriculumRoute(mux, "GET /v1/academy/sessions/{sessionID}/attendance", http.HandlerFunc(api.listSessionAttendance), false)
		api.curriculumRoute(mux, "GET /v1/academy/courses/{courseID}/attendance/me", http.HandlerFunc(api.getAttendanceHistory), false)
	}
	if api.assignmentMedia != nil {
		api.curriculumRoute(mux, "POST /v1/academy/assignments/{assignmentID}/files", http.HandlerFunc(api.uploadAssignmentFile), true)
		api.curriculumRoute(mux, "GET /v1/academy/assignment-submissions/{submissionID}/files/{fileID}", http.HandlerFunc(api.openAssignmentFile), false)
	}
	if api.assignments != nil {
		api.curriculumRoute(mux, "POST /v1/academy/courses/{courseID}/weeks/{weekID}/assignments", http.HandlerFunc(api.createAssignment), true)
		api.curriculumRoute(mux, "GET /v1/academy/courses/{courseID}/assignments", http.HandlerFunc(api.listAssignments), false)
		api.curriculumRoute(mux, "PUT /v1/academy/assignments/{assignmentID}", http.HandlerFunc(api.updateAssignment), true)
		api.curriculumRoute(mux, "POST /v1/academy/assignments/{assignmentID}/submissions", http.HandlerFunc(api.submitAssignment), true)
		api.curriculumRoute(mux, "GET /v1/academy/assignments/{assignmentID}/submissions/me", http.HandlerFunc(api.getMyAssignmentSubmission), false)
		api.curriculumRoute(mux, "GET /v1/academy/assignments/{assignmentID}/submissions", http.HandlerFunc(api.listAssignmentSubmissions), false)
		api.curriculumRoute(mux, "POST /v1/academy/assignment-submissions/{submissionID}/grades", http.HandlerFunc(api.gradeAssignmentSubmission), true)
	}
	if api.labs != nil {
		api.route(mux, "GET /v1/academy/labs", http.MethodGet, http.HandlerFunc(api.listPublicLabs), false)
		api.route(mux, "GET /v1/academy/labs/{labID}", http.MethodGet, http.HandlerFunc(api.getPublicLab), false)
		api.curriculumRoute(mux, "POST /v1/academy/courses/{courseID}/labs", http.HandlerFunc(api.createLab), true)
		api.curriculumRoute(mux, "GET /v1/academy/courses/{courseID}/labs", http.HandlerFunc(api.listLabs), false)
		api.curriculumRoute(mux, "PUT /v1/academy/labs/{labID}", http.HandlerFunc(api.updateLab), true)
		api.curriculumRoute(mux, "POST /v1/academy/labs/{labID}/publish", http.HandlerFunc(api.publishLab), true)
		api.curriculumRoute(mux, "POST /v1/academy/labs/{labID}/archive", http.HandlerFunc(api.archiveLab), true)
		api.curriculumRoute(mux, "POST /v1/academy/labs/{labID}/submissions", http.HandlerFunc(api.submitLab), true)
		api.curriculumRoute(mux, "GET /v1/academy/labs/{labID}/submissions/me", http.HandlerFunc(api.getMyLabSubmission), false)
		api.curriculumRoute(mux, "GET /v1/academy/labs/{labID}/submissions", http.HandlerFunc(api.listLabSubmissions), false)
		api.curriculumRoute(mux, "POST /v1/academy/lab-submissions/{submissionID}/reviews", http.HandlerFunc(api.reviewLabSubmission), true)
		api.curriculumRoute(mux, "POST /v1/academy/lab-submissions/{submissionID}/winner", http.HandlerFunc(api.selectLabWinner), true)
	}
	if api.discussions != nil {
		api.curriculumRoute(mux, "GET /v1/academy/courses/{courseID}/discussions", http.HandlerFunc(api.listDiscussionThreads), false)
		api.curriculumRoute(mux, "POST /v1/academy/courses/{courseID}/discussions", http.HandlerFunc(api.createDiscussionThread), true)
		api.curriculumRoute(mux, "GET /v1/academy/discussions/{threadID}", http.HandlerFunc(api.getDiscussionThread), false)
		api.curriculumRoute(mux, "PUT /v1/academy/discussions/{threadID}", http.HandlerFunc(api.updateDiscussionThread), true)
		api.curriculumRoute(mux, "DELETE /v1/academy/discussions/{threadID}", http.HandlerFunc(api.removeDiscussionThread), true)
		api.curriculumRoute(mux, "POST /v1/academy/discussions/{threadID}/resolve", http.HandlerFunc(api.resolveDiscussionThread), true)
		api.curriculumRoute(mux, "POST /v1/academy/discussions/{threadID}/replies", http.HandlerFunc(api.createDiscussionReply), true)
		api.curriculumRoute(mux, "PUT /v1/academy/discussion-replies/{replyID}", http.HandlerFunc(api.updateDiscussionReply), true)
		api.curriculumRoute(mux, "DELETE /v1/academy/discussion-replies/{replyID}", http.HandlerFunc(api.removeDiscussionReply), true)
		api.curriculumRoute(mux, "PUT /v1/academy/discussion-entities/{entityType}/{entityID}/reactions/{reactionType}", http.HandlerFunc(api.setDiscussionReaction), true)
		api.curriculumRoute(mux, "DELETE /v1/academy/discussion-entities/{entityType}/{entityID}/reactions/{reactionType}", http.HandlerFunc(api.removeDiscussionReaction), true)
		api.curriculumRoute(mux, "POST /v1/academy/discussion-replies/{replyID}/endorsements", http.HandlerFunc(api.endorseDiscussionReply), true)
	}
	if api.notifications != nil {
		api.curriculumRoute(mux, "GET /v1/academy/notifications", http.HandlerFunc(api.listNotifications), false)
		api.curriculumRoute(mux, "GET /v1/academy/notifications/unread-count", http.HandlerFunc(api.unreadNotificationCount), false)
		api.curriculumRoute(mux, "PUT /v1/academy/notifications/{notificationID}/read", http.HandlerFunc(api.markNotificationRead), true)
		api.curriculumRoute(mux, "PUT /v1/academy/notifications/read-all", http.HandlerFunc(api.markAllNotificationsRead), true)
		api.curriculumRoute(mux, "GET /v1/academy/notification-preferences", http.HandlerFunc(api.getNotificationPreferences), false)
		api.curriculumRoute(mux, "PUT /v1/academy/notification-preferences", http.HandlerFunc(api.replaceNotificationPreferences), true)
	}
	if api.manualPayments != nil {
		api.route(mux, "POST /v1/admin/billing/manual-payments", http.MethodPost, http.HandlerFunc(api.recordManualPayment), true)
	}
	if api.discipline != nil {
		api.route(mux, "POST /v1/admin/academy/enrollments/{enrollmentID}/disciplinary-actions", http.MethodPost, http.HandlerFunc(api.issueDisciplinaryAction), true)
		api.route(mux, "POST /v1/admin/academy/enrollments/{enrollmentID}/disciplinary-actions/{actionID}/resolve", http.MethodPost, http.HandlerFunc(api.resolveDisciplinaryAction), true)
		api.curriculumRoute(mux, "GET /v1/academy/enrollments/{enrollmentID}/disciplinary-actions", http.HandlerFunc(api.listDisciplinaryActions), false)
	}
	if api.learningHistory != nil {
		api.curriculumRoute(mux, "GET /v1/academy/enrollments/{enrollmentID}/history/sessions", http.HandlerFunc(api.getLearningHistory), false)
		mux.HandleFunc("/v1/academy/enrollments/{enrollmentID}/history/sessions", methodNotAllowed(http.MethodGet))
	}
	if api.assignmentHistory != nil {
		api.curriculumRoute(mux, "GET /v1/academy/enrollments/{enrollmentID}/history/assignments", http.HandlerFunc(api.getAssignmentHistory), false)
		mux.HandleFunc("/v1/academy/enrollments/{enrollmentID}/history/assignments", methodNotAllowed(http.MethodGet))
	}
	if api.historicalFiles != nil {
		api.curriculumRoute(mux, "GET /v1/academy/history/assignment-results/{resultID}/files/{fileID}", http.HandlerFunc(api.openHistoricalFile), false)
		mux.HandleFunc("/v1/academy/history/assignment-results/{resultID}/files/{fileID}", methodNotAllowed(http.MethodGet))
	}
	if api.certificates != nil {
		api.curriculumRoute(mux, "GET /v1/academy/enrollments/{enrollmentID}/certificate", http.HandlerFunc(api.getMyCertificate), false)
		api.curriculumRoute(mux, "GET /v1/academy/enrollments/{enrollmentID}/certificate/pdf", http.HandlerFunc(api.downloadCertificate), false)
		api.route(mux, "GET /v1/academy/certificates/{certificateID}/verify", http.MethodGet, http.HandlerFunc(api.verifyCertificate), false)
		mux.HandleFunc("/v1/academy/enrollments/{enrollmentID}/certificate", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/academy/enrollments/{enrollmentID}/certificate/pdf", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/academy/certificates/{certificateID}/verify", methodNotAllowed(http.MethodGet))
	}
	if api.capstones != nil {
		api.route(mux, "GET /v1/academy/alumni", http.MethodGet, http.HandlerFunc(api.listPublicAlumni), false)
		api.route(mux, "GET /v1/academy/alumni/{slug}", http.MethodGet, http.HandlerFunc(api.getPublicAlumni), false)
		api.curriculumRoute(mux, "PUT /v1/academy/enrollments/{enrollmentID}/capstone", http.HandlerFunc(api.saveCapstone), true)
		api.curriculumRoute(mux, "POST /v1/academy/enrollments/{enrollmentID}/capstone/submit", http.HandlerFunc(api.submitCapstone), true)
		api.curriculumRoute(mux, "GET /v1/academy/enrollments/{enrollmentID}/capstone", http.HandlerFunc(api.getMyCapstone), false)
		api.curriculumRoute(mux, "GET /v1/admin/academy/capstones", http.HandlerFunc(api.listSubmittedCapstones), false)
		api.curriculumRoute(mux, "GET /v1/admin/academy/capstones/{capstoneID}", http.HandlerFunc(api.getCapstoneReviewDetail), false)
		api.curriculumRoute(mux, "POST /v1/admin/academy/capstones/{capstoneID}/changes", http.HandlerFunc(api.requestCapstoneChanges), true)
		api.curriculumRoute(mux, "POST /v1/admin/academy/capstones/{capstoneID}/approve", http.HandlerFunc(api.approveCapstone), true)
		api.curriculumRoute(mux, "POST /v1/admin/academy/alumni/{profileID}/unpublish", http.HandlerFunc(api.unpublishAlumni), true)
	}
	if api.reporting != nil {
		api.curriculumRoute(mux, "GET /v1/admin/academy/reports/overview", http.HandlerFunc(api.academyReportOverview), false)
		api.curriculumRoute(mux, "GET /v1/admin/academy/reports/courses/{courseID}", http.HandlerFunc(api.academyCourseReport), false)
		api.curriculumRoute(mux, "GET /v1/admin/academy/reports/courses/{courseID}/enrollments", http.HandlerFunc(api.academyEnrollmentReports), false)
		api.curriculumRoute(mux, "GET /v1/admin/academy/reports/enrollments/{enrollmentID}", http.HandlerFunc(api.academyEnrollmentReport), false)
	}
	api.applicationRoute(mux, "POST /v1/academy/applications/start", http.HandlerFunc(api.startApplication), true)
	api.applicationRoute(mux, "GET /v1/academy/applications/payment-return", http.HandlerFunc(api.applicationPaymentReturn), false)
	api.applicationRoute(mux, "POST /v1/academy/applications/{applicationID}/payment-check", http.HandlerFunc(api.checkApplicationPayment), true)
	api.applicationRoute(mux, "GET /v1/academy/applications/progress", http.HandlerFunc(api.applicationProgress), false)
	api.applicationRoute(mux, "PUT /v1/academy/applications/{applicationID}/draft", http.HandlerFunc(api.saveDraft), true)
	api.applicationRoute(mux, "POST /v1/academy/applications/{applicationID}/submit", http.HandlerFunc(api.submitApplication), true)
	api.applicationRoute(mux, "POST /v1/academy/applications/{applicationID}/renew", http.HandlerFunc(api.renewApplication), true)
	api.applicationRoute(mux, "POST /v1/academy/applications/{applicationID}/withdraw", http.HandlerFunc(api.withdrawApplication), true)
	api.applicationRoute(mux, "POST /v1/academy/applications/{applicationID}/checkout", http.HandlerFunc(api.initializeCheckout), true)
	api.applicationRoute(mux, "POST /v1/academy/enrollments/{enrollmentID}/installment-checkout", http.HandlerFunc(api.initializeInstallmentCheckout), true)
	api.applicationRoute(mux, "GET /v1/academy/enrollments/me", http.HandlerFunc(api.listMyEnrollments), false)
	if api.billingSummary != nil {
		api.applicationRoute(mux, "GET /v1/academy/enrollments/{enrollmentID}/billing", http.HandlerFunc(api.getEnrollmentBilling), false)
	}
	if api.access != nil && api.policy != nil {
		api.applicantAccessRoute(mux, "GET /v1/academy/application-access/csrf", api.recoverApplicationCSRF)
		mux.HandleFunc("/v1/academy/application-access/csrf", methodNotAllowed(http.MethodGet))
		api.applicantAccessRoute(mux, "POST /v1/academy/application-access/request", api.requestApplicationAccess)
		api.applicantAccessRoute(mux, "POST /v1/academy/application-access/confirm", api.confirmApplicationAccess)
		api.applicantAccessRoute(mux, "POST /v1/academy/application-access/logout", api.logoutApplicationAccess)
		mux.HandleFunc("/v1/academy/application-access/request", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/academy/application-access/confirm", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/academy/application-access/logout", methodNotAllowed(http.MethodPost))
	}
	mux.HandleFunc("/v1/academy/cohorts", methodNotAllowed(http.MethodGet, http.MethodPost))
	mux.HandleFunc("/v1/academy/cohorts/{cohortID}/courses", methodNotAllowed(http.MethodGet, http.MethodPost))
	for _, path := range []string{
		"/v1/academy/cohorts/{cohortID}/open-applications",
		"/v1/academy/courses/{courseID}/curricula",
		"/v1/academy/curricula/{versionID}/submit",
		"/v1/academy/courses/{courseID}/publish",
		"/v1/academy/applications/start",
		"/v1/academy/applications/{applicationID}/submit",
		"/v1/academy/applications/{applicationID}/renew",
		"/v1/academy/applications/{applicationID}/withdraw",
		"/v1/academy/applications/{applicationID}/checkout",
		"/v1/academy/enrollments/{enrollmentID}/installment-checkout",
		"/v1/admin/billing/manual-payments",
		"/v1/admin/academy/enrollments/{enrollmentID}/disciplinary-actions",
		"/v1/admin/academy/enrollments/{enrollmentID}/disciplinary-actions/{actionID}/resolve",
	} {
		mux.HandleFunc(path, methodNotAllowed(http.MethodPost))
	}
	mux.HandleFunc("/v1/academy/curricula/{versionID}/reviews", methodNotAllowed(http.MethodGet, http.MethodPost))
	mux.HandleFunc("/v1/academy/applications/progress", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("/v1/academy/applications/{applicationID}/draft", methodNotAllowed(http.MethodPut))
	mux.HandleFunc("/v1/academy/enrollments/me", methodNotAllowed(http.MethodGet))

	if api.billingSummary != nil {
		mux.HandleFunc("/v1/academy/enrollments/{enrollmentID}/billing", methodNotAllowed(http.MethodGet))
	}
	if api.discipline != nil {
		mux.HandleFunc("/v1/academy/enrollments/{enrollmentID}/disciplinary-actions", methodNotAllowed(http.MethodGet))
	}
	if api.capstones != nil {
		mux.HandleFunc("/v1/academy/alumni", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/academy/alumni/{slug}", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/academy/enrollments/{enrollmentID}/capstone", methodNotAllowed(http.MethodGet, http.MethodPut))
		mux.HandleFunc("/v1/academy/enrollments/{enrollmentID}/capstone/submit", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/admin/academy/capstones", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/admin/academy/capstones/{capstoneID}", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/admin/academy/capstones/{capstoneID}/changes", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/admin/academy/capstones/{capstoneID}/approve", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/admin/academy/alumni/{profileID}/unpublish", methodNotAllowed(http.MethodPost))
	}
	if api.reporting != nil {
		mux.HandleFunc("/v1/admin/academy/reports/overview", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/admin/academy/reports/courses/{courseID}", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/admin/academy/reports/courses/{courseID}/enrollments", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/admin/academy/reports/enrollments/{enrollmentID}", methodNotAllowed(http.MethodGet))
	}
	if api.curriculum != nil {
		mux.HandleFunc("/v1/academy/curricula/{versionID}/content", methodNotAllowed(http.MethodGet, http.MethodPut))
		mux.HandleFunc("/v1/academy/courses/{courseID}/curriculum", methodNotAllowed(http.MethodGet))
	}
	if api.classSessions != nil {
		mux.HandleFunc("/v1/academy/courses/{courseID}/sessions", methodNotAllowed(http.MethodGet, http.MethodPost))
		mux.HandleFunc("/v1/academy/sessions/{sessionID}", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/academy/sessions/{sessionID}/reschedule", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/academy/sessions/{sessionID}/cancel", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/academy/sessions/{sessionID}/recordings", methodNotAllowed(http.MethodPost))
	}
	if api.attendance != nil {
		mux.HandleFunc("/v1/academy/sessions/{sessionID}/join", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/academy/sessions/{sessionID}/attendance", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/academy/courses/{courseID}/attendance/me", methodNotAllowed(http.MethodGet))
	}
	if api.assignmentMedia != nil {
		mux.HandleFunc("/v1/academy/assignments/{assignmentID}/files", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/academy/assignment-submissions/{submissionID}/files/{fileID}", methodNotAllowed(http.MethodGet))
	}
	if api.assignments != nil {
		mux.HandleFunc("/v1/academy/courses/{courseID}/weeks/{weekID}/assignments", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/academy/courses/{courseID}/assignments", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/academy/assignments/{assignmentID}", methodNotAllowed(http.MethodPut))
		mux.HandleFunc("/v1/academy/assignments/{assignmentID}/submissions", methodNotAllowed(http.MethodGet, http.MethodPost))
		mux.HandleFunc("/v1/academy/assignments/{assignmentID}/submissions/me", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/academy/assignment-submissions/{submissionID}/grades", methodNotAllowed(http.MethodPost))
	}
	if api.labs != nil {
		mux.HandleFunc("/v1/academy/labs", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/academy/labs/{labID}", methodNotAllowed(http.MethodGet, http.MethodPut))
		mux.HandleFunc("/v1/academy/courses/{courseID}/labs", methodNotAllowed(http.MethodGet, http.MethodPost))
		mux.HandleFunc("/v1/academy/labs/{labID}/publish", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/academy/labs/{labID}/archive", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/academy/labs/{labID}/submissions", methodNotAllowed(http.MethodGet, http.MethodPost))
		mux.HandleFunc("/v1/academy/labs/{labID}/submissions/me", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/academy/lab-submissions/{submissionID}/reviews", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/academy/lab-submissions/{submissionID}/winner", methodNotAllowed(http.MethodPost))
	}
	if api.notifications != nil {
		mux.HandleFunc("/v1/academy/notifications", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/academy/notifications/unread-count", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/academy/notifications/{notificationID}/read", methodNotAllowed(http.MethodPut))
		mux.HandleFunc("/v1/academy/notifications/read-all", methodNotAllowed(http.MethodPut))
		mux.HandleFunc("/v1/academy/notification-preferences", methodNotAllowed(http.MethodGet, http.MethodPut))
	}
	return nil
}

type manualPaymentRequest struct {
	ApplicationID     string    `json:"applicationId"`
	AmountMinor       int64     `json:"amountMinor"`
	Source            string    `json:"source"`
	ExternalReference string    `json:"externalReference"`
	ReceivedAt        time.Time `json:"receivedAt"`
}

func (api *AcademyAPI) recordManualPayment(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request manualPaymentRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	result, err := api.manualPayments.Record(r.Context(), billing.RecordManualPaymentInput{ActorID: billing.UserID(actor), SubjectID: billing.SubjectID(request.ApplicationID), Amount: billing.Money{MinorUnits: request.AmountMinor, Currency: billing.CurrencyNGN}, Source: request.Source, ExternalReference: request.ExternalReference, ReceivedAt: request.ReceivedAt})
	if err != nil {
		api.writeError(w, r, "record_manual_payment", err)
		return
	}
	api.logMutation(r, "record_manual_payment", actor, "payment_id", result.Payment.ID)
	WriteSuccess(w, http.StatusOK, map[string]any{"paymentId": result.Payment.ID, "transactionId": result.Transaction.ID, "receiptId": result.Receipt.ID, "paymentStatus": result.Payment.Status, "allocatedAmountMinor": result.Payment.AllocatedAmount.MinorUnits, "replayed": result.Replayed})
}

func (api *AcademyAPI) curriculumRoute(mux *http.ServeMux, pattern string, handler http.Handler, mutation bool) {
	if mutation {
		handler = api.sessions.RequireMutation(handler)
	} else {
		handler = api.sessions.Require(handler)
	}
	mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		handler.ServeHTTP(w, r)
	}))
}

func (api *AcademyAPI) applicantAccessRoute(
	mux *http.ServeMux,
	pattern string,
	handler http.HandlerFunc,
) {
	mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		handler.ServeHTTP(w, r)
	}))
}

func (api *AcademyAPI) applicationRoute(mux *http.ServeMux, pattern string, handler http.Handler, mutation bool) {
	protected := api.requireApplication(handler, mutation)
	mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		protected.ServeHTTP(w, r)
	}))
}

func (api *AcademyAPI) requireApplication(next http.Handler, mutation bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if api.policy == nil || api.access == nil {
			if mutation {
				api.sessions.RequireMutation(next).ServeHTTP(w, r)
			} else {
				api.sessions.Require(next).ServeHTTP(w, r)
			}
			return
		}
		if _, err := api.policy.ReadSessionSecret(r); err == nil || !errors.Is(err, ErrMissingSessionCookie) {
			if mutation {
				api.sessions.RequireMutation(next).ServeHTTP(w, r)
			} else {
				api.sessions.Require(next).ServeHTTP(w, r)
			}
			return
		}
		secret, err := api.policy.ReadApplicantSessionSecret(r)
		if err != nil {
			WriteError(w, http.StatusUnauthorized, APIError{Code: ErrorCodeAuthenticationRequired, Message: "Authentication is required."})
			return
		}
		csrf := ""
		if mutation {
			csrf, err = api.policy.ReadBrowserMutationCSRF(r)
			if err != nil {
				WriteError(w, http.StatusForbidden, APIError{Code: "CSRF_VALIDATION_FAILED", Message: "CSRF validation failed."})
				return
			}
		}
		principal, err := api.access.Verify(r.Context(), secret, csrf, mutation)
		if errors.Is(err, identity.ErrInvalidApplicantSession) {
			WriteError(w, http.StatusUnauthorized, APIError{Code: ErrorCodeAuthenticationRequired, Message: "Authentication is required."})
			return
		}
		if err != nil {
			api.writeError(w, r, "verify_applicant_session", err)
			return
		}
		ctx := gatewayauth.WithPrincipal(r.Context(), gatewayauth.Principal{UserID: string(principal.UserID), SessionID: principal.SessionID})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (api *AcademyAPI) requestApplicationAccess(w http.ResponseWriter, r *http.Request) {
	var request emailRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	if api.delivery == nil {
		api.writeError(w, r, "applicant_access_delivery_ready", ErrIdentityDeliveryOffline)
		return
	}
	if err := api.delivery.Ready(r.Context()); err != nil {
		api.writeError(w, r, "applicant_access_delivery_ready", err)
		return
	}
	delivery, err := api.access.RequestVerification(r.Context(), request.Email)
	if err != nil {
		api.writeError(w, r, "request_applicant_access", err)
		return
	}
	if delivery != nil {
		if err := api.delivery.DeliverApplicantAccess(r.Context(), *delivery); err != nil {
			api.writeError(w, r, "deliver_applicant_access", err)
			return
		}
	}
	writeAccepted(w)
}

func (api *AcademyAPI) confirmApplicationAccess(w http.ResponseWriter, r *http.Request) {
	var request tokenRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	created, err := api.access.Confirm(r.Context(), request.Token)
	request.Token = ""
	if err != nil {
		api.writeError(w, r, "confirm_applicant_access", err)
		return
	}
	if err := api.policy.WriteApplicantSessionCookie(w, created.Secret, created.CreatedAt, created.ExpiresAt, r); err != nil {
		api.writeError(w, r, "write_applicant_cookie", err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]any{"csrfToken": created.CSRF, "sessionExpiresAt": created.ExpiresAt})
}

func (api *AcademyAPI) logoutApplicationAccess(w http.ResponseWriter, r *http.Request) {
	secret, err := api.policy.ReadApplicantSessionSecret(r)
	if err != nil {
		WriteError(w, http.StatusUnauthorized, APIError{Code: ErrorCodeAuthenticationRequired, Message: "Authentication is required."})
		return
	}
	csrf, err := api.policy.ReadBrowserMutationCSRF(r)
	if err != nil {
		WriteError(w, http.StatusForbidden, APIError{Code: "CSRF_VALIDATION_FAILED", Message: "CSRF validation failed."})
		return
	}
	if _, err := api.access.Verify(r.Context(), secret, csrf, true); err != nil {
		WriteError(w, http.StatusUnauthorized, APIError{Code: ErrorCodeAuthenticationRequired, Message: "Authentication is required."})
		return
	}
	if err := api.access.Revoke(r.Context(), secret); err != nil {
		api.writeError(w, r, "revoke_applicant_session", err)
		return
	}
	if err := api.policy.ClearApplicantSessionCookie(w, r); err != nil {
		api.writeError(w, r, "clear_applicant_cookie", err)
		return
	}
	WriteSuccess(w, http.StatusNoContent, nil)
}

func (api *AcademyAPI) route(mux *http.ServeMux, pattern, method string, handler http.Handler, mutation bool) {
	if mutation {
		handler = api.sessions.RequireMutation(handler)
	} else if pattern == "GET /v1/academy/applications/progress" {
		handler = api.sessions.Require(handler)
	}
	mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		handler.ServeHTTP(w, r)
	}))
}

func (api *AcademyAPI) listCohorts(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, err := api.catalog.ListPublicCohorts(r.Context(), limit, offset, api.clock().UTC())
	if err != nil {
		api.writeError(w, r, "list_cohorts", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, cohortResponse(item))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func (api *AcademyAPI) listCourses(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, err := api.catalog.ListPublicCourses(r.Context(), academy.CohortID(r.PathValue("cohortID")), limit, offset, api.clock().UTC())
	if err != nil {
		api.writeError(w, r, "list_courses", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, courseResponse(item))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

type createCohortRequest struct {
	Code                string    `json:"code"`
	Name                string    `json:"name"`
	Description         string    `json:"description"`
	Capacity            int       `json:"capacity"`
	ApplicationsOpenAt  time.Time `json:"applicationsOpenAt"`
	ApplicationsCloseAt time.Time `json:"applicationsCloseAt"`
	StartsAt            time.Time `json:"startsAt"`
	EndsAt              time.Time `json:"endsAt"`
}

func (api *AcademyAPI) createCohort(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var req createCohortRequest
	if !decodeAcademyJSON(w, r, &req) {
		return
	}
	result, err := api.admin.CreateCohort(r.Context(), academy.CreateCohortInput{ActorID: actor, Code: req.Code, Name: req.Name, Description: req.Description, Capacity: req.Capacity, ApplicationsOpenAt: req.ApplicationsOpenAt, ApplicationsCloseAt: req.ApplicationsCloseAt, StartsAt: req.StartsAt, EndsAt: req.EndsAt})
	if err != nil {
		api.writeError(w, r, "create_cohort", err)
		return
	}
	api.logMutation(r, "create_cohort", actor, "cohort_id", result.ID)
	WriteSuccess(w, http.StatusCreated, cohortResponse(result))
}

type createCourseRequest struct {
	LeadInstructorUserID string                   `json:"leadInstructorUserId"`
	Code                 string                   `json:"code"`
	Name                 string                   `json:"name"`
	Description          string                   `json:"description"`
	TuitionAmountMinor   int64                    `json:"tuitionAmountMinor"`
	InstallmentTerms     *installmentTermsRequest `json:"installmentTerms,omitempty"`
}

type installmentTermsRequest struct {
	InitialAmountMinor int64 `json:"initialAmountMinor"`
	Count              int   `json:"count"`
	IntervalDays       int   `json:"intervalDays"`
	GraceDays          int   `json:"graceDays"`
}

func (request *installmentTermsRequest) input() academy.CourseInstallmentTerms {
	if request == nil {
		return academy.CourseInstallmentTerms{}
	}
	return academy.CourseInstallmentTerms{Enabled: true, InitialAmountMinor: request.InitialAmountMinor, Count: request.Count, IntervalDays: request.IntervalDays, GraceDays: request.GraceDays}
}

func (api *AcademyAPI) createCourse(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var req createCourseRequest
	if !decodeAcademyJSON(w, r, &req) {
		return
	}
	if req.TuitionAmountMinor <= 0 {
		writeValidation(w)
		return
	}
	course, assignment, err := api.admin.CreateCourse(r.Context(), academy.CreateCourseInput{ActorID: actor, CohortID: academy.CohortID(r.PathValue("cohortID")), LeadInstructor: academy.UserID(req.LeadInstructorUserID), Code: req.Code, Name: req.Name, Description: req.Description, TuitionAmountMinor: req.TuitionAmountMinor, InstallmentTerms: req.InstallmentTerms.input()})
	if err != nil {
		api.writeError(w, r, "create_course", err)
		return
	}
	api.logMutation(r, "create_course", actor, "course_id", course.ID)
	WriteSuccess(w, http.StatusCreated, map[string]any{"course": courseResponse(course), "leadInstructorAssignment": assignmentResponse(assignment)})
}

func (api *AcademyAPI) openApplications(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	result, err := api.admin.OpenCohortApplications(r.Context(), academy.CohortMutationInput{ActorID: actor, CohortID: academy.CohortID(r.PathValue("cohortID"))})
	if err != nil {
		api.writeError(w, r, "open_applications", err)
		return
	}
	api.logMutation(r, "open_applications", actor, "cohort_id", result.ID)
	WriteSuccess(w, http.StatusOK, cohortResponse(result))
}

type createCurriculumRequest struct {
	SourceVersionID string `json:"sourceVersionId,omitempty"`
}

func (api *AcademyAPI) createCurriculum(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var req createCurriculumRequest
	if !decodeAcademyJSON(w, r, &req) {
		return
	}
	var result academy.CurriculumVersion
	var err error
	if req.SourceVersionID == "" {
		result, err = api.admin.CreateCurriculum(r.Context(), academy.CreateCurriculumInput{ActorID: actor, CourseID: academy.CourseID(r.PathValue("courseID"))})
	} else {
		result, err = api.admin.CloneCurriculum(r.Context(), academy.CloneCurriculumInput{ActorID: actor, CourseID: academy.CourseID(r.PathValue("courseID")), SourceVersion: academy.CurriculumVersionID(req.SourceVersionID)})
	}
	if err != nil {
		api.writeError(w, r, "create_curriculum", err)
		return
	}
	api.logMutation(r, "create_curriculum", actor, "curriculum_version_id", result.ID)
	WriteSuccess(w, http.StatusCreated, curriculumResponse(result))
}

func (api *AcademyAPI) submitCurriculum(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	result, err := api.admin.SubmitCurriculum(r.Context(), academy.CurriculumMutationInput{ActorID: actor, VersionID: academy.CurriculumVersionID(r.PathValue("versionID"))})
	if err != nil {
		api.writeError(w, r, "submit_curriculum", err)
		return
	}
	api.logMutation(r, "submit_curriculum", actor, "curriculum_version_id", result.ID)
	WriteSuccess(w, http.StatusOK, curriculumResponse(result))
}

type replaceCurriculumContentRequest struct {
	ExpectedUpdatedAt time.Time                    `json:"expectedUpdatedAt"`
	Weeks             []curriculumWeekDraftRequest `json:"weeks"`
}

type curriculumWeekDraftRequest struct {
	Title     string                           `json:"title"`
	Summary   string                           `json:"summary"`
	Materials []curriculumMaterialDraftRequest `json:"materials"`
}

type curriculumMaterialDraftRequest struct {
	Kind        academy.CurriculumMaterialKind `json:"kind"`
	Title       string                         `json:"title"`
	URL         string                         `json:"url"`
	Description string                         `json:"description"`
}

func (request replaceCurriculumContentRequest) drafts() []academy.CurriculumWeekDraft {
	weeks := make([]academy.CurriculumWeekDraft, 0, len(request.Weeks))
	for _, requestWeek := range request.Weeks {
		materials := make([]academy.CurriculumMaterialDraft, 0, len(requestWeek.Materials))
		for _, requestMaterial := range requestWeek.Materials {
			materials = append(materials, academy.CurriculumMaterialDraft{
				Kind: requestMaterial.Kind, Title: requestMaterial.Title,
				URL: requestMaterial.URL, Description: requestMaterial.Description,
			})
		}
		weeks = append(weeks, academy.CurriculumWeekDraft{
			Title: requestWeek.Title, Summary: requestWeek.Summary, Materials: materials,
		})
	}
	return weeks
}

func (api *AcademyAPI) getCurriculumContent(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	result, err := api.curriculum.GetVersionContent(
		r.Context(), actor, academy.CurriculumVersionID(r.PathValue("versionID")),
	)
	if err != nil {
		api.writeError(w, r, "get_curriculum_content", err)
		return
	}
	WriteSuccess(w, http.StatusOK, curriculumContentResponse(result))
}

func (api *AcademyAPI) replaceCurriculumContent(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request replaceCurriculumContentRequest
	if !decodeStrictJSON(w, r, &request, maximumCurriculumContentRequestBytes) {
		return
	}
	result, err := api.curriculum.ReplaceVersionContent(r.Context(), academy.ReplaceCurriculumContentInput{
		ActorID: actor, VersionID: academy.CurriculumVersionID(r.PathValue("versionID")),
		ExpectedUpdatedAt: request.ExpectedUpdatedAt, Weeks: request.drafts(),
	})
	if err != nil {
		api.writeError(w, r, "replace_curriculum_content", err)
		return
	}
	api.logger.Info("academy HTTP mutation", append(
		requestLogAttributes(r), "operation", "replace_curriculum_content",
		"actor_id", actor, "curriculum_version_id", result.Version.ID,
		"week_count", len(result.Content.Weeks),
		"material_count", curriculumContentMaterialCount(result.Content),
	)...)
	WriteSuccess(w, http.StatusOK, curriculumContentResponse(result))
}

func (api *AcademyAPI) getPublishedCurriculum(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	result, err := api.curriculum.GetPublishedCourseContent(
		r.Context(), actor, academy.CourseID(r.PathValue("courseID")),
	)
	if err != nil {
		api.writeError(w, r, "get_published_curriculum", err)
		return
	}
	WriteSuccess(w, http.StatusOK, curriculumContentResponse(result))
}

type createClassSessionRequest struct {
	CurriculumWeekID string    `json:"curriculumWeekId"`
	Title            string    `json:"title"`
	MeetingURL       string    `json:"meetingUrl"`
	StartsAt         time.Time `json:"startsAt"`
	EndsAt           time.Time `json:"endsAt"`
}

func (api *AcademyAPI) createClassSession(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request createClassSessionRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	result, err := api.classSessions.Create(r.Context(), academy.CreateClassSessionInput{
		ActorID: actor, CourseID: academy.CourseID(r.PathValue("courseID")),
		CurriculumWeekID: academy.CurriculumWeekID(request.CurriculumWeekID),
		Title:            request.Title, MeetingURL: request.MeetingURL,
		StartsAt: request.StartsAt, EndsAt: request.EndsAt,
	})
	if err != nil {
		api.writeError(w, r, "create_class_session", err)
		return
	}
	api.logMutation(r, "create_class_session", actor, "class_session_id", result.Session.ID)
	WriteSuccess(w, http.StatusCreated, classSessionResponse(result))
}

func (api *AcademyAPI) listClassSessions(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, err := api.classSessions.ListByCourse(r.Context(), actor, academy.CourseID(r.PathValue("courseID")), limit, offset)
	if err != nil {
		api.writeError(w, r, "list_class_sessions", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, classSessionResponse(item))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func (api *AcademyAPI) getClassSession(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	result, err := api.classSessions.Get(r.Context(), actor, academy.ClassSessionID(r.PathValue("sessionID")))
	if err != nil {
		api.writeError(w, r, "get_class_session", err)
		return
	}
	WriteSuccess(w, http.StatusOK, classSessionResponse(result))
}

type rescheduleClassSessionRequest struct {
	ExpectedUpdatedAt time.Time `json:"expectedUpdatedAt"`
	StartsAt          time.Time `json:"startsAt"`
	EndsAt            time.Time `json:"endsAt"`
	Reason            string    `json:"reason"`
}

func (api *AcademyAPI) rescheduleClassSession(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request rescheduleClassSessionRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	result, err := api.classSessions.Reschedule(r.Context(), academy.RescheduleClassSessionInput{
		ActorID: actor, SessionID: academy.ClassSessionID(r.PathValue("sessionID")),
		ExpectedUpdatedAt: request.ExpectedUpdatedAt, StartsAt: request.StartsAt,
		EndsAt: request.EndsAt, Reason: request.Reason,
	})
	if err != nil {
		api.writeError(w, r, "reschedule_class_session", err)
		return
	}
	api.logMutation(r, "reschedule_class_session", actor, "class_session_id", result.Session.ID)
	WriteSuccess(w, http.StatusOK, classSessionResponse(result))
}

type cancelClassSessionRequest struct {
	ExpectedUpdatedAt time.Time `json:"expectedUpdatedAt"`
	Reason            string    `json:"reason"`
}

func (api *AcademyAPI) cancelClassSession(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request cancelClassSessionRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	result, err := api.classSessions.Cancel(r.Context(), academy.CancelClassSessionInput{
		ActorID: actor, SessionID: academy.ClassSessionID(r.PathValue("sessionID")),
		ExpectedUpdatedAt: request.ExpectedUpdatedAt, Reason: request.Reason,
	})
	if err != nil {
		api.writeError(w, r, "cancel_class_session", err)
		return
	}
	api.logMutation(r, "cancel_class_session", actor, "class_session_id", result.Session.ID)
	WriteSuccess(w, http.StatusOK, classSessionResponse(result))
}

type publishSessionRecordingRequest struct {
	ExpectedUpdatedAt time.Time `json:"expectedUpdatedAt"`
	Title             string    `json:"title"`
	URL               string    `json:"url"`
}

func (api *AcademyAPI) publishSessionRecording(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request publishSessionRecordingRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	result, err := api.classSessions.PublishRecording(r.Context(), academy.PublishSessionRecordingInput{
		ActorID: actor, SessionID: academy.ClassSessionID(r.PathValue("sessionID")),
		ExpectedUpdatedAt: request.ExpectedUpdatedAt, Title: request.Title, URL: request.URL,
	})
	if err != nil {
		api.writeError(w, r, "publish_session_recording", err)
		return
	}
	api.logMutation(r, "publish_session_recording", actor, "class_session_id", result.Session.ID)
	WriteSuccess(w, http.StatusCreated, classSessionResponse(result))
}

func (api *AcademyAPI) joinClassSession(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	result, err := api.attendance.Join(r.Context(), actor, academy.ClassSessionID(r.PathValue("sessionID")))
	if err != nil {
		api.writeError(w, r, "join_class_session", err)
		return
	}
	api.logMutation(r, "join_class_session", actor, "attendance_record_id", result.Attendance.ID)
	WriteSuccess(w, http.StatusOK, map[string]any{
		"meetingUrl": result.MeetingURL,
		"recorded":   result.Recorded,
		"attendance": attendanceRecordResponse(result.Attendance),
	})
}

func (api *AcademyAPI) getAttendanceHistory(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	history, err := api.attendance.History(r.Context(), actor, academy.CourseID(r.PathValue("courseID")), limit, offset)
	if err != nil {
		api.writeError(w, r, "get_attendance_history", err)
		return
	}
	items := make([]any, 0, len(history.Items))
	for _, item := range history.Items {
		entry := map[string]any{
			"session":  attendanceSessionResponse(item.Session, item.Status),
			"evidence": item.Evidence,
		}
		if item.Record != nil {
			entry["attendance"] = attendanceRecordResponse(*item.Record)
		}
		items = append(items, entry)
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(history.Total, history.Limit, history.Offset))
}

func (api *AcademyAPI) listSessionAttendance(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, err := api.attendance.ListSession(r.Context(), actor, academy.ClassSessionID(r.PathValue("sessionID")), limit, offset)
	if err != nil {
		api.writeError(w, r, "list_session_attendance", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, entry := range page.Items {
		items = append(items, map[string]any{
			"attendance": attendanceRecordResponse(entry.Record),
			"learner": map[string]any{
				"userId": entry.Record.UserID, "enrollmentId": entry.Record.EnrollmentID,
				"firstName": entry.FirstName, "lastName": entry.LastName,
			},
		})
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

type reviewCurriculumRequest struct {
	Decision string `json:"decision"`
	Feedback string `json:"feedback,omitempty"`
}

func (api *AcademyAPI) listCurriculumReviews(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	reader, ok := api.curriculum.(CurriculumReviewReadUseCases)
	if !ok {
		api.writeError(w, r, "list_curriculum_reviews", academy.ErrCurriculumContentUnavailable)
		return
	}
	page, err := reader.ListVersionReviews(r.Context(), actor, academy.CurriculumVersionID(r.PathValue("versionID")), limit, offset)
	if err != nil {
		api.writeError(w, r, "list_curriculum_reviews", err)
		return
	}
	items := make([]map[string]any, 0, len(page.Items))
	for _, review := range page.Items {
		items = append(items, reviewResponse(review))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func (api *AcademyAPI) reviewCurriculum(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var req reviewCurriculumRequest
	if !decodeAcademyJSON(w, r, &req) {
		return
	}
	var version academy.CurriculumVersion
	var review academy.CurriculumReview
	var err error
	switch req.Decision {
	case "approved":
		version, review, err = api.admin.ApproveCurriculum(r.Context(), academy.CurriculumMutationInput{ActorID: actor, VersionID: academy.CurriculumVersionID(r.PathValue("versionID"))})
	case "changes_requested":
		version, review, err = api.admin.RequestCurriculumChanges(r.Context(), academy.RequestCurriculumChangesInput{ActorID: actor, VersionID: academy.CurriculumVersionID(r.PathValue("versionID")), Feedback: req.Feedback})
	default:
		writeValidation(w)
		return
	}
	if err != nil {
		api.writeError(w, r, "review_curriculum", err)
		return
	}
	api.logMutation(r, "review_curriculum", actor, "curriculum_version_id", version.ID)
	WriteSuccess(w, http.StatusOK, map[string]any{"version": curriculumResponse(version), "review": reviewResponse(review)})
}

type publishCourseRequest struct {
	CurriculumVersionID string `json:"curriculumVersionId"`
}

func (api *AcademyAPI) publishCourse(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var req publishCourseRequest
	if !decodeAcademyJSON(w, r, &req) {
		return
	}
	result, err := api.admin.PublishCourse(r.Context(), academy.CourseCurriculumInput{ActorID: actor, CourseID: academy.CourseID(r.PathValue("courseID")), VersionID: academy.CurriculumVersionID(req.CurriculumVersionID)})
	if err != nil {
		api.writeError(w, r, "publish_course", err)
		return
	}
	api.logMutation(r, "publish_course", actor, "course_id", result.ID)
	WriteSuccess(w, http.StatusOK, courseResponse(result))
}

type startApplicationRequest struct {
	CohortID string `json:"cohortId"`
	CourseID string `json:"courseId"`
}

func (api *AcademyAPI) startApplication(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var req startApplicationRequest
	if !decodeAcademyJSON(w, r, &req) {
		return
	}
	result, err := api.applications.StartOrResumeApplication(r.Context(), academy.StartOrResumeApplicationInput{ApplicantID: actor, CohortID: academy.CohortID(req.CohortID), CourseID: academy.CourseID(req.CourseID)})
	if err != nil {
		api.writeError(w, r, "start_application", err)
		return
	}
	api.logMutation(r, "start_application", actor, "application_id", result.Application.ID)
	WriteSuccess(w, http.StatusOK, progressResponse(result))
}

func (api *AcademyAPI) applicationProgress(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	result, err := api.applications.GetApplicationProgress(r.Context(), actor, academy.CourseID(r.URL.Query().Get("courseId")))
	if err != nil {
		api.writeError(w, r, "application_progress", err)
		return
	}
	response := progressResponse(result)
	if api.applicantEntry != nil && result.NextAction == academy.ApplicationNextActionEnrolled {
		hasPassword, err := api.applicantEntry.HasPassword(r.Context(), identity.UserID(actor))
		if err != nil {
			api.writeError(w, r, "applicant_account_entry", identity.ErrApplicantAccessUnavailable)
			return
		}
		if hasPassword {
			response["accountNextStep"] = "sign_in"
		} else {
			response["accountNextStep"] = "password_setup"
		}
	}
	WriteSuccess(w, http.StatusOK, response)
}

type profileRequest struct {
	FirstName       string `json:"firstName"`
	LastName        string `json:"lastName"`
	Phone           string `json:"phone"`
	CurrentRole     string `json:"currentRole"`
	LearningGoal    string `json:"learningGoal"`
	ExperienceLevel string `json:"experienceLevel"`
	HasLaptop       *bool  `json:"hasLaptop"`
}

func (req profileRequest) input() academy.ApplicationProfileInput {
	return academy.ApplicationProfileInput{FirstName: req.FirstName, LastName: req.LastName, Phone: req.Phone, CurrentRole: req.CurrentRole, LearningGoal: req.LearningGoal, ExperienceLevel: req.ExperienceLevel, HasLaptop: req.HasLaptop}
}

func (api *AcademyAPI) saveDraft(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var req profileRequest
	if !decodeAcademyJSON(w, r, &req) {
		return
	}
	result, err := api.applications.SaveApplicationDraft(r.Context(), academy.SaveApplicationDraftInput{ActorID: actor, ApplicationID: academy.ApplicationID(r.PathValue("applicationID")), Profile: req.input()})
	if err != nil {
		api.writeError(w, r, "save_application_draft", err)
		return
	}
	api.logMutation(r, "save_application_draft", actor, "application_id", result.Application.ID)
	WriteSuccess(w, http.StatusOK, progressResponse(result))
}

func (api *AcademyAPI) submitApplication(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	request := struct {
		PaymentPlan academy.PaymentPlan `json:"paymentPlan"`
	}{PaymentPlan: academy.PaymentPlanFull}
	if r.ContentLength != 0 && !decodeAcademyJSON(w, r, &request) {
		return
	}
	result, err := api.applications.SubmitApplicationForPayment(r.Context(), academy.ApplicationMutationInput{ActorID: actor, ApplicationID: academy.ApplicationID(r.PathValue("applicationID")), PaymentPlan: request.PaymentPlan})
	if err != nil {
		api.writeError(w, r, "submit_application", err)
		return
	}
	api.logMutation(r, "submit_application", actor, "application_id", result.Application.ID)
	WriteSuccess(w, http.StatusOK, submissionResponse(result))
}
func (api *AcademyAPI) renewApplication(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	application, reservation, err := api.applications.RenewApplication(r.Context(), academy.ApplicationMutationInput{ActorID: actor, ApplicationID: academy.ApplicationID(r.PathValue("applicationID"))})
	if err != nil {
		api.writeError(w, r, "renew_application", err)
		return
	}
	api.logMutation(r, "renew_application", actor, "application_id", application.ID)
	WriteSuccess(w, http.StatusOK, map[string]any{"application": applicationResponse(application), "reservation": reservationResponse(reservation), "nextAction": academy.ApplicationNextActionPaymentRequired})
}
func (api *AcademyAPI) withdrawApplication(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	application, err := api.applications.WithdrawApplication(r.Context(), academy.ApplicationMutationInput{ActorID: actor, ApplicationID: academy.ApplicationID(r.PathValue("applicationID"))})
	if err != nil {
		api.writeError(w, r, "withdraw_application", err)
		return
	}
	api.logMutation(r, "withdraw_application", actor, "application_id", application.ID)
	WriteSuccess(w, http.StatusOK, applicationResponse(application))
}

func (api *AcademyAPI) listMyEnrollments(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, _, _ := parsePage(w, r)
	enrollments, err := api.applications.ListLearnerEnrollments(r.Context(), actor, limit)
	if err != nil {
		api.writeError(w, r, "list_my_enrollments", err)
		return
	}
	items := make([]any, 0, len(enrollments))
	for _, item := range enrollments {
		items = append(items, learnerEnrollmentResponse(item))
	}
	WriteSuccess(w, http.StatusOK, map[string]any{"enrollments": items})
}

func (api *AcademyAPI) initializeCheckout(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	if api.checkout == nil {
		api.writeError(w, r, "initialize_checkout", enrollmentcheckout.ErrUnavailable)
		return
	}
	result, err := api.checkout.Initialize(r.Context(), actor, academy.ApplicationID(r.PathValue("applicationID")))
	if err != nil {
		api.writeError(w, r, "initialize_checkout", err)
		return
	}
	api.logMutation(r, "initialize_checkout", actor, "application_id", r.PathValue("applicationID"))
	WriteSuccess(w, http.StatusOK, map[string]any{"paymentId": result.Payment.ID, "transactionId": result.Transaction.ID, "amountMinor": result.Transaction.Amount.MinorUnits, "currency": result.Transaction.Amount.Currency, "authorizationUrl": result.Checkout.AuthorizationURL, "provider": result.Checkout.Provider})
}

func (api *AcademyAPI) initializeInstallmentCheckout(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	if api.checkout == nil {
		api.writeError(w, r, "initialize_installment_checkout", enrollmentcheckout.ErrUnavailable)
		return
	}
	result, err := api.checkout.InitializeInstallment(r.Context(), actor, academy.EnrollmentID(r.PathValue("enrollmentID")))
	if err != nil {
		api.writeError(w, r, "initialize_installment_checkout", err)
		return
	}
	api.logMutation(r, "initialize_installment_checkout", actor, "enrollment_id", r.PathValue("enrollmentID"))
	WriteSuccess(w, http.StatusOK, map[string]any{"paymentId": result.Payment.ID, "transactionId": result.Transaction.ID, "amountMinor": result.Transaction.Amount.MinorUnits, "currency": result.Transaction.Amount.Currency, "authorizationUrl": result.Checkout.AuthorizationURL, "provider": result.Checkout.Provider})
}

func (api *AcademyAPI) getEnrollmentBilling(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	if api.billingSummary == nil {
		api.writeError(w, r, "get_enrollment_billing", enrollmentbilling.ErrUnavailable)
		return
	}
	result, err := api.billingSummary.Get(r.Context(), actor, academy.EnrollmentID(r.PathValue("enrollmentID")))
	if err != nil {
		api.writeError(w, r, "get_enrollment_billing", err)
		return
	}
	WriteSuccess(w, http.StatusOK, enrollmentBillingResponse(result))
}

type AssignmentDraftRequest struct {
	Position           int       `json:"position"`
	Title              string    `json:"title"`
	Instructions       string    `json:"instructions"`
	OpensAt            time.Time `json:"opensAt"`
	DueAt              time.Time `json:"dueAt"`
	MaximumScore       int       `json:"maximumScore"`
	PassingScore       int       `json:"passingScore"`
	RepositoryRequired bool      `json:"repositoryRequired"`
	FilesAllowed       bool      `json:"filesAllowed"`
	MaximumFiles       int       `json:"maximumFiles"`
}

func (request AssignmentDraftRequest) domain() academy.AssignmentDraft {
	return academy.AssignmentDraft{
		Position: request.Position, Title: request.Title, Instructions: request.Instructions,
		OpensAt: request.OpensAt, DueAt: request.DueAt, MaximumScore: request.MaximumScore,
		PassingScore: request.PassingScore, RepositoryRequired: request.RepositoryRequired,
		FilesAllowed: request.FilesAllowed, MaximumFiles: request.MaximumFiles,
	}
}

func (api *AcademyAPI) createAssignment(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request AssignmentDraftRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	result, err := api.assignments.Create(r.Context(), academy.CreateAssignmentInput{
		ActorID: actor, CourseID: academy.CourseID(r.PathValue("courseID")),
		CurriculumWeekID: academy.CurriculumWeekID(r.PathValue("weekID")), Draft: request.domain(),
	})
	if err != nil {
		api.writeError(w, r, "create_assignment", err)
		return
	}
	api.logMutation(r, "create_assignment", actor, "assignment_id", result.Assignment.ID)
	WriteSuccess(w, http.StatusCreated, assignmentDefinitionResponse(result.Assignment, result.Status, result.CanManage))
}

type updateAssignmentRequest struct {
	ExpectedUpdatedAt time.Time `json:"expectedUpdatedAt"`
	AssignmentDraftRequest
}

func (api *AcademyAPI) updateAssignment(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request updateAssignmentRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	result, err := api.assignments.Update(r.Context(), academy.UpdateAssignmentInput{
		ActorID: actor, AssignmentID: academy.AssignmentID(r.PathValue("assignmentID")),
		ExpectedUpdatedAt: request.ExpectedUpdatedAt, Draft: request.domain(),
	})
	if err != nil {
		api.writeError(w, r, "update_assignment", err)
		return
	}
	api.logMutation(r, "update_assignment", actor, "assignment_id", result.Assignment.ID)
	WriteSuccess(w, http.StatusOK, assignmentDefinitionResponse(result.Assignment, result.Status, result.CanManage))
}

func (api *AcademyAPI) listAssignments(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, canManage, err := api.assignments.List(r.Context(), actor, academy.CourseID(r.PathValue("courseID")), limit, offset)
	if err != nil {
		api.writeError(w, r, "list_assignments", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, assignment := range page.Items {
		items = append(items, assignmentDefinitionResponse(assignment, assignment.Status(api.clock().UTC()), canManage))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

type assignmentFileRequest struct {
	ObjectKey   string `json:"objectKey"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	SizeBytes   int64  `json:"sizeBytes"`
	SHA256      string `json:"sha256"`
}

type submitAssignmentRequest struct {
	RepositoryURL string                  `json:"repositoryUrl"`
	Comment       string                  `json:"comment"`
	Files         []assignmentFileRequest `json:"files"`
}

func (api *AcademyAPI) submitAssignment(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request submitAssignmentRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	files := make([]academy.AssignmentFileDraft, 0, len(request.Files))
	for _, file := range request.Files {
		files = append(files, academy.AssignmentFileDraft{ObjectKey: file.ObjectKey, Filename: file.Filename, ContentType: file.ContentType, SizeBytes: file.SizeBytes, SHA256: file.SHA256})
	}
	result, err := api.assignments.Submit(r.Context(), academy.SubmitAssignmentInput{ActorID: actor, AssignmentID: academy.AssignmentID(r.PathValue("assignmentID")), RepositoryURL: request.RepositoryURL, Comment: request.Comment, Files: files})
	if err != nil {
		api.writeError(w, r, "submit_assignment", err)
		return
	}
	api.logMutation(r, "submit_assignment", actor, "assignment_submission_id", result.Submission.ID)
	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	WriteSuccess(w, status, assignmentSubmissionResponse(result.Submission, false))
}

func (api *AcademyAPI) getMyAssignmentSubmission(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	result, err := api.assignments.MySubmission(r.Context(), actor, academy.AssignmentID(r.PathValue("assignmentID")))
	if err != nil {
		api.writeError(w, r, "get_my_assignment_submission", err)
		return
	}
	WriteSuccess(w, http.StatusOK, assignmentSubmissionResponse(result.Submission, false))
}

func (api *AcademyAPI) listAssignmentSubmissions(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, err := api.assignments.ListSubmissions(r.Context(), actor, academy.AssignmentID(r.PathValue("assignmentID")), limit, offset)
	if err != nil {
		api.writeError(w, r, "list_assignment_submissions", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, entry := range page.Items {
		value := assignmentSubmissionResponse(entry.Submission, true)
		value["learner"] = map[string]any{"firstName": entry.FirstName, "lastName": entry.LastName}
		items = append(items, value)
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

type gradeAssignmentRequest struct {
	ExpectedRevisionID     string  `json:"expectedRevisionId"`
	ExpectedCurrentGradeID *string `json:"expectedCurrentGradeId"`
	Score                  int     `json:"score"`
	Feedback               string  `json:"feedback"`
}

func (api *AcademyAPI) gradeAssignmentSubmission(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request gradeAssignmentRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	var expected *academy.AssignmentGradeID
	if request.ExpectedCurrentGradeID != nil {
		value := academy.AssignmentGradeID(*request.ExpectedCurrentGradeID)
		expected = &value
	}
	result, grade, err := api.assignments.Grade(r.Context(), academy.GradeAssignmentInput{ActorID: actor, SubmissionID: academy.AssignmentSubmissionID(r.PathValue("submissionID")), ExpectedRevisionID: academy.AssignmentSubmissionRevisionID(request.ExpectedRevisionID), ExpectedCurrentGradeID: expected, Score: request.Score, Feedback: request.Feedback})
	if err != nil {
		api.writeError(w, r, "grade_assignment_submission", err)
		return
	}
	api.logMutation(r, "grade_assignment_submission", actor, "assignment_grade_id", grade.ID)
	WriteSuccess(w, http.StatusCreated, map[string]any{"submission": assignmentSubmissionResponse(result.Submission, true), "grade": assignmentGradeResponse(grade)})
}

type labDefinitionRequest struct {
	Title            string    `json:"title"`
	Scenario         string    `json:"scenario"`
	BrokenArtifact   string    `json:"brokenArtifact"`
	OfficialSolution string    `json:"officialSolution"`
	OpensAt          time.Time `json:"opensAt"`
	ClosesAt         time.Time `json:"closesAt"`
}

func (request labDefinitionRequest) draft() academy.BreakItLabDraft {
	return academy.BreakItLabDraft{Title: request.Title, Scenario: request.Scenario, BrokenArtifact: request.BrokenArtifact, OfficialSolution: request.OfficialSolution, OpensAt: request.OpensAt, ClosesAt: request.ClosesAt}
}

func (api *AcademyAPI) createLab(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request labDefinitionRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	result, err := api.labs.Create(r.Context(), academy.CreateLabInput{ActorID: actor, CourseID: academy.CourseID(r.PathValue("courseID")), Draft: request.draft()})
	if err != nil {
		api.writeError(w, r, "create_lab", err)
		return
	}
	api.logMutation(r, "create_lab", actor, "lab_id", result.Lab.ID)
	WriteSuccess(w, http.StatusCreated, labResponse(result.Lab, result.Phase, true))
}

type updateLabRequest struct {
	labDefinitionRequest
	ExpectedUpdatedAt time.Time `json:"expectedUpdatedAt"`
}

func (api *AcademyAPI) updateLab(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request updateLabRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	result, err := api.labs.Update(r.Context(), academy.UpdateLabInput{ActorID: actor, LabID: academy.BreakItLabID(r.PathValue("labID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt, Draft: request.labDefinitionRequest.draft()})
	if err != nil {
		api.writeError(w, r, "update_lab", err)
		return
	}
	api.logMutation(r, "update_lab", actor, "lab_id", result.Lab.ID)
	WriteSuccess(w, http.StatusOK, labResponse(result.Lab, result.Phase, true))
}

func (api *AcademyAPI) publishLab(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	result, err := api.labs.Publish(r.Context(), actor, academy.BreakItLabID(r.PathValue("labID")))
	if err != nil {
		api.writeError(w, r, "publish_lab", err)
		return
	}
	api.logMutation(r, "publish_lab", actor, "lab_id", result.Lab.ID)
	WriteSuccess(w, http.StatusOK, labResponse(result.Lab, result.Phase, true))
}

func (api *AcademyAPI) archiveLab(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	result, err := api.labs.Archive(r.Context(), actor, academy.BreakItLabID(r.PathValue("labID")))
	if err != nil {
		api.writeError(w, r, "archive_lab", err)
		return
	}
	api.logMutation(r, "archive_lab", actor, "lab_id", result.Lab.ID)
	WriteSuccess(w, http.StatusOK, labResponse(result.Lab, result.Phase, true))
}

func (api *AcademyAPI) listLabs(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, manager, err := api.labs.List(r.Context(), actor, academy.CourseID(r.PathValue("courseID")), limit, offset)
	if err != nil {
		api.writeError(w, r, "list_labs", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	now := api.clock().UTC()
	for _, lab := range page.Items {
		phase := lab.Phase(now)
		items = append(items, labResponse(lab, phase, manager || phase == academy.BreakItLabPhaseClosed || phase == academy.BreakItLabPhaseArchived))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func (api *AcademyAPI) listPublicLabs(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, err := api.labs.ListPublic(r.Context(), limit, offset)
	if err != nil {
		api.writeError(w, r, "list_public_labs", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, lab := range page.Items {
		items = append(items, publicLabResponse(lab, publicLabPhase(lab), false))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func (api *AcademyAPI) getPublicLab(w http.ResponseWriter, r *http.Request) {
	detail, err := api.labs.PublicDetail(r.Context(), academy.BreakItLabID(r.PathValue("labID")))
	if err != nil {
		api.writeError(w, r, "get_public_lab", err)
		return
	}
	value := publicLabResponse(detail.Lab, publicLabPhase(detail.Lab), true)
	winners := make([]any, 0, len(detail.Winners))
	for _, entry := range detail.Winners {
		winners = append(winners, map[string]any{"id": entry.Winner.ID, "submissionId": entry.Winner.SubmissionID, "student": map[string]any{"firstName": entry.FirstName, "lastName": entry.LastName}, "proposedFix": entry.ProposedFix, "citation": entry.Winner.Citation, "selectedAt": entry.Winner.SelectedAt})
	}
	value["winners"] = winners
	WriteSuccess(w, http.StatusOK, value)
}

type submitLabRequest struct {
	ProposedFix string `json:"proposedFix"`
}

func (api *AcademyAPI) submitLab(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request submitLabRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	result, err := api.labs.Submit(r.Context(), academy.SubmitLabInput{ActorID: actor, LabID: academy.BreakItLabID(r.PathValue("labID")), ProposedFix: request.ProposedFix})
	if err != nil {
		api.writeError(w, r, "submit_lab", err)
		return
	}
	api.logMutation(r, "submit_lab", actor, "lab_submission_id", result.Submission.ID)
	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	WriteSuccess(w, status, labSubmissionResponse(result.Submission, false))
}

func (api *AcademyAPI) getMyLabSubmission(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	result, err := api.labs.MySubmission(r.Context(), actor, academy.BreakItLabID(r.PathValue("labID")))
	if err != nil {
		api.writeError(w, r, "get_my_lab_submission", err)
		return
	}
	WriteSuccess(w, http.StatusOK, labSubmissionResponse(result.Submission, false))
}

func (api *AcademyAPI) listLabSubmissions(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, err := api.labs.ListSubmissions(r.Context(), actor, academy.BreakItLabID(r.PathValue("labID")), limit, offset)
	if err != nil {
		api.writeError(w, r, "list_lab_submissions", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, entry := range page.Items {
		value := labSubmissionResponse(entry.Submission, true)
		value["student"] = map[string]any{"firstName": entry.FirstName, "lastName": entry.LastName}
		items = append(items, value)
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

type reviewLabRequest struct {
	ExpectedRevisionID      string                    `json:"expectedRevisionId"`
	ExpectedCurrentReviewID *string                   `json:"expectedCurrentReviewId"`
	Decision                academy.LabReviewDecision `json:"decision"`
	Feedback                string                    `json:"feedback"`
}

func (api *AcademyAPI) reviewLabSubmission(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request reviewLabRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	var expected *academy.LabSubmissionReviewID
	if request.ExpectedCurrentReviewID != nil {
		value := academy.LabSubmissionReviewID(*request.ExpectedCurrentReviewID)
		expected = &value
	}
	result, review, err := api.labs.Review(r.Context(), academy.ReviewLabInput{ActorID: actor, SubmissionID: academy.LabSubmissionID(r.PathValue("submissionID")), ExpectedRevisionID: academy.LabSubmissionRevisionID(request.ExpectedRevisionID), ExpectedCurrentReviewID: expected, Decision: request.Decision, Feedback: request.Feedback})
	if err != nil {
		api.writeError(w, r, "review_lab_submission", err)
		return
	}
	api.logMutation(r, "review_lab_submission", actor, "lab_review_id", review.ID)
	WriteSuccess(w, http.StatusCreated, map[string]any{"submission": labSubmissionResponse(result.Submission, true), "review": labReviewResponse(review, true)})
}

type selectLabWinnerRequest struct {
	Citation string `json:"citation"`
}

func (api *AcademyAPI) selectLabWinner(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request selectLabWinnerRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	result, winner, err := api.labs.SelectWinner(r.Context(), academy.SelectLabWinnerInput{ActorID: actor, SubmissionID: academy.LabSubmissionID(r.PathValue("submissionID")), Citation: request.Citation})
	if err != nil {
		api.writeError(w, r, "select_lab_winner", err)
		return
	}
	api.logMutation(r, "select_lab_winner", actor, "lab_winner_id", winner.ID)
	WriteSuccess(w, http.StatusCreated, map[string]any{"submission": labSubmissionResponse(result.Submission, true), "winner": labWinnerResponse(winner)})
}

func principalUser(w http.ResponseWriter, r *http.Request) (academy.UserID, bool) {
	principal, ok := gatewayauth.PrincipalFromContext(r.Context())
	if !ok {
		WriteError(w, http.StatusServiceUnavailable, authenticationUnavailableError())
		return "", false
	}
	return academy.UserID(principal.UserID), true
}

func parsePage(w http.ResponseWriter, r *http.Request) (int, int, bool) {
	limit, offset := 20, 0
	var err error
	if raw := r.URL.Query().Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
	}
	if err == nil {
		if raw := r.URL.Query().Get("offset"); raw != "" {
			offset, err = strconv.Atoi(raw)
		}
	}
	if err != nil || limit < 1 || limit > 100 || offset < 0 || offset > 1_000_000 {
		writeValidation(w)
		return 0, 0, false
	}
	return limit, offset, true
}
func pageMeta(total, limit, offset int) map[string]int {
	return map[string]int{"total": total, "limit": limit, "offset": offset}
}

func decodeAcademyJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	if r.ContentLength > maximumAcademyRequestBytes {
		WriteError(w, http.StatusRequestEntityTooLarge, APIError{Code: "PAYLOAD_TOO_LARGE", Message: "The request payload is too large."})
		return false
	}
	return decodeStrictJSON(w, r, target, maximumAcademyRequestBytes)
}

type issueDisciplinaryActionRequest struct {
	Type   academy.DisciplinaryActionType `json:"type"`
	Reason string                         `json:"reason"`
}

func (api *AcademyAPI) issueDisciplinaryAction(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request issueDisciplinaryActionRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	action, err := api.discipline.Issue(r.Context(), academy.IssueDisciplinaryActionInput{
		ActorID: actor, EnrollmentID: academy.EnrollmentID(r.PathValue("enrollmentID")),
		Type: request.Type, Reason: request.Reason,
	})
	if err != nil {
		api.writeError(w, r, "issue_disciplinary_action", err)
		return
	}
	api.logMutation(r, "issue_disciplinary_action", actor, "disciplinary_action_id", action.ID)
	WriteSuccess(w, http.StatusCreated, disciplinaryActionResponse(action))
}

type resolveDisciplinaryActionRequest struct {
	ExpectedUpdatedAt time.Time `json:"expectedUpdatedAt"`
	ResolutionNote    string    `json:"resolutionNote"`
}

func (api *AcademyAPI) resolveDisciplinaryAction(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request resolveDisciplinaryActionRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	action, err := api.discipline.Resolve(r.Context(), academy.ResolveDisciplinaryActionInput{
		ActorID: actor, EnrollmentID: academy.EnrollmentID(r.PathValue("enrollmentID")),
		ActionID:          academy.DisciplinaryActionID(r.PathValue("actionID")),
		ExpectedUpdatedAt: request.ExpectedUpdatedAt, ResolutionNote: request.ResolutionNote,
	})
	if err != nil {
		api.writeError(w, r, "resolve_disciplinary_action", err)
		return
	}
	api.logMutation(r, "resolve_disciplinary_action", actor, "disciplinary_action_id", action.ID)
	WriteSuccess(w, http.StatusOK, disciplinaryActionResponse(action))
}

func (api *AcademyAPI) listDisciplinaryActions(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 200 {
			writeValidation(w)
			return
		}
		limit = value
	}
	items, err := api.discipline.List(r.Context(), actor, academy.EnrollmentID(r.PathValue("enrollmentID")), limit)
	if err != nil {
		api.writeError(w, r, "list_disciplinary_actions", err)
		return
	}
	result := make([]any, 0, len(items))
	for _, item := range items {
		result = append(result, disciplinaryActionResponse(item))
	}
	WriteSuccess(w, http.StatusOK, result)
}

func disciplinaryActionResponse(value academy.DisciplinaryAction) map[string]any {
	result := map[string]any{
		"id": value.ID, "enrollmentId": value.EnrollmentID, "cohortId": value.CohortID,
		"courseId": value.CourseID, "userId": value.UserID, "type": value.Type,
		"status": value.Status, "reason": value.Reason, "issuedByUserId": value.IssuedByUserID,
		"issuedAt": value.IssuedAt, "resolutionNote": value.ResolutionNote,
		"createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt,
	}
	if value.ResolvedByUserID != nil {
		result["resolvedByUserId"] = *value.ResolvedByUserID
	}
	if value.ResolvedAt != nil {
		result["resolvedAt"] = *value.ResolvedAt
	}
	return result
}

type capstoneDraftRequest struct {
	ExpectedUpdatedAt      time.Time `json:"expectedUpdatedAt"`
	Title                  string    `json:"title"`
	Description            string    `json:"description"`
	ArchitectureDiagramURL string    `json:"architectureDiagramUrl"`
	LiveDemoURL            string    `json:"liveDemoUrl"`
	RepositoryURL          string    `json:"repositoryUrl"`
	LinkedInURL            string    `json:"linkedinUrl"`
	GitHubURL              string    `json:"githubUrl"`
}

type capstoneMutationRequest struct {
	ExpectedUpdatedAt time.Time `json:"expectedUpdatedAt"`
	Feedback          string    `json:"feedback"`
}
type alumniUnpublishRequest struct {
	ExpectedUpdatedAt time.Time `json:"expectedUpdatedAt"`
	Reason            string    `json:"reason"`
}

func (api *AcademyAPI) saveCapstone(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request capstoneDraftRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	value, err := api.capstones.Save(r.Context(), academy.SaveCapstoneInput{ActorID: actor, EnrollmentID: academy.EnrollmentID(r.PathValue("enrollmentID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt, Draft: academy.CapstoneDraft{Title: request.Title, Description: request.Description, ArchitectureDiagramURL: request.ArchitectureDiagramURL, LiveDemoURL: request.LiveDemoURL, RepositoryURL: request.RepositoryURL, LinkedInURL: request.LinkedInURL, GitHubURL: request.GitHubURL}})
	if err != nil {
		api.writeError(w, r, "save_capstone", err)
		return
	}
	api.logMutation(r, "save_capstone", actor, "capstone_id", value.ID)
	WriteSuccess(w, http.StatusOK, capstoneResponse(value, false))
}

func (api *AcademyAPI) submitCapstone(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request capstoneMutationRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	value, err := api.capstones.Submit(r.Context(), academy.SubmitCapstoneInput{ActorID: actor, EnrollmentID: academy.EnrollmentID(r.PathValue("enrollmentID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt})
	if err != nil {
		api.writeError(w, r, "submit_capstone", err)
		return
	}
	api.logMutation(r, "submit_capstone", actor, "capstone_id", value.ID)
	WriteSuccess(w, http.StatusOK, capstoneResponse(value, false))
}

func (api *AcademyAPI) getMyCapstone(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	value, err := api.capstones.Mine(r.Context(), actor, academy.EnrollmentID(r.PathValue("enrollmentID")))
	if err != nil {
		api.writeError(w, r, "get_capstone", err)
		return
	}
	WriteSuccess(w, http.StatusOK, capstoneResponse(value, false))
}

func (api *AcademyAPI) listSubmittedCapstones(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, err := api.capstones.Queue(r.Context(), actor, limit, offset)
	if err != nil {
		api.writeError(w, r, "list_submitted_capstones", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, value := range page.Items {
		items = append(items, capstoneResponse(value, true))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func (api *AcademyAPI) getCapstoneReviewDetail(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	value, err := api.capstones.ReviewDetail(r.Context(), actor, academy.CapstoneID(r.PathValue("capstoneID")))
	if err != nil {
		api.writeError(w, r, "get_capstone_review_detail", err)
		return
	}
	WriteSuccess(w, http.StatusOK, capstoneResponse(value, true))
}

func (api *AcademyAPI) requestCapstoneChanges(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request capstoneMutationRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	value, err := api.capstones.RequestChanges(r.Context(), academy.ReviewCapstoneInput{ActorID: actor, CapstoneID: academy.CapstoneID(r.PathValue("capstoneID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt, Feedback: request.Feedback})
	if err != nil {
		api.writeError(w, r, "request_capstone_changes", err)
		return
	}
	api.logMutation(r, "request_capstone_changes", actor, "capstone_id", value.ID)
	WriteSuccess(w, http.StatusOK, capstoneResponse(value, true))
}

func (api *AcademyAPI) approveCapstone(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request capstoneMutationRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	value, err := api.capstones.Approve(r.Context(), academy.ReviewCapstoneInput{ActorID: actor, CapstoneID: academy.CapstoneID(r.PathValue("capstoneID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt, Feedback: request.Feedback})
	if err != nil {
		api.writeError(w, r, "approve_capstone", err)
		return
	}
	api.logMutation(r, "approve_capstone", actor, "graduation_id", value.Graduation.ID)
	WriteSuccess(w, http.StatusOK, map[string]any{"capstone": capstoneResponse(value.Capstone, true), "graduation": graduationResponse(value.Graduation), "alumni": alumniResponse(value.Alumni, true)})
}

func (api *AcademyAPI) listPublicAlumni(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, err := api.capstones.PublicAlumni(r.Context(), limit, offset)
	if err != nil {
		api.writeError(w, r, "list_public_alumni", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, value := range page.Items {
		items = append(items, alumniResponse(value, false))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}
func (api *AcademyAPI) getPublicAlumni(w http.ResponseWriter, r *http.Request) {
	value, err := api.capstones.PublicAlumniBySlug(r.Context(), r.PathValue("slug"))
	if err != nil {
		api.writeError(w, r, "get_public_alumni", err)
		return
	}
	WriteSuccess(w, http.StatusOK, alumniResponse(value, false))
}
func (api *AcademyAPI) unpublishAlumni(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request alumniUnpublishRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	value, err := api.capstones.UnpublishAlumni(r.Context(), academy.AlumniMutationInput{ActorID: actor, ProfileID: academy.AlumniProfileID(r.PathValue("profileID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt, Reason: request.Reason})
	if err != nil {
		api.writeError(w, r, "unpublish_alumni", err)
		return
	}
	api.logMutation(r, "unpublish_alumni", actor, "alumni_profile_id", value.ID)
	WriteSuccess(w, http.StatusOK, alumniResponse(value, true))
}

func (api *AcademyAPI) academyReportOverview(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	var cohortID *academy.CohortID
	if raw := r.URL.Query().Get("cohortId"); raw != "" {
		value := academy.CohortID(raw)
		cohortID = &value
	}
	value, err := api.reporting.Overview(r.Context(), actor, cohortID, limit, offset)
	if err != nil {
		api.writeError(w, r, "academy_report_overview", err)
		return
	}
	items := make([]any, 0, len(value.Items))
	for _, item := range value.Items {
		items = append(items, courseAdministrationReportResponse(item))
	}
	WriteSuccessWithMeta(w, http.StatusOK, map[string]any{
		"totals":  courseAdministrationTotalsResponse(value.Totals),
		"courses": items,
	}, map[string]any{"generatedAt": value.GeneratedAt, "total": value.Totals.Courses, "limit": value.Limit, "offset": value.Offset})
}

func (api *AcademyAPI) academyCourseReport(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	value, err := api.reporting.Course(r.Context(), actor, academy.CourseID(r.PathValue("courseID")))
	if err != nil {
		api.writeError(w, r, "academy_course_report", err)
		return
	}
	WriteSuccessWithMeta(w, http.StatusOK, courseAdministrationReportResponse(value.Report), map[string]any{"generatedAt": value.GeneratedAt})
}

func (api *AcademyAPI) academyEnrollmentReports(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	var status *academy.EnrollmentStatus
	if raw := r.URL.Query().Get("status"); raw != "" {
		value := academy.EnrollmentStatus(raw)
		status = &value
	}
	value, err := api.reporting.Enrollments(r.Context(), actor, academy.CourseID(r.PathValue("courseID")), status, limit, offset)
	if err != nil {
		api.writeError(w, r, "academy_enrollment_reports", err)
		return
	}
	items := make([]any, 0, len(value.Items))
	for _, item := range value.Items {
		items = append(items, enrollmentAdministrationReportResponse(item))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, map[string]any{"generatedAt": value.GeneratedAt, "total": value.Total, "limit": value.Limit, "offset": value.Offset})
}

func (api *AcademyAPI) academyEnrollmentReport(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	value, err := api.reporting.Enrollment(r.Context(), actor, academy.EnrollmentID(r.PathValue("enrollmentID")))
	if err != nil {
		api.writeError(w, r, "academy_enrollment_report", err)
		return
	}
	WriteSuccessWithMeta(w, http.StatusOK, enrollmentAdministrationReportResponse(value.Report), map[string]any{"generatedAt": value.GeneratedAt})
}

func courseAdministrationReportResponse(value academy.CourseAdministrationReport) map[string]any {
	return map[string]any{
		"cohort":  map[string]any{"id": value.CohortID, "code": value.CohortCode, "name": value.CohortName, "status": value.CohortStatus},
		"course":  map[string]any{"id": value.CourseID, "code": value.CourseCode, "name": value.CourseName, "status": value.CourseStatus, "leadInstructorUserId": value.LeadInstructorUserID},
		"metrics": courseAdministrationMetricsResponse(value),
	}
}

func courseAdministrationMetricsResponse(value academy.CourseAdministrationReport) map[string]any {
	return map[string]any{
		"applications":      value.Applications,
		"draftApplications": value.DraftApplications, "paymentPendingApplications": value.PaymentPendingApplications,
		"seatConfirmedApplications": value.SeatConfirmedApplications, "inactiveApplications": value.InactiveApplications,
		"heldSeats": value.HeldSeats, "enrollments": value.Enrollments,
		"pendingEnrollments": value.PendingEnrollments, "activeEnrollments": value.ActiveEnrollments,
		"suspendedEnrollments": value.SuspendedEnrollments, "completedEnrollments": value.CompletedEnrollments,
		"cancelledEnrollments": value.CancelledEnrollments, "disqualifiedEnrollments": value.DisqualifiedEnrollments,
		"paymentLockedEnrollments": value.PaymentLockedEnrollments, "curriculaInReview": value.CurriculaInReview,
		"upcomingSessions": value.UpcomingSessions, "completedSessions": value.CompletedSessions,
		"cancelledSessions": value.CancelledSessions, "attendanceRecords": value.AttendanceRecords,
		"assignments": value.Assignments, "assignmentSubmissions": value.AssignmentSubmissions,
		"assignmentSubmissionsAwaitingGrade": value.AssignmentAwaitingGrade, "labs": value.Labs,
		"labSubmissions": value.LabSubmissions, "labSubmissionsAwaitingReview": value.LabAwaitingReview,
		"openDiscussions": value.OpenDiscussions, "capstonesAwaitingReview": value.CapstonesAwaitingReview,
		"capstonesChangesRequested": value.CapstonesChangesRequested, "graduations": value.Graduations,
	}
}

func courseAdministrationTotalsResponse(value academy.CourseAdministrationTotals) map[string]any {
	metrics := courseAdministrationMetricsResponse(academy.CourseAdministrationReport{
		Applications: value.Applications, DraftApplications: value.DraftApplications,
		PaymentPendingApplications: value.PaymentPendingApplications, SeatConfirmedApplications: value.SeatConfirmedApplications,
		InactiveApplications: value.InactiveApplications, HeldSeats: value.HeldSeats, Enrollments: value.Enrollments,
		PendingEnrollments: value.PendingEnrollments, ActiveEnrollments: value.ActiveEnrollments,
		SuspendedEnrollments: value.SuspendedEnrollments, CompletedEnrollments: value.CompletedEnrollments,
		CancelledEnrollments: value.CancelledEnrollments, DisqualifiedEnrollments: value.DisqualifiedEnrollments,
		PaymentLockedEnrollments: value.PaymentLockedEnrollments, CurriculaInReview: value.CurriculaInReview,
		UpcomingSessions: value.UpcomingSessions, CompletedSessions: value.CompletedSessions,
		CancelledSessions: value.CancelledSessions, AttendanceRecords: value.AttendanceRecords,
		Assignments: value.Assignments, AssignmentSubmissions: value.AssignmentSubmissions,
		AssignmentAwaitingGrade: value.AssignmentAwaitingGrade, Labs: value.Labs,
		LabSubmissions: value.LabSubmissions, LabAwaitingReview: value.LabAwaitingReview,
		OpenDiscussions: value.OpenDiscussions, CapstonesAwaitingReview: value.CapstonesAwaitingReview,
		CapstonesChangesRequested: value.CapstonesChangesRequested, Graduations: value.Graduations,
	})
	return map[string]any{"courses": value.Courses, "metrics": metrics}
}

func enrollmentAdministrationReportResponse(value academy.EnrollmentAdministrationReport) map[string]any {
	return map[string]any{
		"enrollmentId": value.EnrollmentID, "applicationId": value.ApplicationID,
		"cohortId": value.CohortID, "courseId": value.CourseID, "userId": value.UserID,
		"displayName": value.DisplayName, "enrollmentStatus": value.EnrollmentStatus,
		"paymentLocked": value.PaymentLocked, "activatedAt": value.ActivatedAt,
		"completedAt": value.CompletedAt, "createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt,
		"sessionsStartedSinceActivation":      value.SessionsStartedSinceActivation,
		"attendanceRecords":                   value.AttendanceRecords,
		"assignmentsAvailableSinceActivation": value.AssignmentsAvailableSinceActivation,
		"assignmentSubmissions":               value.AssignmentSubmissions,
		"gradedAssignmentSubmissions":         value.GradedAssignmentSubmissions,
		"passedAssignmentSubmissions":         value.PassedAssignmentSubmissions,
		"labsAvailableSinceActivation":        value.LabsAvailableSinceActivation,
		"labSubmissions":                      value.LabSubmissions, "acceptedLabSubmissions": value.AcceptedLabSubmissions,
		"discussionThreads": value.DiscussionThreads, "discussionReplies": value.DiscussionReplies,
		"activeDisciplinaryActions": value.ActiveDisciplinaryActions,
		"capstoneStatus":            value.CapstoneStatus, "graduated": value.Graduated,
	}
}

func capstoneResponse(value academy.Capstone, manager bool) map[string]any {
	revisions := make([]any, 0, len(value.Revisions))
	for _, revision := range value.Revisions {
		revisions = append(revisions, map[string]any{"id": revision.ID, "revisionNumber": revision.RevisionNumber, "title": revision.Title, "description": revision.Description, "architectureDiagramUrl": revision.ArchitectureDiagramURL, "liveDemoUrl": revision.LiveDemoURL, "repositoryUrl": revision.RepositoryURL, "linkedinUrl": revision.LinkedInURL, "githubUrl": revision.GitHubURL, "submittedAt": revision.SubmittedAt})
	}
	reviews := make([]any, 0, len(value.Reviews))
	for _, review := range value.Reviews {
		reviews = append(reviews, map[string]any{"id": review.ID, "revisionId": review.RevisionID, "reviewerUserId": review.ReviewerUserID, "decision": review.Decision, "feedback": review.Feedback, "decidedAt": review.DecidedAt})
	}
	result := map[string]any{"id": value.ID, "enrollmentId": value.EnrollmentID, "cohortId": value.CohortID, "courseId": value.CourseID, "title": value.Title, "description": value.Description, "architectureDiagramUrl": value.ArchitectureDiagramURL, "liveDemoUrl": value.LiveDemoURL, "repositoryUrl": value.RepositoryURL, "linkedinUrl": value.LinkedInURL, "githubUrl": value.GitHubURL, "status": value.Status, "revisionCount": value.RevisionCount, "currentRevisionId": value.CurrentRevisionID, "submittedAt": value.SubmittedAt, "reviewedAt": value.ReviewedAt, "createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt, "revisions": revisions, "reviews": reviews}
	if manager {
		result["userId"] = value.UserID
	}
	return result
}
func graduationResponse(value academy.Graduation) map[string]any {
	return map[string]any{"id": value.ID, "capstoneId": value.CapstoneID, "revisionId": value.RevisionID, "enrollmentId": value.EnrollmentID, "cohortId": value.CohortID, "courseId": value.CourseID, "userId": value.UserID, "approvedByUserId": value.ApprovedByUserID, "approvedAt": value.ApprovedAt}
}
func alumniResponse(value academy.AlumniProfile, manager bool) map[string]any {
	result := map[string]any{"id": value.ID, "slug": value.Slug, "displayName": value.DisplayName, "cohortName": value.CohortName, "courseName": value.CourseName, "capstoneTitle": value.CapstoneTitle, "capstoneDescription": value.CapstoneDescription, "architectureDiagramUrl": value.ArchitectureDiagramURL, "liveDemoUrl": value.LiveDemoURL, "repositoryUrl": value.RepositoryURL, "linkedinUrl": value.LinkedInURL, "githubUrl": value.GitHubURL, "createdAt": value.CreatedAt}
	if manager {
		result["graduationId"], result["enrollmentId"], result["cohortId"], result["courseId"], result["userId"], result["status"], result["unpublishedReason"], result["unpublishedAt"], result["updatedAt"] = value.GraduationID, value.EnrollmentID, value.CohortID, value.CourseID, value.UserID, value.Status, value.UnpublishedReason, value.UnpublishedAt, value.UpdatedAt
	}
	return result
}

func writeValidation(w http.ResponseWriter) {
	WriteError(w, http.StatusBadRequest, APIError{Code: "VALIDATION_FAILED", Message: "The request is invalid."})
}

func (api *AcademyAPI) writeError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	switch {
	case errors.Is(err, academy.ErrCoursePaymentOptionsLocked):
		WriteError(w, http.StatusConflict, APIError{Code: "COURSE_PAYMENT_OPTIONS_LOCKED", Message: "Installment settings cannot change while applicants have pending installment payments. Existing plans are preserved."})
	case errors.Is(err, academy.ErrInvalidModel), errors.Is(err, identity.ErrInvalidModel):
		writeValidation(w)
	case errors.Is(err, identity.ErrInvalidEmailVerification):
		WriteError(w, http.StatusBadRequest, APIError{Code: "INVALID_EMAIL_VERIFICATION", Message: "The email verification is invalid or expired."})
	case errors.Is(err, academy.ErrInstructorAssignmentNotFound), errors.Is(err, academy.ErrCohortNotFound), errors.Is(err, academy.ErrCourseNotFound), errors.Is(err, academy.ErrCurriculumVersionNotFound), errors.Is(err, academy.ErrCurriculumWeekNotFound), errors.Is(err, academy.ErrApplicationNotFound), errors.Is(err, academy.ErrEnrollmentNotFound), errors.Is(err, academy.ErrClassSessionNotFound), errors.Is(err, academy.ErrAssignmentNotFound), errors.Is(err, academy.ErrAssignmentSubmissionNotFound), errors.Is(err, academy.ErrLabNotFound), errors.Is(err, academy.ErrLabSubmissionNotFound), errors.Is(err, academy.ErrDiscussionNotFound), errors.Is(err, academy.ErrNotificationNotFound), errors.Is(err, academy.ErrDisciplinaryActionNotFound), errors.Is(err, academy.ErrCapstoneNotFound), errors.Is(err, academy.ErrAlumniProfileNotFound):
		WriteError(w, http.StatusNotFound, APIError{Code: "ACADEMY_NOT_FOUND", Message: "The requested Academy resource was not found."})
	case errors.Is(err, academy.ErrAdministrationForbidden), errors.Is(err, academy.ErrCurriculumContentForbidden), errors.Is(err, academy.ErrClassSessionForbidden), errors.Is(err, academy.ErrAttendanceForbidden), errors.Is(err, academy.ErrAssignmentForbidden), errors.Is(err, academy.ErrLabForbidden), errors.Is(err, academy.ErrDiscussionForbidden), errors.Is(err, academy.ErrDisciplineForbidden), errors.Is(err, academy.ErrCapstoneForbidden), errors.Is(err, academy.ErrReportingForbidden), errors.Is(err, academy.ErrApplicationEnrollmentForbidden), errors.Is(err, academy.ErrApplicantOwnershipRequired), errors.Is(err, academy.ErrApplicantNotEligible), errors.Is(err, enrollmentcheckout.ErrForbidden), errors.Is(err, enrollmentbilling.ErrForbidden), errors.Is(err, billing.ErrManualPaymentForbidden):
		WriteError(w, http.StatusForbidden, APIError{Code: "ACADEMY_FORBIDDEN", Message: "You are not permitted to perform this operation."})
	case errors.Is(err, academy.ErrAdministrationConflict), errors.Is(err, academy.ErrCurriculumContentConflict), errors.Is(err, academy.ErrClassSessionConflict), errors.Is(err, academy.ErrAttendanceConflict), errors.Is(err, academy.ErrAssignmentConflict), errors.Is(err, academy.ErrLabConflict), errors.Is(err, academy.ErrDiscussionConflict), errors.Is(err, academy.ErrNotificationConflict), errors.Is(err, academy.ErrDisciplineConflict), errors.Is(err, academy.ErrConcurrentDisciplineUpdate), errors.Is(err, academy.ErrCapstoneConflict), errors.Is(err, academy.ErrAlumniConflict), errors.Is(err, academy.ErrConcurrentCapstoneUpdate), errors.Is(err, academy.ErrApplicationEnrollmentConflict), errors.Is(err, academy.ErrConcurrentAdministrationUpdate), errors.Is(err, academy.ErrConcurrentApplicationEnrollmentUpdate), errors.Is(err, academy.ErrCohortCapacityReached), errors.Is(err, academy.ErrSeatReservationExpired), errors.Is(err, enrollmentcheckout.ErrConflict), errors.Is(err, enrollmentbilling.ErrConflict), errors.Is(err, billing.ErrPaymentInitializationConflict), errors.Is(err, billing.ErrManualPaymentConflict):
		WriteError(w, http.StatusConflict, APIError{Code: "ACADEMY_CONFLICT", Message: "Academy state changed or conflicts with this request."})
	case errors.Is(err, billing.ErrPaymentProviderRejected):
		WriteError(w, http.StatusBadGateway, APIError{Code: "PAYMENT_PROVIDER_REJECTED", Message: "The payment provider rejected checkout initialization."})
	default:
		api.logger.Error("academy HTTP operation unavailable", append(requestLogAttributes(r), "operation", operation, "error", fmt.Errorf("%w", err))...)
		WriteError(w, http.StatusServiceUnavailable, APIError{Code: "ACADEMY_UNAVAILABLE", Message: "Academy is temporarily unavailable."})
	}
}

func (api *AcademyAPI) logMutation(r *http.Request, operation string, actor academy.UserID, resourceKey string, resource any) {
	api.logger.Info("academy HTTP mutation", append(requestLogAttributes(r), "operation", operation, "actor_id", actor, resourceKey, resource)...)
}

func cohortResponse(value academy.Cohort) map[string]any {
	return map[string]any{"id": value.ID, "code": value.Code, "name": value.Name, "description": value.Description, "status": value.Status, "capacity": value.Capacity, "applicationsOpenAt": value.ApplicationsOpenAt, "applicationsCloseAt": value.ApplicationsCloseAt, "startsAt": value.StartsAt, "endsAt": value.EndsAt, "createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt}
}
func courseResponse(value academy.Course) map[string]any {
	var terms any
	if value.InstallmentTerms.Enabled {
		terms = map[string]any{"initialAmountMinor": value.InstallmentTerms.InitialAmountMinor, "count": value.InstallmentTerms.Count, "intervalDays": value.InstallmentTerms.IntervalDays, "graceDays": value.InstallmentTerms.GraceDays}
	}
	return map[string]any{"id": value.ID, "cohortId": value.CohortID, "leadInstructorAssignmentId": value.LeadInstructorAssignmentID, "code": value.Code, "name": value.Name, "description": value.Description, "tuitionAmountMinor": value.TuitionAmountMinor, "currency": billing.CurrencyNGN, "installmentTerms": terms, "status": value.Status, "applicationsOpen": value.ApplicationsOpen, "publishedCurriculumVersionId": value.PublishedCurriculumVersionID, "createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt}
}

func enrollmentBillingResponse(value enrollmentbilling.Summary) map[string]any {
	payment := value.Billing.Payment
	response := map[string]any{
		"paymentId":            payment.ID,
		"status":               payment.Status,
		"amountDueMinor":       payment.AmountDue.MinorUnits,
		"allocatedAmountMinor": payment.AllocatedAmount.MinorUnits,
		"remainingAmountMinor": value.Billing.Remaining.MinorUnits,
		"currency":             payment.AmountDue.Currency,
		"paymentLocked":        value.PaymentLocked,
		"paidAt":               payment.PaidAt,
	}
	if value.Billing.Plan != nil {
		plan := value.Billing.Plan
		installments := make([]any, 0, len(value.Billing.Installments))
		for _, installment := range value.Billing.Installments {
			installments = append(installments, map[string]any{
				"id": installment.ID, "sequence": installment.Sequence,
				"amountDueMinor":     installment.AmountDue.MinorUnits,
				"cumulativeDueMinor": installment.CumulativeDueMinor,
				"status":             installment.Status, "dueAt": installment.DueAt,
				"paidAt": installment.PaidAt, "overdueAt": installment.OverdueAt,
			})
		}
		response["installmentPlan"] = map[string]any{
			"id": plan.ID, "status": plan.Status, "initialAmountMinor": plan.InitialAmount.MinorUnits,
			"count": plan.Count, "intervalDays": plan.IntervalDays, "graceDays": plan.GraceDays,
			"activatedAt": plan.ActivatedAt, "completedAt": plan.CompletedAt,
			"installments": installments,
		}
	}
	receipts := make([]any, 0, len(value.Billing.Receipts))
	for _, receipt := range value.Billing.Receipts {
		receipts = append(receipts, map[string]any{
			"id": receipt.ID, "number": receipt.Number,
			"amountMinor": receipt.Amount.MinorUnits, "currency": receipt.Amount.Currency,
			"issuedAt": receipt.IssuedAt,
		})
	}
	response["receipts"] = receipts
	return response
}
func assignmentResponse(value academy.CourseInstructorAssignment) map[string]any {
	return map[string]any{"id": value.ID, "courseId": value.CourseID, "instructorUserId": value.InstructorUserID, "role": value.Role, "assignedAt": value.AssignedAt}
}
func curriculumResponse(value academy.CurriculumVersion) map[string]any {
	return map[string]any{"id": value.ID, "courseId": value.CourseID, "versionNumber": value.VersionNumber, "sourceVersionId": value.SourceVersionID, "createdByUserId": value.CreatedByUserID, "status": value.Status, "submittedAt": value.SubmittedAt, "latestReviewId": value.LatestReviewID, "approvedAt": value.ApprovedAt, "createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt}
}
func curriculumContentResponse(value academy.CurriculumContentResult) map[string]any {
	weeks := make([]any, 0, len(value.Content.Weeks))
	for _, week := range value.Content.Weeks {
		materials := make([]any, 0, len(week.Materials))
		for _, material := range week.Materials {
			materials = append(materials, map[string]any{
				"id": material.ID, "position": material.Position, "kind": material.Kind,
				"title": material.Title, "url": material.URL,
				"description": material.Description, "createdAt": material.CreatedAt,
				"updatedAt": material.UpdatedAt,
			})
		}
		weeks = append(weeks, map[string]any{
			"id": week.ID, "position": week.Position, "title": week.Title,
			"summary": week.Summary, "materials": materials,
			"createdAt": week.CreatedAt, "updatedAt": week.UpdatedAt,
		})
	}
	return map[string]any{"version": curriculumResponse(value.Version), "weeks": weeks}
}
func curriculumContentMaterialCount(content academy.CurriculumContent) int {
	count := 0
	for _, week := range content.Weeks {
		count += len(week.Materials)
	}
	return count
}

func classSessionResponse(value academy.ClassSessionResult) map[string]any {
	session := value.Session
	recordings := make([]any, 0, len(value.Recordings))
	for _, recording := range value.Recordings {
		recordings = append(recordings, map[string]any{
			"id": recording.ID, "position": recording.Position,
			"title": recording.Title, "url": recording.URL,
			"publishedAt": recording.PublishedAt,
		})
	}
	reschedules := make([]any, 0, len(value.Reschedules))
	for _, change := range value.Reschedules {
		reschedules = append(reschedules, map[string]any{
			"id": change.ID, "actorUserId": change.ActorID,
			"previousStartsAt": change.PreviousStartsAt,
			"previousEndsAt":   change.PreviousEndsAt, "newStartsAt": change.NewStartsAt,
			"newEndsAt": change.NewEndsAt, "reason": change.Reason,
			"createdAt": change.CreatedAt,
		})
	}
	result := map[string]any{
		"id": session.ID, "courseId": session.CourseID,
		"curriculumVersionId": session.CurriculumVersionID,
		"curriculumWeekId":    session.CurriculumWeekID, "title": session.Title,
		"startsAt": session.StartsAt, "endsAt": session.EndsAt,
		"status": value.Status, "cancelledAt": session.CancelledAt,
		"cancellationReason": session.CancellationReason,
		"recordings":         recordings, "createdAt": session.CreatedAt,
		"updatedAt": session.UpdatedAt,
	}
	if value.CanManage {
		if session.MeetingURL != "" {
			result["meetingUrl"] = session.MeetingURL
		}
		result["reschedules"] = reschedules
	}
	return result
}

func attendanceRecordResponse(value academy.AttendanceRecord) map[string]any {
	return map[string]any{
		"id": value.ID, "sessionId": value.SessionID,
		"enrollmentId": value.EnrollmentID, "courseId": value.CourseID,
		"userId": value.UserID, "firstJoinedAt": value.FirstJoinedAt,
		"lastJoinedAt": value.LastJoinedAt,
	}
}

func attendanceSessionResponse(value academy.ClassSession, status academy.ClassSessionStatus) map[string]any {
	return map[string]any{
		"id": value.ID, "courseId": value.CourseID,
		"curriculumVersionId": value.CurriculumVersionID,
		"curriculumWeekId":    value.CurriculumWeekID,
		"title":               value.Title, "startsAt": value.StartsAt, "endsAt": value.EndsAt,
		"status": status,
	}
}

func assignmentDefinitionResponse(value academy.Assignment, status academy.AssignmentStatus, canManage bool) map[string]any {
	result := map[string]any{
		"id": value.ID, "courseId": value.CourseID,
		"curriculumVersionId": value.CurriculumVersionID, "curriculumWeekId": value.CurriculumWeekID,
		"position": value.Position, "title": value.Title, "instructions": value.Instructions,
		"opensAt": value.OpensAt, "dueAt": value.DueAt, "maximumScore": value.MaximumScore,
		"passingScore": value.PassingScore, "repositoryRequired": value.RepositoryRequired,
		"filesAllowed": value.FilesAllowed, "maximumFiles": value.MaximumFiles,
		"status": status, "canManage": canManage, "createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt,
	}
	return result
}

func assignmentSubmissionResponse(value academy.AssignmentSubmission, manager bool) map[string]any {
	revisions := make([]any, 0, len(value.Revisions))
	for _, revision := range value.Revisions {
		files := make([]any, 0, len(revision.Files))
		for _, file := range revision.Files {
			// ObjectKey stays server-side. Private reads use the authorized file endpoint.
			files = append(files, map[string]any{
				"id": file.ID, "position": file.Position, "filename": file.Filename,
				"contentType": file.ContentType, "sizeBytes": file.SizeBytes,
				"sha256": file.SHA256, "createdAt": file.CreatedAt,
			})
		}
		revisions = append(revisions, map[string]any{
			"id": revision.ID, "revisionNumber": revision.RevisionNumber,
			"repositoryUrl": revision.RepositoryURL, "comment": revision.Comment,
			"submittedAt": revision.SubmittedAt, "files": files,
		})
	}
	grades := make([]any, 0, len(value.Grades))
	for _, grade := range value.Grades {
		grades = append(grades, assignmentGradeResponse(grade))
	}
	result := map[string]any{
		"id": value.ID, "assignmentId": value.AssignmentID, "status": value.Status,
		"currentRevisionId": value.CurrentRevisionID, "currentGradeId": value.CurrentGradeID,
		"revisionCount": value.RevisionCount, "submittedAt": value.SubmittedAt,
		"updatedAt": value.UpdatedAt, "revisions": revisions, "grades": grades,
	}
	if manager {
		result["enrollmentId"] = value.EnrollmentID
		result["userId"] = value.UserID
	}
	return result
}

func assignmentGradeResponse(value academy.AssignmentGrade) map[string]any {
	return map[string]any{
		"id": value.ID, "revisionId": value.RevisionID, "graderUserId": value.GraderUserID,
		"score": value.Score, "outcome": value.Outcome, "feedback": value.Feedback,
		"supersedesGradeId": value.SupersedesGradeID, "gradedAt": value.GradedAt,
	}
}

func labResponse(value academy.BreakItLab, phase academy.BreakItLabPhase, includeSolution bool) map[string]any {
	result := map[string]any{"id": value.ID, "courseId": value.CourseID, "title": value.Title, "scenario": value.Scenario, "brokenArtifact": value.BrokenArtifact, "opensAt": value.OpensAt, "closesAt": value.ClosesAt, "status": value.Status, "phase": phase, "createdByUserId": value.CreatedByUserID, "publishedAt": value.PublishedAt, "archivedAt": value.ArchivedAt, "createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt}
	if includeSolution {
		result["officialSolution"] = value.OfficialSolution
	}
	return result
}

func publicLabResponse(value academy.BreakItLab, phase academy.BreakItLabPhase, detail bool) map[string]any {
	result := map[string]any{"id": value.ID, "courseId": value.CourseID, "title": value.Title, "phase": phase, "opensAt": value.OpensAt, "closesAt": value.ClosesAt}
	if detail {
		result["scenario"] = value.Scenario
		result["brokenArtifact"] = value.BrokenArtifact
		result["officialSolution"] = value.OfficialSolution
	}
	return result
}

func publicLabPhase(value academy.BreakItLab) academy.BreakItLabPhase {
	if value.Status == academy.BreakItLabStatusArchived {
		return academy.BreakItLabPhaseArchived
	}
	return academy.BreakItLabPhaseClosed
}

func labSubmissionResponse(value academy.LabSubmission, manager bool) map[string]any {
	revisions := make([]any, 0, len(value.Revisions))
	for _, revision := range value.Revisions {
		revisions = append(revisions, map[string]any{"id": revision.ID, "revisionNumber": revision.RevisionNumber, "proposedFix": revision.ProposedFix, "submittedAt": revision.SubmittedAt})
	}
	reviews := make([]any, 0, len(value.Reviews))
	for _, review := range value.Reviews {
		reviews = append(reviews, labReviewResponse(review, manager))
	}
	result := map[string]any{"id": value.ID, "labId": value.LabID, "status": value.Status, "currentRevisionId": value.CurrentRevisionID, "currentReviewId": value.CurrentReviewID, "revisionCount": value.RevisionCount, "submittedAt": value.SubmittedAt, "updatedAt": value.UpdatedAt, "revisions": revisions, "reviews": reviews}
	if manager {
		result["enrollmentId"] = value.EnrollmentID
		result["userId"] = value.UserID
	}
	if value.Winner != nil {
		result["winner"] = labWinnerResponse(*value.Winner)
	}
	return result
}

func labReviewResponse(value academy.LabSubmissionReview, manager bool) map[string]any {
	result := map[string]any{"id": value.ID, "revisionId": value.RevisionID, "decision": value.Decision, "feedback": value.Feedback, "supersedesReviewId": value.SupersedesReviewID, "reviewedAt": value.ReviewedAt}
	if manager {
		result["reviewerUserId"] = value.ReviewerUserID
	}
	return result
}

func labWinnerResponse(value academy.LabWinner) map[string]any {
	return map[string]any{"id": value.ID, "labId": value.LabID, "submissionId": value.SubmissionID, "reviewId": value.ReviewID, "selectedByUserId": value.SelectedByUserID, "citation": value.Citation, "selectedAt": value.SelectedAt}
}
func reviewResponse(value academy.CurriculumReview) map[string]any {
	return map[string]any{"id": value.ID, "curriculumVersionId": value.CurriculumVersionID, "decision": value.Decision, "reviewerUserId": value.ReviewerUserID, "feedback": value.Feedback, "decidedAt": value.DecidedAt}
}
func applicationResponse(value academy.Application) map[string]any {
	return map[string]any{"id": value.ID, "cohortId": value.CohortID, "courseId": value.CourseID, "paymentPlan": value.PaymentPlan, "status": value.Status, "startedAt": value.StartedAt, "submittedAt": value.SubmittedAt, "paymentConfirmedAt": value.PaymentConfirmedAt, "expiredAt": value.ExpiredAt, "withdrawnAt": value.WithdrawnAt, "updatedAt": value.UpdatedAt}
}
func profileResponse(value academy.ApplicationProfile) map[string]any {
	return map[string]any{"firstName": value.FirstName, "lastName": value.LastName, "phone": value.Phone, "currentRole": value.CurrentRole, "learningGoal": value.LearningGoal, "experienceLevel": value.ExperienceLevel, "hasLaptop": value.HasLaptop, "updatedAt": value.UpdatedAt}
}
func reservationResponse(value academy.SeatReservation) map[string]any {
	return map[string]any{"id": value.ID, "status": value.Status, "reservedAt": value.ReservedAt, "expiresAt": value.ExpiresAt, "confirmedAt": value.ConfirmedAt, "expiredAt": value.ExpiredAt, "releasedAt": value.ReleasedAt}
}
func enrollmentResponse(value academy.Enrollment) map[string]any {
	return map[string]any{"id": value.ID, "status": value.Status, "paymentLocked": value.PaymentLockID != nil, "activatedAt": value.ActivatedAt, "createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt}
}
func progressResponse(value academy.ApplicationProgress) map[string]any {
	result := map[string]any{"application": applicationResponse(value.Application), "profile": profileResponse(value.Profile), "missingFields": value.MissingFields, "nextAction": value.NextAction}
	if value.Reservation != nil {
		result["reservation"] = reservationResponse(*value.Reservation)
	}
	if value.Enrollment != nil {
		result["enrollment"] = enrollmentResponse(*value.Enrollment)
	}
	return result
}
func submissionResponse(value academy.ApplicationSubmission) map[string]any {
	return map[string]any{"application": applicationResponse(value.Application), "profile": profileResponse(value.Profile), "reservation": reservationResponse(value.Reservation), "nextAction": academy.ApplicationNextActionPaymentRequired}
}

func learnerEnrollmentResponse(value academy.LearnerEnrollment) map[string]any {
	return map[string]any{
		"id":            value.Enrollment.ID,
		"applicationId": value.Enrollment.ApplicationID,
		"cohortId":      value.Enrollment.CohortID,
		"courseId":      value.Enrollment.CourseID,
		"status":        value.Enrollment.Status,
		"paymentLocked": value.Enrollment.PaymentLockID != nil,
		"activatedAt":   value.Enrollment.ActivatedAt,
		"createdAt":     value.Enrollment.CreatedAt,
		"updatedAt":     value.Enrollment.UpdatedAt,
		"course":        courseResponse(value.Course),
		"cohort":        cohortResponse(value.Cohort),
	}
}
