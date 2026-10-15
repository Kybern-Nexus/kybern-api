package academy

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	testCourseID             CourseID                     = "11111111-1111-4111-8111-111111111111"
	testCohortID             CohortID                     = "22222222-2222-4222-8222-222222222222"
	testApplicationID        ApplicationID                = "33333333-3333-4333-8333-333333333333"
	testEnrollmentID         EnrollmentID                 = "44444444-4444-4444-8444-444444444444"
	testApplicantID          UserID                       = "55555555-5555-4555-8555-555555555555"
	testReviewerID           UserID                       = "66666666-6666-4666-8666-666666666666"
	testInstructorID         UserID                       = "77777777-7777-4777-8777-777777777777"
	testInstructorAssignment CourseInstructorAssignmentID = "88888888-8888-4888-8888-888888888888"
	testCurriculumVersionID  CurriculumVersionID          = "99999999-9999-4999-8999-999999999999"
	testCurriculumReviewID   CurriculumReviewID           = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	testOtherCohortID        CohortID                     = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	testOtherCourseID        CourseID                     = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	testOtherAssignmentID    CourseInstructorAssignmentID = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	testOtherCurriculumID    CurriculumVersionID          = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
)

func TestCourseConstructionAndLifecycle(t *testing.T) {
	createdAt := testAcademyTime()
	course := newTestCourse(t)
	if course.Status != CourseStatusDraft || course.AcceptsApplications() {
		t.Fatalf("new course status/accepting = %q/%t", course.Status, course.AcceptsApplications())
	}
	if course.CohortID != testCohortID || course.LeadInstructorAssignmentID != testInstructorAssignment {
		t.Fatalf("new course hierarchy/lead = %q/%q", course.CohortID, course.LeadInstructorAssignmentID)
	}

	publishedAt := createdAt.Add(time.Hour)
	curriculum := newApprovedCurriculum(t, course, newTestInstructorAssignment(t, course.ID, testInstructorAssignment), createdAt)
	if err := course.Publish(curriculum, publishedAt); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	if course.Status != CourseStatusPublished || course.AcceptsApplications() ||
		course.PublishedAt == nil || !course.PublishedAt.Equal(publishedAt) ||
		course.PublishedCurriculumVersionID == nil || *course.PublishedCurriculumVersionID != curriculum.ID {
		t.Errorf("published course = %+v", course)
	}

	archivedAt := publishedAt.Add(time.Hour)
	if err := course.Archive(archivedAt); err != nil {
		t.Fatalf("Archive() error = %v", err)
	}
	if course.Status != CourseStatusArchived || course.AcceptsApplications() ||
		course.ArchivedAt == nil || !course.ArchivedAt.Equal(archivedAt) {
		t.Errorf("archived course = %+v", course)
	}
}

func TestCourseRejectsInvalidModelsAndTransitions(t *testing.T) {
	valid := newTestCourse(t)
	tests := []struct {
		name   string
		mutate func(*Course)
		field  string
	}{
		{name: "ID", mutate: func(course *Course) { course.ID = "bad" }, field: "course_id"},
		{name: "cohort ID", mutate: func(course *Course) { course.CohortID = "bad" }, field: "cohort_id"},
		{name: "lead assignment ID", mutate: func(course *Course) { course.LeadInstructorAssignmentID = "bad" }, field: "course_instructor_assignment_id"},
		{name: "uppercase code", mutate: func(course *Course) { course.Code = "Cloud-101" }, field: "course_code"},
		{name: "adjacent code separators", mutate: func(course *Course) { course.Code = "cloud--101" }, field: "course_code"},
		{name: "blank name", mutate: func(course *Course) { course.Name = " " }, field: "course_name"},
		{name: "long description", mutate: func(course *Course) { course.Description = strings.Repeat("x", maxDescriptionLength+1) }, field: "course_description"},
		{name: "unsupported status", mutate: func(course *Course) { course.Status = "deleted" }, field: "course_status"},
		{name: "future status change", mutate: func(course *Course) { course.StatusChangedAt = course.UpdatedAt.Add(time.Second) }, field: "status_changed_at"},
		{name: "draft publication timestamp", mutate: func(course *Course) { at := course.CreatedAt; course.PublishedAt = &at }, field: "course_status"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			course := valid
			test.mutate(&course)
			assertInvalidAcademyField(t, course.Validate(), test.field)
		})
	}

	before := valid
	err := valid.Archive(valid.UpdatedAt.Add(time.Minute))
	assertInvalidAcademyTransition(t, err)
	if !reflect.DeepEqual(valid, before) {
		t.Errorf("failed transition mutated course: before=%+v after=%+v", before, valid)
	}

	curriculum := newApprovedCurriculum(t, valid, newTestInstructorAssignment(t, valid.ID, testInstructorAssignment), valid.CreatedAt)
	if err := valid.Publish(curriculum, curriculum.UpdatedAt.Add(time.Minute)); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	before = valid
	err = valid.Publish(curriculum, valid.UpdatedAt.Add(time.Minute))
	assertInvalidAcademyTransition(t, err)
	if !reflect.DeepEqual(valid, before) {
		t.Error("repeated publish mutated course")
	}
	err = valid.Archive(valid.UpdatedAt.Add(-time.Second))
	assertInvalidAcademyField(t, err, "transition_at")
}

