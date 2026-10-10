package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	reportingLearnerA     identity.UserID        = "d1000000-0000-4000-8000-000000000001"
	reportingLearnerB     identity.UserID        = "d2000000-0000-4000-8000-000000000002"
	reportingBillingEvent academy.BillingEventID = "d3000000-0000-4000-8000-000000000003"
	reportingPermissionID identity.PermissionID  = "00000000-0000-4000-8000-000000000025"
)

func TestAcademyReportingAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	repository := identity.NewAuthorizationRepository(pool)
	for _, roleID := range []identity.RoleID{academyAdminRoleID, academyInstructorRoleID} {
		if _, err := repository.GrantPermission(ctx, identity.RolePermission{RoleID: roleID, PermissionID: reportingPermissionID, GrantedAt: base.Add(3 * time.Second)}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
			t.Fatalf("grant reporting permission to %s: %v", roleID, err)
		}
	}
	users := identity.NewUserRepository(pool)
	createWorkflowUserWithStatus(t, ctx, users, reportingLearnerA, "reporting-a@example.com", base.Add(time.Millisecond), identity.UserStatusActive)
	createWorkflowUserWithStatus(t, ctx, users, reportingLearnerB, "reporting-b@example.com", base.Add(2*time.Millisecond), identity.UserStatusActive)
	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)
	clock := &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)}
	applications, err := academy.NewApplicationEnrollmentService(academy.NewPostgreSQLApplicationEnrollmentStore(pool), postgresWorkflowIdentity{users: users, authorization: authorization}, &concurrentAcademyIDs{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	confirmedApplication, err := applications.SubmitApplication(ctx, reportingSubmissionInput(reportingLearnerA, cohort.ID, course.ID, "Ada", "Okafor"))
	if err != nil {
		t.Fatalf("submit confirmed application: %v", err)
	}
	clock.Advance(time.Minute)
	_, pending, err := applications.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{ApplicationID: confirmedApplication.Application.ID, BillingEventID: reportingBillingEvent, PayerUserID: academy.UserID(reportingLearnerA), PaidAt: clock.now})
	if err != nil {
		t.Fatalf("confirm reporting payment: %v", err)
	}
	active := activateEnrollmentFixture(t, ctx, pool, pending, clock.now.Add(time.Minute))
	if _, err := applications.SubmitApplication(ctx, reportingSubmissionInput(reportingLearnerB, cohort.ID, course.ID, "Bola", "Adebayo")); err != nil {
		t.Fatalf("submit held application: %v", err)
	}

	service, err := academy.NewPostgreSQLReportingService(pool, identityAcademyAuthorizer{service: authorization})
	if err != nil {
		t.Fatal(err)
	}
	overview, err := service.Overview(ctx, academy.UserID(academyAdminUserID), nil, 20, 0)
	if err != nil {
		t.Fatalf("administrator overview: %v", err)
	}
	if len(overview.Items) != 1 || overview.Totals.Courses != 1 || overview.Totals.Applications != 2 || overview.Totals.PaymentPendingApplications != 1 || overview.Totals.SeatConfirmedApplications != 1 || overview.Totals.HeldSeats != 1 || overview.Totals.Enrollments != 1 || overview.Totals.ActiveEnrollments != 1 {
		t.Fatalf("overview aggregate = %+v items=%+v", overview.Totals, overview.Items)
	}
	if overview.Items[0].Applications != overview.Totals.Applications || overview.Items[0].Enrollments != overview.Totals.Enrollments {
		t.Fatalf("fan-out aggregate mismatch item=%+v totals=%+v", overview.Items[0], overview.Totals)
	}
	if _, err := service.Course(ctx, academy.UserID(academyLeadUserID), course.ID); err != nil {
		t.Fatalf("assigned instructor course report: %v", err)
	}
	if _, err := service.Course(ctx, academy.UserID(academyReplacementUserID), course.ID); !errors.Is(err, academy.ErrReportingForbidden) {
		t.Fatalf("unassigned instructor error = %v", err)
	}
	if _, err := service.Overview(ctx, academy.UserID(academyLeadUserID), nil, 20, 0); !errors.Is(err, academy.ErrReportingForbidden) {
		t.Fatalf("instructor global overview error = %v", err)
	}
	page, err := service.Enrollments(ctx, academy.UserID(academyLeadUserID), course.ID, nil, 20, 0)
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].EnrollmentID != active.ID || page.Items[0].DisplayName != "Ada Okafor" || page.Items[0].EnrollmentStatus != academy.EnrollmentStatusActive {
		t.Fatalf("instructor enrollment reports = %+v, %v", page, err)
	}
	missingCourseID := academy.CourseID("d4000000-0000-4000-8000-000000000004")
	if _, err := service.Enrollments(ctx, academy.UserID(academyAdminUserID), missingCourseID, nil, 20, 0); !errors.Is(err, academy.ErrCourseNotFound) {
		t.Fatalf("missing course enrollment reports error = %v", err)
	}
	detail, err := service.Enrollment(ctx, academy.UserID(academyAdminUserID), active.ID)
	if err != nil || detail.Report.CourseID != course.ID || detail.Report.PaymentLocked || detail.Report.Graduated {
		t.Fatalf("administrator enrollment detail = %+v, %v", detail, err)
	}
	encoded, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"+2348000000000", "Build production cloud systems safely", "reporting-a@example.com"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("report leaked excluded application or Identity data %q: %s", secret, encoded)
		}
	}
	// Totals must describe the filtered dataset, not the current course page.
	admin, err := academy.NewAdministrationService(academy.NewPostgreSQLAdministrationStore(pool), identityAcademyAuthorizer{service: authorization}, &concurrentAcademyIDs{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	otherCohort, err := admin.CreateCohort(ctx, academy.CreateCohortInput{ActorID: academy.UserID(academyAdminUserID), Code: "zz-reporting", Name: "Reporting comparison cohort", Capacity: 30, ApplicationsOpenAt: cohort.ApplicationsOpenAt, ApplicationsCloseAt: cohort.ApplicationsCloseAt, StartsAt: cohort.StartsAt, EndsAt: cohort.EndsAt})
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := admin.CreateCourse(ctx, academy.CreateCourseInput{ActorID: academy.UserID(academyAdminUserID), CohortID: otherCohort.ID, LeadInstructor: academy.UserID(academyLeadUserID), Code: "zz-reporting", Name: "Reporting comparison course"})
	if err != nil {
		t.Fatal(err)
	}
	for offset, want := range []academy.CourseID{course.ID, other.ID} {
		paged, err := service.Overview(ctx, academy.UserID(academyAdminUserID), nil, 1, offset)
		if err != nil || len(paged.Items) != 1 || paged.Items[0].CourseID != want || paged.Totals.Courses != 2 || paged.Totals.Applications != 2 || paged.Totals.ActiveEnrollments != 1 || paged.Offset != offset || paged.Limit != 1 {
			t.Fatalf("paged overview offset %d = %+v, %v", offset, paged, err)
		}
	}
	empty, err := service.Overview(ctx, academy.UserID(academyAdminUserID), nil, 1, 2)
	if err != nil || len(empty.Items) != 0 || empty.Totals.Courses != 2 || empty.Totals.ActiveEnrollments != 1 {
		t.Fatalf("empty course page = %+v, %v", empty, err)
	}
	cohortOnly, err := service.Overview(ctx, academy.UserID(academyAdminUserID), &cohort.ID, 20, 0)
	if err != nil || cohortOnly.Totals.Courses != 1 || cohortOnly.Totals.Applications != 2 || len(cohortOnly.Items) != 1 {
		t.Fatalf("cohort-filtered overview = %+v, %v", cohortOnly, err)
	}
	absent := academy.CohortID("d5000000-0000-4000-8000-000000000005")
	filtered, err := service.Overview(ctx, academy.UserID(academyAdminUserID), &absent, 20, 0)
	if err != nil || filtered.Totals.Courses != 0 || filtered.Totals.Applications != 0 || len(filtered.Items) != 0 {
		t.Fatalf("empty cohort filter = %+v, %v", filtered, err)
	}
	pendingStatus := academy.EnrollmentStatusPending
	noPending, err := service.Enrollments(ctx, academy.UserID(academyAdminUserID), course.ID, &pendingStatus, 20, 0)
	if err != nil || noPending.Total != 0 || len(noPending.Items) != 0 {
		t.Fatalf("status filter = %+v, %v", noPending, err)
	}
	activeStatus := academy.EnrollmentStatusActive
	activePage, err := service.Enrollments(ctx, academy.UserID(academyAdminUserID), course.ID, &activeStatus, 1, 1)
	if err != nil || activePage.Total != 1 || len(activePage.Items) != 0 {
		t.Fatalf("empty enrollment page = %+v, %v", activePage, err)
	}
	// Profile completion is optional: deleting it must not hide the enrollment.
	if _, err := pool.Exec(ctx, `DELETE FROM academy.application_profiles WHERE application_id=$1::uuid`, active.ApplicationID); err != nil {
		t.Fatal(err)
	}
	withoutProfile, err := service.Enrollments(ctx, academy.UserID(academyAdminUserID), course.ID, &activeStatus, 20, 0)
	if err != nil || withoutProfile.Total != 1 || len(withoutProfile.Items) != 1 || withoutProfile.Items[0].DisplayName != string(active.UserID) {
		t.Fatalf("profile-independent roster = %+v, %v", withoutProfile, err)
	}
	withoutProfileDetail, err := service.Enrollment(ctx, academy.UserID(academyAdminUserID), active.ID)
	if err != nil || withoutProfileDetail.Report.EnrollmentID != active.ID {
		t.Fatalf("profile-independent enrollment detail = %+v, %v", withoutProfileDetail, err)
	}
}

func reportingSubmissionInput(applicant identity.UserID, cohortID academy.CohortID, courseID academy.CourseID, firstName, lastName string) academy.SubmitApplicationInput {
	input := workflowSubmissionInput(applicant, cohortID, courseID)
	input.Profile.FirstName, input.Profile.LastName = firstName, lastName
	return input
}
