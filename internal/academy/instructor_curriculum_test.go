package academy

import (
	"reflect"
	"testing"
	"time"
)

const (
	testSecondReviewID CurriculumReviewID = "ffffffff-ffff-4fff-8fff-ffffffffffff"
)

func TestCourseCreationRequiresActiveLeadInstructor(t *testing.T) {
	assignment := newTestInstructorAssignment(t, testCourseID, testInstructorAssignment)
	course, err := NewCourse(testCourseParams(assignment, testCourseID, testCohortID))
	if err != nil {
		t.Fatalf("NewCourse() error = %v", err)
	}
	if course.CohortID != testCohortID || course.LeadInstructorAssignmentID != assignment.ID {
		t.Errorf("course hierarchy/lead = %q/%q", course.CohortID, course.LeadInstructorAssignmentID)
	}

	tests := []struct {
		name       string
		assignment func() CourseInstructorAssignment
		field      string
	}{
		{
			name: "assignment belongs to another course",
			assignment: func() CourseInstructorAssignment {
				return newTestInstructorAssignment(t, testOtherCourseID, testInstructorAssignment)
			},
			field: "lead_instructor_assignment",
		},
		{
			name: "assistant is not the required lead",
			assignment: func() CourseInstructorAssignment {
				value := assignment
				value.Role = CourseInstructorRoleAssistant
				return value
			},
			field: "lead_instructor_assignment",
		},
		{
			name: "revoked lead",
			assignment: func() CourseInstructorAssignment {
				value := assignment
				requireNoError(t, value.Revoke(testReviewerID, "Instructor reassigned", value.AssignedAt.Add(time.Minute)))
				return value
			},
			field: "lead_instructor_assignment",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			params := testCourseParams(test.assignment(), testCourseID, testCohortID)
			if test.name == "revoked lead" {
				params.CreatedAt = params.CreatedAt.Add(2 * time.Minute)
			}
			_, err := NewCourse(params)
			assertInvalidAcademyField(t, err, test.field)
		})
	}
}

func TestCourseInstructorAssignmentLifecycleAndAuthorization(t *testing.T) {
	assignment := newTestInstructorAssignment(t, testCourseID, testInstructorAssignment)
	if !assignment.ActiveAt(assignment.AssignedAt) ||
		!assignment.CanManage(testCourseID, testInstructorID, assignment.AssignedAt) {
		t.Fatalf("new assignment not active/manageable: %+v", assignment)
	}
	if assignment.CanManage(testOtherCourseID, testInstructorID, assignment.AssignedAt) ||
		assignment.CanManage(testCourseID, testApplicantID, assignment.AssignedAt) {
		t.Error("assignment authorized wrong course or user")
	}

	before := assignment
	err := assignment.Revoke(testReviewerID, " ", assignment.AssignedAt.Add(time.Minute))
	assertInvalidAcademyField(t, err, "revocation_reason")
	if !reflect.DeepEqual(assignment, before) {
		t.Error("invalid revocation mutated assignment")
	}

	revokedAt := assignment.AssignedAt.Add(time.Minute)
	if err := assignment.Revoke(testReviewerID, "Instructor reassigned", revokedAt); err != nil {
		t.Fatalf("Revoke() error = %v", err)
	}
	if assignment.ActiveAt(revokedAt) || assignment.CanManage(testCourseID, testInstructorID, revokedAt) {
		t.Error("revoked assignment remained active")
	}
	assertInvalidAcademyField(
		t,
		assignment.Revoke(testReviewerID, "Again", revokedAt.Add(time.Minute)),
		"revoked_at",
	)
}

func TestInstructorAssignmentRejectsInvalidStoredState(t *testing.T) {
	valid := newTestInstructorAssignment(t, testCourseID, testInstructorAssignment)
	tests := []struct {
		name   string
		mutate func(*CourseInstructorAssignment)
		field  string
	}{
		{name: "assignment ID", mutate: func(value *CourseInstructorAssignment) { value.ID = "bad" }, field: "course_instructor_assignment_id"},
		{name: "course ID", mutate: func(value *CourseInstructorAssignment) { value.CourseID = "bad" }, field: "course_id"},
		{name: "instructor ID", mutate: func(value *CourseInstructorAssignment) { value.InstructorUserID = "bad" }, field: "instructor_user_id"},
		{name: "role", mutate: func(value *CourseInstructorAssignment) { value.Role = "owner" }, field: "instructor_role"},
		{name: "assigner", mutate: func(value *CourseInstructorAssignment) { value.AssignedByUserID = "bad" }, field: "assigned_by_user_id"},
		{name: "assignment time", mutate: func(value *CourseInstructorAssignment) { value.AssignedAt = time.Time{} }, field: "assigned_at"},
		{name: "partial revocation", mutate: func(value *CourseInstructorAssignment) { value.RevocationReason = "Removed" }, field: "revoked_at"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assignment := valid
			test.mutate(&assignment)
			assertInvalidAcademyField(t, assignment.Validate(), test.field)
		})
	}
}