func TestCohortConstructionWindowAndLifecycle(t *testing.T) {
	cohort := newTestCohort(t)
	if cohort.Status != CohortStatusDraft {
		t.Fatalf("new cohort status = %q", cohort.Status)
	}
	if cohort.AcceptsApplicationsAt(cohort.ApplicationsOpenAt) {
		t.Error("draft cohort accepted applications")
	}

	at := cohort.CreatedAt.Add(time.Minute)
	if err := cohort.OpenApplications(at); err != nil {
		t.Fatalf("OpenApplications() error = %v", err)
	}
	if !cohort.AcceptsApplicationsAt(cohort.ApplicationsOpenAt) {
		t.Error("open cohort rejected opening boundary")
	}
	if !cohort.AcceptsApplicationsAt(cohort.ApplicationsCloseAt.Add(-time.Nanosecond)) {
		t.Error("open cohort rejected instant before closing boundary")
	}
	if cohort.AcceptsApplicationsAt(cohort.ApplicationsCloseAt) {
		t.Error("open cohort accepted closing boundary")
	}

	steps := []struct {
		name string
		want CohortStatus
		run  func(time.Time) error
	}{
		{name: "close", want: CohortStatusApplicationsClosed, run: cohort.CloseApplications},
		{name: "start", want: CohortStatusActive, run: cohort.Start},
		{name: "complete", want: CohortStatusCompleted, run: cohort.Complete},
	}
	for index, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			transitionAt := at.Add(time.Duration(index+1) * time.Minute)
			if err := step.run(transitionAt); err != nil {
				t.Fatalf("transition error = %v", err)
			}
			if cohort.Status != step.want {
				t.Errorf("status = %q, want %q", cohort.Status, step.want)
			}
		})
	}
	if cohort.CompletedAt == nil || !cohort.CompletedAt.Equal(cohort.UpdatedAt) {
		t.Errorf("completed timestamp = %v, updated = %v", cohort.CompletedAt, cohort.UpdatedAt)
	}
	assertInvalidAcademyTransition(t, cohort.Cancel(cohort.UpdatedAt.Add(time.Minute)))
}

