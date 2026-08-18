package academy

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCurriculumContentServiceReplacesOwnedEditableSnapshot(t *testing.T) {
	createdAt := testAcademyTime()
	course := newTestCourse(t)
	assignment := newTestInstructorAssignment(t, course.ID, testInstructorAssignment)
	version, err := NewCurriculumVersion(
		testCurriculumVersionID, course, assignment, 1, createdAt,
	)
	if err != nil {
		t.Fatalf("NewCurriculumVersion() error = %v", err)
	}
	store := &curriculumContentStoreStub{course: course, version: version, assignment: assignment}
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{
		permissionDecisionKey(testInstructorID, PermissionCurriculumManage): true,
		permissionDecisionKey(testReviewerID, PermissionCurriculumReview):   true,
	}}
	service, err := NewCurriculumContentService(
		store, authorizer,
		&academyIDGeneratorStub{ids: []string{
			"31000000-0000-4000-8000-000000000001",
			"32000000-0000-4000-8000-000000000002",
		}},
		administrationClockStub{now: createdAt.Add(time.Minute)},
	)
	if err != nil {
		t.Fatalf("NewCurriculumContentService() error = %v", err)
	}
	if _, err := service.GetVersionContent(context.Background(), testReviewerID, version.ID); !errors.Is(err, ErrCurriculumContentForbidden) {
		t.Fatalf("GetVersionContent(draft reviewer) error = %v", err)
	}

	result, err := service.ReplaceVersionContent(context.Background(), ReplaceCurriculumContentInput{
		ActorID: testInstructorID, VersionID: version.ID, ExpectedUpdatedAt: version.UpdatedAt,
		Weeks: []CurriculumWeekDraft{{
			Title: "Foundations", Summary: "Core platform concepts.",
			Materials: []CurriculumMaterialDraft{{
				Kind: CurriculumMaterialKindRepository, Title: "Exercises",
				URL: "https://github.com/Kybern-Nexus/exercises",
			}},
		}},
	})
	if err != nil {
		t.Fatalf("ReplaceVersionContent() error = %v", err)
	}
	if store.replaceCalls != 1 || len(result.Content.Weeks) != 1 ||
		result.Content.Weeks[0].Position != 1 ||
		len(result.Content.Weeks[0].Materials) != 1 ||
		result.Content.Weeks[0].Materials[0].Position != 1 {
		t.Fatalf("replacement result = %+v, calls = %d", result, store.replaceCalls)
	}

	_, err = service.ReplaceVersionContent(context.Background(), ReplaceCurriculumContentInput{
		ActorID: testReviewerID, VersionID: version.ID,
		ExpectedUpdatedAt: result.Version.UpdatedAt, Weeks: []CurriculumWeekDraft{},
	})
	if !errors.Is(err, ErrCurriculumContentForbidden) || store.replaceCalls != 1 {
		t.Fatalf("non-owner replacement error/calls = %v/%d", err, store.replaceCalls)
	}
}

func TestCurriculumContentServiceAllowsReviewerPreviewAndActiveLearnerRead(t *testing.T) {
	createdAt := testAcademyTime()
	course := newTestCourse(t)
	assignment := newTestInstructorAssignment(t, course.ID, testInstructorAssignment)
	version := newApprovedCurriculum(t, course, assignment, createdAt)
	if err := course.Publish(version, version.UpdatedAt.Add(time.Minute)); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	week, err := NewCurriculumWeek(
		"31000000-0000-4000-8000-000000000001", version.ID, 1,
		"Foundations", "", nil, createdAt,
	)
	if err != nil {
		t.Fatalf("NewCurriculumWeek() error = %v", err)
	}
	content, err := NewCurriculumContent(version.ID, []CurriculumWeek{week}, version.UpdatedAt)
	if err != nil {
		t.Fatalf("NewCurriculumContent() error = %v", err)
	}
	store := &curriculumContentStoreStub{
		course: course, version: version, assignment: assignment,
		content: content, activeEnrollment: true,
	}
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{
		permissionDecisionKey(testReviewerID, PermissionCurriculumReview): true,
	}}
	service, err := NewCurriculumContentService(
		store, authorizer, &academyIDGeneratorStub{},
		administrationClockStub{now: course.UpdatedAt.Add(time.Minute)},
	)
	if err != nil {
		t.Fatalf("NewCurriculumContentService() error = %v", err)
	}
	if _, err := service.GetVersionContent(context.Background(), testReviewerID, version.ID); err != nil {
		t.Fatalf("GetVersionContent(reviewer) error = %v", err)
	}
	if _, err := service.GetPublishedCourseContent(context.Background(), testApplicantID, course.ID); err != nil {
		t.Fatalf("GetPublishedCourseContent(active learner) error = %v", err)
	}
	store.activeEnrollment = false
	if _, err := service.GetPublishedCourseContent(context.Background(), testApplicantID, course.ID); !errors.Is(err, ErrCurriculumContentForbidden) {
		t.Fatalf("GetPublishedCourseContent(non-enrolled) error = %v", err)
	}
}

type curriculumContentStoreStub struct {
	course           Course
	version          CurriculumVersion
	assignment       CourseInstructorAssignment
	content          CurriculumContent
	activeEnrollment bool
	replaceCalls     int
}

func (stub *curriculumContentStoreStub) FindCourse(context.Context, CourseID) (Course, error) {
	return stub.course, nil
}
func (stub *curriculumContentStoreStub) FindCurriculumVersion(context.Context, CurriculumVersionID) (CurriculumVersion, error) {
	return stub.version, nil
}
func (stub *curriculumContentStoreStub) FindActiveInstructorAssignment(context.Context, CourseID, UserID, time.Time) (CourseInstructorAssignment, error) {
	return stub.assignment, nil
}
func (stub *curriculumContentStoreStub) FindCurriculumContent(context.Context, CurriculumVersionID) (CurriculumContent, error) {
	return stub.content, nil
}
func (stub *curriculumContentStoreStub) ReplaceCurriculumContent(
	_ context.Context,
	version CurriculumVersion,
	content CurriculumContent,
	_ time.Time,
	_ UserID,
) (CurriculumVersion, CurriculumContent, error) {
	stub.replaceCalls++
	version.UpdatedAt = content.UpdatedAt
	stub.version, stub.content = version, content
	return version, content, nil
}
func (stub *curriculumContentStoreStub) HasActiveEnrollment(context.Context, UserID, CourseID) (bool, error) {
	return stub.activeEnrollment, nil
}