func TestCurriculumReviewPreservesDecisionsAndSeparationOfDuties(t *testing.T) {
	course := newTestCourse(t)
	instructor := newTestInstructorAssignment(t, course.ID, testInstructorAssignment)
	version, err := NewCurriculumVersion(
		testCurriculumVersionID,
		course,
		instructor,
		1,
		course.CreatedAt,
	)
	if err != nil {
		t.Fatalf("NewCurriculumVersion() error = %v", err)
	}
	if version.Status != CurriculumVersionStatusDraft || version.SourceVersionID != nil {
		t.Fatalf("new curriculum version = %+v", version)
	}

	submittedAt := version.UpdatedAt.Add(time.Minute)
	if err := version.Submit(instructor, submittedAt); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	beforeSelfReview := version
	_, err = version.Approve(testCurriculumReviewID, testInstructorID, submittedAt.Add(time.Minute))
	assertInvalidAcademyField(t, err, "reviewer_user_id")
	if !reflect.DeepEqual(version, beforeSelfReview) {
		t.Error("self-approval mutated curriculum")
	}

	requestedAt := submittedAt.Add(time.Minute)
	changeRequest, err := version.RequestChanges(
		testCurriculumReviewID,
		testReviewerID,
		"Add an incident-response assessment",
		requestedAt,
	)
	if err != nil {
		t.Fatalf("RequestChanges() error = %v", err)
	}
	if changeRequest.Decision != CurriculumReviewDecisionChangesRequested ||
		changeRequest.Feedback == "" || version.Status != CurriculumVersionStatusChangesRequested {
		t.Errorf("change request/version = %+v / %+v", changeRequest, version)
	}
	preservedChangeRequest := changeRequest

	resubmittedAt := requestedAt.Add(time.Minute)
	if err := version.Submit(instructor, resubmittedAt); err != nil {
		t.Fatalf("resubmit error = %v", err)
	}
	approvedAt := resubmittedAt.Add(time.Minute)
	approval, err := version.Approve(testSecondReviewID, testReviewerID, approvedAt)
	if err != nil {
		t.Fatalf("Approve() error = %v", err)
	}
	if approval.Decision != CurriculumReviewDecisionApproved || approval.Feedback != "" ||
		version.Status != CurriculumVersionStatusApproved || version.ApprovedAt == nil ||
		version.LatestReviewID == nil || *version.LatestReviewID != approval.ID {
		t.Errorf("approval/version = %+v / %+v", approval, version)
	}
	if changeRequest != preservedChangeRequest {
		t.Error("later approval mutated the prior review decision")
	}
	assertInvalidAcademyTransition(t, version.Submit(instructor, approvedAt.Add(time.Minute)))
}

func TestCurriculumSubmissionRequiresCurrentInstructorAssignment(t *testing.T) {
	course := newTestCourse(t)
	instructor := newTestInstructorAssignment(t, course.ID, testInstructorAssignment)
	version, err := NewCurriculumVersion(
		testCurriculumVersionID,
		course,
		instructor,
		1,
		course.CreatedAt,
	)
	if err != nil {
		t.Fatalf("NewCurriculumVersion() error = %v", err)
	}
	revokedAt := course.CreatedAt.Add(time.Minute)
	requireNoError(t, instructor.Revoke(testReviewerID, "Instructor replaced", revokedAt))
	before := version
	err = version.Submit(instructor, revokedAt.Add(time.Minute))
	assertInvalidAcademyField(t, err, "instructor_assignment")
	if !reflect.DeepEqual(version, before) {
		t.Error("submission through a revoked assignment mutated curriculum")
	}
}