func TestCohortCancellationFromNonTerminalStates(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*Cohort, time.Time)
	}{
		{name: "draft", setup: func(*Cohort, time.Time) {}},
		{name: "accepting", setup: func(cohort *Cohort, at time.Time) { requireNoError(t, cohort.OpenApplications(at)) }},
		{name: "closed", setup: func(cohort *Cohort, at time.Time) {
			requireNoError(t, cohort.OpenApplications(at))
			requireNoError(t, cohort.CloseApplications(at.Add(time.Minute)))
		}},
		{name: "active", setup: func(cohort *Cohort, at time.Time) {
			requireNoError(t, cohort.OpenApplications(at))
			requireNoError(t, cohort.CloseApplications(at.Add(time.Minute)))
			requireNoError(t, cohort.Start(at.Add(2*time.Minute)))
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cohort := newTestCohort(t)
			at := cohort.UpdatedAt.Add(time.Minute)
			test.setup(&cohort, at)
			cancelledAt := cohort.UpdatedAt.Add(time.Minute)
			if err := cohort.Cancel(cancelledAt); err != nil {
				t.Fatalf("Cancel() error = %v", err)
			}
			if cohort.Status != CohortStatusCancelled || cohort.CancelledAt == nil || !cohort.CancelledAt.Equal(cancelledAt) {
				t.Errorf("cancelled cohort = %+v", cohort)
			}
			assertInvalidAcademyTransition(t, cohort.Cancel(cancelledAt.Add(time.Minute)))
		})
	}
}

func TestCohortRejectsInvalidModelsAndSkippedTransitions(t *testing.T) {
	valid := newTestCohort(t)
	tests := []struct {
		name   string
		mutate func(*Cohort)
		field  string
	}{
		{name: "capacity zero", mutate: func(cohort *Cohort) { cohort.Capacity = 0 }, field: "capacity"},
		{name: "capacity too high", mutate: func(cohort *Cohort) { cohort.Capacity = maxCohortCapacity + 1 }, field: "capacity"},
		{name: "empty application window", mutate: func(cohort *Cohort) { cohort.ApplicationsCloseAt = cohort.ApplicationsOpenAt }, field: "applications_close_at"},
		{name: "starts before applications close", mutate: func(cohort *Cohort) { cohort.StartsAt = cohort.ApplicationsCloseAt.Add(-time.Second) }, field: "starts_at"},
		{name: "empty delivery window", mutate: func(cohort *Cohort) { cohort.EndsAt = cohort.StartsAt }, field: "ends_at"},
		{name: "terminal timestamp in draft", mutate: func(cohort *Cohort) { at := cohort.UpdatedAt; cohort.CompletedAt = &at }, field: "cohort_status"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cohort := valid
			test.mutate(&cohort)
			assertInvalidAcademyField(t, cohort.Validate(), test.field)
		})
	}

	before := valid
	assertInvalidAcademyTransition(t, valid.Start(valid.UpdatedAt.Add(time.Minute)))
	if !reflect.DeepEqual(valid, before) {
		t.Error("skipped cohort transition mutated model")
	}
}

func TestApplicationPaymentLifecycle(t *testing.T) {
	t.Run("payment confirms seat", func(t *testing.T) {
		application := newTestApplication(t)
		at := application.UpdatedAt.Add(time.Minute)
		requireNoError(t, application.ConfirmSeat(at))
		if application.Status != ApplicationStatusSeatConfirmed || application.PaymentConfirmedAt == nil {
			t.Errorf("confirmed application = %+v", application)
		}
		assertInvalidAcademyTransition(t, application.Withdraw(at.Add(time.Minute)))
	})

	t.Run("expired checkout can renew", func(t *testing.T) {
		application := newTestApplication(t)
		at := application.UpdatedAt.Add(time.Minute)
		requireNoError(t, application.Expire(at))
		if application.Status != ApplicationStatusExpired || application.ExpiredAt == nil {
			t.Errorf("expired application = %+v", application)
		}
		requireNoError(t, application.Renew(at.Add(time.Minute)))
		if application.Status != ApplicationStatusPaymentPending || application.ExpiredAt != nil {
			t.Errorf("renewed application = %+v", application)
		}
	})

	t.Run("applicant withdraws", func(t *testing.T) {
		application := newTestApplication(t)
		at := application.UpdatedAt.Add(time.Minute)
		requireNoError(t, application.Withdraw(at))
		if application.Status != ApplicationStatusWithdrawn || application.WithdrawnAt == nil {
			t.Errorf("withdrawn application = %+v", application)
		}
	})
}

func TestApplicationRejectsInvalidStateAndPreservesOnFailure(t *testing.T) {
	valid := newTestApplication(t)
	tests := []struct {
		name   string
		mutate func(*Application)
		field  string
	}{
		{name: "application ID", mutate: func(application *Application) { application.ID = "bad" }, field: "application_id"},
		{name: "applicant ID", mutate: func(application *Application) { application.ApplicantUserID = "bad" }, field: "applicant_user_id"},
		{name: "unsupported status", mutate: func(application *Application) { application.Status = "waitlisted" }, field: "application_status"},
		{name: "pending with confirmation", mutate: func(application *Application) { at := application.UpdatedAt; application.PaymentConfirmedAt = &at }, field: "application_status"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			application := valid
			test.mutate(&application)
			assertInvalidAcademyField(t, application.Validate(), test.field)
		})
	}

	before := valid
	err := valid.Renew(valid.UpdatedAt.Add(time.Minute))
	assertInvalidAcademyTransition(t, err)
	if !reflect.DeepEqual(valid, before) {
		t.Error("invalid renewal mutated application")
	}
}

func TestEnrollmentRequiresPaymentConfirmedApplication(t *testing.T) {
	application := newTestApplication(t)
	_, err := NewEnrollment(testEnrollmentID, application, application.UpdatedAt)
	assertInvalidAcademyField(t, err, "application_status")

	requireNoError(t, application.ConfirmSeat(application.UpdatedAt.Add(time.Minute)))
	enrollment, err := NewEnrollment(testEnrollmentID, application, application.UpdatedAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("NewEnrollment() error = %v", err)
	}
	if enrollment.Status != EnrollmentStatusPending || enrollment.CanAccess() ||
		enrollment.ApplicationID != application.ID || enrollment.CohortID != application.CohortID ||
		enrollment.CourseID != application.CourseID ||
		enrollment.UserID != application.ApplicantUserID {
		t.Errorf("new enrollment = %+v", enrollment)
	}
	_, err = NewEnrollment(testEnrollmentID, application, application.UpdatedAt.Add(-time.Second))
	assertInvalidAcademyField(t, err, "created_at")
}

func TestEnrollmentActivationSuspensionReactivationAndCompletion(t *testing.T) {
	enrollment := newTestEnrollment(t)
	activatedAt := enrollment.UpdatedAt.Add(time.Minute)
	if err := enrollment.Activate(activatedAt); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
	if !enrollment.CanAccess() || enrollment.ActivatedAt == nil || !enrollment.ActivatedAt.Equal(activatedAt) {
		t.Errorf("active enrollment = %+v", enrollment)
	}

	suspendedAt := enrollment.UpdatedAt.Add(time.Minute)
	if err := enrollment.Suspend("Code of conduct review", suspendedAt); err != nil {
		t.Fatalf("Suspend() error = %v", err)
	}
	if enrollment.CanAccess() || enrollment.SuspendedAt == nil || enrollment.SuspensionReason == "" {
		t.Errorf("suspended enrollment = %+v", enrollment)
	}

	reactivatedAt := enrollment.UpdatedAt.Add(time.Minute)
	if err := enrollment.Reactivate(reactivatedAt); err != nil {
		t.Fatalf("Reactivate() error = %v", err)
	}
	if !enrollment.CanAccess() || enrollment.SuspendedAt != nil || enrollment.SuspensionReason != "" ||
		enrollment.ActivatedAt == nil || !enrollment.ActivatedAt.Equal(activatedAt) {
		t.Errorf("reactivated enrollment = %+v", enrollment)
	}

	completedAt := enrollment.UpdatedAt.Add(time.Minute)
	if err := enrollment.Complete(completedAt); err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if enrollment.CanAccess() || enrollment.CompletedAt == nil || !enrollment.CompletedAt.Equal(completedAt) {
		t.Errorf("completed enrollment = %+v", enrollment)
	}
	assertInvalidAcademyTransition(t, enrollment.Activate(completedAt.Add(time.Minute)))
}