func TestCurriculumModelsRejectInvalidStoredState(t *testing.T) {
	course := newTestCourse(t)
	instructor := newTestInstructorAssignment(t, course.ID, testInstructorAssignment)
	valid, err := NewCurriculumVersion(
		testCurriculumVersionID,
		course,
		instructor,
		1,
		course.CreatedAt,
	)
	if err != nil {
		t.Fatalf("NewCurriculumVersion() error = %v", err)
	}
	versionTests := []struct {
		name   string
		mutate func(*CurriculumVersion)
		field  string
	}{
		{name: "version ID", mutate: func(value *CurriculumVersion) { value.ID = "bad" }, field: "curriculum_version_id"},
		{name: "course ID", mutate: func(value *CurriculumVersion) { value.CourseID = "bad" }, field: "course_id"},
		{name: "version number", mutate: func(value *CurriculumVersion) { value.VersionNumber = 0 }, field: "version_number"},
		{name: "self source", mutate: func(value *CurriculumVersion) { source := value.ID; value.SourceVersionID = &source }, field: "source_curriculum_version_id"},
		{name: "author", mutate: func(value *CurriculumVersion) { value.CreatedByUserID = "bad" }, field: "created_by_user_id"},
		{name: "status", mutate: func(value *CurriculumVersion) { value.Status = "published" }, field: "curriculum_version_status"},
		{name: "draft submission", mutate: func(value *CurriculumVersion) { at := value.CreatedAt; value.SubmittedAt = &at }, field: "curriculum_version_status"},
	}
	for _, test := range versionTests {
		t.Run("version "+test.name, func(t *testing.T) {
			version := valid
			test.mutate(&version)
			assertInvalidAcademyField(t, version.Validate(), test.field)
		})
	}

	validReview := CurriculumReview{
		ID:                  testCurriculumReviewID,
		CurriculumVersionID: testCurriculumVersionID,
		Decision:            CurriculumReviewDecisionChangesRequested,
		ReviewerUserID:      testReviewerID,
		Feedback:            "Add practical assessment",
		DecidedAt:           course.CreatedAt.Add(time.Minute),
	}
	if err := validReview.Validate(); err != nil {
		t.Fatalf("valid CurriculumReview.Validate() error = %v", err)
	}
	reviewTests := []struct {
		name   string
		mutate func(*CurriculumReview)
		field  string
	}{
		{name: "review ID", mutate: func(value *CurriculumReview) { value.ID = "bad" }, field: "curriculum_review_id"},
		{name: "version ID", mutate: func(value *CurriculumReview) { value.CurriculumVersionID = "bad" }, field: "curriculum_version_id"},
		{name: "decision", mutate: func(value *CurriculumReview) { value.Decision = "rejected" }, field: "curriculum_review_decision"},
		{name: "reviewer", mutate: func(value *CurriculumReview) { value.ReviewerUserID = "bad" }, field: "reviewer_user_id"},
		{name: "decision time", mutate: func(value *CurriculumReview) { value.DecidedAt = time.Time{} }, field: "decided_at"},
		{name: "blank feedback", mutate: func(value *CurriculumReview) { value.Feedback = "" }, field: "review_feedback"},
	}
	for _, test := range reviewTests {
		t.Run("review "+test.name, func(t *testing.T) {
			review := validReview
			test.mutate(&review)
			assertInvalidAcademyField(t, review.Validate(), test.field)
		})
	}
}

func TestCurriculumCloneCreatesIndependentDraftForNewCohortCourse(t *testing.T) {
	sourceCourse := newTestCourse(t)
	sourceInstructor := newTestInstructorAssignment(t, sourceCourse.ID, testInstructorAssignment)
	source := newApprovedCurriculum(t, sourceCourse, sourceInstructor, sourceCourse.CreatedAt)
	sourceBeforeClone := source

	targetInstructor := newTestInstructorAssignment(t, testOtherCourseID, testOtherAssignmentID)
	targetCourse, err := NewCourse(testCourseParams(targetInstructor, testOtherCourseID, testOtherCohortID))
	if err != nil {
		t.Fatalf("target NewCourse() error = %v", err)
	}
	clonedAt := source.UpdatedAt.Add(time.Minute)
	clone, err := CloneCurriculumVersion(
		testOtherCurriculumID,
		targetCourse,
		targetInstructor,
		1,
		source,
		clonedAt,
	)
	if err != nil {
		t.Fatalf("CloneCurriculumVersion() error = %v", err)
	}
	if clone.Status != CurriculumVersionStatusDraft || clone.CourseID != targetCourse.ID ||
		clone.SourceVersionID == nil || *clone.SourceVersionID != source.ID || clone.ID == source.ID {
		t.Errorf("cloned curriculum = %+v", clone)
	}
	if !reflect.DeepEqual(source, sourceBeforeClone) {
		t.Error("cloning mutated the approved source version")
	}

	beforePublication := targetCourse
	err = targetCourse.Publish(clone, clonedAt.Add(time.Minute))
	assertInvalidAcademyField(t, err, "curriculum_version_status")
	if !reflect.DeepEqual(targetCourse, beforePublication) {
		t.Error("publishing with a draft clone mutated the course")
	}

	requireNoError(t, clone.Submit(targetInstructor, clonedAt.Add(time.Minute)))
	if _, err := clone.Approve(testSecondReviewID, testReviewerID, clonedAt.Add(2*time.Minute)); err != nil {
		t.Fatalf("approve cloned curriculum: %v", err)
	}
	if err := targetCourse.Publish(clone, clonedAt.Add(3*time.Minute)); err != nil {
		t.Fatalf("publish target course: %v", err)
	}
	if targetCourse.Status != CourseStatusPublished || targetCourse.AcceptsApplications() {
		t.Error("publishing the approved clone must leave course admissions closed")
	}
}