func TestEnrollmentCancellationFromSupportedStates(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*Enrollment)
	}{
		{name: "pending", setup: func(*Enrollment) {}},
		{name: "active", setup: func(enrollment *Enrollment) {
			requireNoError(t, enrollment.Activate(enrollment.UpdatedAt.Add(time.Minute)))
		}},
		{name: "suspended", setup: func(enrollment *Enrollment) {
			requireNoError(t, enrollment.Activate(enrollment.UpdatedAt.Add(time.Minute)))
			requireNoError(t, enrollment.Suspend("Review", enrollment.UpdatedAt.Add(time.Minute)))
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			enrollment := newTestEnrollment(t)
			test.setup(&enrollment)
			at := enrollment.UpdatedAt.Add(time.Minute)
			if err := enrollment.Cancel("Applicant requested cancellation", at); err != nil {
				t.Fatalf("Cancel() error = %v", err)
			}
			if enrollment.Status != EnrollmentStatusCancelled || enrollment.CancelledAt == nil ||
				enrollment.CancellationReason == "" || enrollment.CanAccess() || enrollment.SuspendedAt != nil {
				t.Errorf("cancelled enrollment = %+v", enrollment)
			}
		})
	}
}

func TestEnrollmentRejectsInvalidStateAndTransitionsAtomically(t *testing.T) {
	valid := newTestEnrollment(t)
	tests := []struct {
		name   string
		mutate func(*Enrollment)
		field  string
	}{
		{name: "enrollment ID", mutate: func(enrollment *Enrollment) { enrollment.ID = "bad" }, field: "enrollment_id"},
		{name: "application ID", mutate: func(enrollment *Enrollment) { enrollment.ApplicationID = "bad" }, field: "application_id"},
		{name: "course ID", mutate: func(enrollment *Enrollment) { enrollment.CourseID = "bad" }, field: "course_id"},
		{name: "user ID", mutate: func(enrollment *Enrollment) { enrollment.UserID = "bad" }, field: "user_id"},
		{name: "unsupported status", mutate: func(enrollment *Enrollment) { enrollment.Status = "expired" }, field: "enrollment_status"},
		{name: "pending activation timestamp", mutate: func(enrollment *Enrollment) { at := enrollment.UpdatedAt; enrollment.ActivatedAt = &at }, field: "enrollment_status"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			enrollment := valid
			test.mutate(&enrollment)
			assertInvalidAcademyField(t, enrollment.Validate(), test.field)
		})
	}

	before := valid
	assertInvalidAcademyTransition(t, valid.Suspend("Review", valid.UpdatedAt.Add(time.Minute)))
	if !reflect.DeepEqual(valid, before) {
		t.Error("invalid suspension mutated enrollment")
	}
	err := valid.Cancel(" ", valid.UpdatedAt.Add(time.Minute))
	assertInvalidAcademyField(t, err, "cancellation_reason")
	if !reflect.DeepEqual(valid, before) {
		t.Error("invalid cancellation mutated enrollment")
	}
}

func newTestCourse(t *testing.T) Course {
	t.Helper()
	return newTestCourseForCohort(t, testCourseID, testCohortID, testInstructorAssignment)
}

func newTestCourseForCohort(
	t *testing.T,
	courseID CourseID,
	cohortID CohortID,
	assignmentID CourseInstructorAssignmentID,
) Course {
	t.Helper()
	assignment := newTestInstructorAssignment(t, courseID, assignmentID)
	course, err := NewCourse(NewCourseParams{
		ID:             courseID,
		CohortID:       cohortID,
		LeadInstructor: assignment,
		Code:           "cloud-engineering",
		Name:           "Cloud Engineering",
		Description:    "Production cloud engineering foundations.",
		CreatedAt:      testAcademyTime(),
	})
	if err != nil {
		t.Fatalf("NewCourse() error = %v", err)
	}
	return course
}