func TestCurriculumCloneAndPublicationRejectInvalidSources(t *testing.T) {
	course := newTestCourse(t)
	instructor := newTestInstructorAssignment(t, course.ID, testInstructorAssignment)
	draft, err := NewCurriculumVersion(testCurriculumVersionID, course, instructor, 1, course.CreatedAt)
	if err != nil {
		t.Fatalf("NewCurriculumVersion() error = %v", err)
	}
	_, err = CloneCurriculumVersion(
		testOtherCurriculumID,
		course,
		instructor,
		2,
		draft,
		course.CreatedAt.Add(time.Minute),
	)
	assertInvalidAcademyField(t, err, "source_curriculum_version_status")

	approved := newApprovedCurriculum(t, course, instructor, course.CreatedAt)
	otherCourse := newTestCourseForCohort(t, testOtherCourseID, testOtherCohortID, testOtherAssignmentID)
	before := otherCourse
	err = otherCourse.Publish(approved, approved.UpdatedAt.Add(time.Minute))
	assertInvalidAcademyField(t, err, "curriculum_version")
	if !reflect.DeepEqual(otherCourse, before) {
		t.Error("wrong-course curriculum mutated course")
	}
}

func TestApplicationSelectsPublishedCourseWithinOpenCohort(t *testing.T) {
	cohort := newTestCohort(t)
	requireNoError(t, cohort.OpenApplications(cohort.CreatedAt.Add(time.Minute)))
	selectedCourse := newPublishedTestCourse(t)
	submittedAt := cohort.ApplicationsOpenAt

	application, err := NewApplication(
		testApplicationID,
		cohort,
		selectedCourse,
		testApplicantID,
		submittedAt,
	)
	if err != nil {
		t.Fatalf("NewApplication() error = %v", err)
	}
	if application.CohortID != cohort.ID || application.CourseID != selectedCourse.ID {
		t.Errorf("application hierarchy = %q/%q", application.CohortID, application.CourseID)
	}

	wrongCohortCourse := newTestCourseForCohort(t, testOtherCourseID, testOtherCohortID, testOtherAssignmentID)
	otherInstructor := newTestInstructorAssignment(t, wrongCohortCourse.ID, testOtherAssignmentID)
	otherCurriculum := newApprovedCurriculum(t, wrongCohortCourse, otherInstructor, wrongCohortCourse.CreatedAt)
	requireNoError(t, wrongCohortCourse.Publish(otherCurriculum, otherCurriculum.UpdatedAt.Add(time.Minute)))
	_, err = NewApplication(testApplicationID, cohort, wrongCohortCourse, testApplicantID, submittedAt)
	assertInvalidAcademyField(t, err, "course_id")

	draftCourse := newTestCourse(t)
	_, err = NewApplication(testApplicationID, cohort, draftCourse, testApplicantID, submittedAt)
	assertInvalidAcademyField(t, err, "course_status")

	closedCohort := newTestCohort(t)
	_, err = NewApplication(testApplicationID, closedCohort, selectedCourse, testApplicantID, submittedAt)
	assertInvalidAcademyField(t, err, "cohort_status")
}

func testCourseParams(
	assignment CourseInstructorAssignment,
	courseID CourseID,
	cohortID CohortID,
) NewCourseParams {
	return NewCourseParams{
		ID:             courseID,
		CohortID:       cohortID,
		LeadInstructor: assignment,
		Code:           "cloud-engineering",
		Name:           "Cloud Engineering",
		Description:    "Production cloud engineering foundations.",
		CreatedAt:      testAcademyTime(),
	}
}