func newTestCohort(t *testing.T) Cohort {
	t.Helper()
	createdAt := testAcademyTime()
	cohort, err := NewCohort(NewCohortParams{
		ID:                  testCohortID,
		Code:                "cloud-2026-09",
		Name:                "September 2026 Cloud Cohort",
		Description:         "Instructor-led cloud engineering cohort.",
		Capacity:            40,
		ApplicationsOpenAt:  createdAt.Add(24 * time.Hour),
		ApplicationsCloseAt: createdAt.Add(14 * 24 * time.Hour),
		StartsAt:            createdAt.Add(21 * 24 * time.Hour),
		EndsAt:              createdAt.Add(105 * 24 * time.Hour),
		CreatedAt:           createdAt,
	})
	if err != nil {
		t.Fatalf("NewCohort() error = %v", err)
	}
	return cohort
}

func newTestApplication(t *testing.T) Application {
	t.Helper()
	cohort := newTestCohort(t)
	requireNoError(t, cohort.OpenApplications(cohort.CreatedAt.Add(time.Minute)))
	course := newPublishedTestCourse(t)
	application, err := NewApplication(
		testApplicationID,
		cohort,
		course,
		testApplicantID,
		cohort.ApplicationsOpenAt,
	)
	if err != nil {
		t.Fatalf("NewApplication() error = %v", err)
	}
	return application
}

func newPublishedTestCourse(t *testing.T) Course {
	t.Helper()
	course := newTestCourse(t)
	assignment := newTestInstructorAssignment(t, course.ID, testInstructorAssignment)
	curriculum := newApprovedCurriculum(t, course, assignment, course.CreatedAt)
	requireNoError(t, course.Publish(curriculum, curriculum.UpdatedAt.Add(time.Minute)))
	course.TuitionAmountMinor = 25_000_000
	course.ApplicationsOpen = true // This shared fixture represents an admission-ready course.
	return course
}

func newTestInstructorAssignment(
	t *testing.T,
	courseID CourseID,
	id CourseInstructorAssignmentID,
) CourseInstructorAssignment {
	t.Helper()
	assignment, err := NewCourseInstructorAssignment(
		id,
		courseID,
		testInstructorID,
		CourseInstructorRoleLead,
		testReviewerID,
		testAcademyTime(),
	)
	if err != nil {
		t.Fatalf("NewCourseInstructorAssignment() error = %v", err)
	}
	return assignment
}

func newApprovedCurriculum(
	t *testing.T,
	course Course,
	instructor CourseInstructorAssignment,
	createdAt time.Time,
) CurriculumVersion {
	t.Helper()
	version, err := NewCurriculumVersion(
		testCurriculumVersionID,
		course,
		instructor,
		1,
		createdAt,
	)
	if err != nil {
		t.Fatalf("NewCurriculumVersion() error = %v", err)
	}
	requireNoError(t, version.Submit(instructor, createdAt.Add(time.Minute)))
	if _, err := version.Approve(testCurriculumReviewID, testReviewerID, createdAt.Add(2*time.Minute)); err != nil {
		t.Fatalf("Approve() error = %v", err)
	}
	return version
}

func newTestEnrollment(t *testing.T) Enrollment {
	t.Helper()
	application := newTestApplication(t)
	requireNoError(t, application.ConfirmSeat(application.UpdatedAt.Add(time.Minute)))
	enrollment, err := NewEnrollment(testEnrollmentID, application, application.UpdatedAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("NewEnrollment() error = %v", err)
	}
	return enrollment
}

func newTestPendingApplicationReservation(t *testing.T) (Application, SeatReservation) {
	t.Helper()
	application := newTestApplication(t)
	reservation, err := NewSeatReservation(
		workflowReservationID,
		application,
		application.CreatedAt,
		application.CreatedAt.Add(defaultSeatReservationDuration),
	)
	if err != nil {
		t.Fatalf("NewSeatReservation() error = %v", err)
	}
	return application, reservation
}

func assertInvalidAcademyField(t *testing.T, err error, field string) {
	t.Helper()
	if !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("error = %v, want ErrInvalidModel", err)
	}
	if !strings.Contains(err.Error(), field) {
		t.Errorf("error = %q, want field %q", err, field)
	}
}

func assertInvalidAcademyTransition(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("error = %v, want ErrInvalidTransition", err)
	}
}

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func testAcademyTime() time.Time {
	return time.Date(2026, 7, 29, 8, 0, 0, 0, time.UTC)
}
