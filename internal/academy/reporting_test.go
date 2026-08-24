package academy

import (
	"context"
	"errors"
	"testing"
)

func TestReportingServiceRequiresDependencies(t *testing.T) {
	if _, err := NewReportingService(nil, &administrationAuthorizerStub{}); !errors.Is(err, ErrReportingUnavailable) {
		t.Fatalf("nil store error = %v", err)
	}
	if _, err := NewReportingService(&reportingStoreStub{}, nil); !errors.Is(err, ErrReportingUnavailable) {
		t.Fatalf("nil authorizer error = %v", err)
	}
}

func TestReportingOverviewRequiresReportingAndAdministratorPermissions(t *testing.T) {
	ctx := context.Background()
	store := &reportingStoreStub{}
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{}}
	service, _ := NewReportingService(store, authorizer)
	if _, err := service.Overview(ctx, adminActorID, nil, 20, 0); !errors.Is(err, ErrReportingForbidden) {
		t.Fatalf("missing reporting permission error = %v", err)
	}
	if store.overviewCalls != 0 {
		t.Fatalf("unauthorized overview persistence calls = %d", store.overviewCalls)
	}
	authorizer.decisions[permissionDecisionKey(adminActorID, PermissionReportingRead)] = true
	if _, err := service.Overview(ctx, adminActorID, nil, 20, 0); !errors.Is(err, ErrReportingForbidden) {
		t.Fatalf("non-administrator overview error = %v", err)
	}
	authorizer.decisions[permissionDecisionKey(adminActorID, PermissionCourseAdminister)] = true
	want := AcademyAdministrationOverview{GeneratedAt: administrationTestTime(), Totals: CourseAdministrationTotals{Courses: 2}, Limit: 20}
	store.overview = want
	got, err := service.Overview(ctx, adminActorID, nil, 20, 0)
	if err != nil || got.Totals.Courses != 2 || store.overviewCalls != 1 {
		t.Fatalf("authorized overview = %+v, %v calls=%d", got, err, store.overviewCalls)
	}
}

func TestReportingCourseScopeAllowsAssignedInstructorOnly(t *testing.T) {
	ctx := context.Background()
	store := &reportingStoreStub{assigned: true, course: CourseAdministrationSnapshot{Report: CourseAdministrationReport{CourseID: adminCourseID}}}
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{
		permissionDecisionKey(adminInstructorID, PermissionReportingRead): true,
		permissionDecisionKey(adminOtherUserID, PermissionReportingRead):  true,
	}}
	service, _ := NewReportingService(store, authorizer)
	got, err := service.Course(ctx, adminInstructorID, adminCourseID)
	if err != nil || got.Report.CourseID != adminCourseID || store.courseCalls != 1 {
		t.Fatalf("assigned course report = %+v, %v calls=%d", got, err, store.courseCalls)
	}
	store.assigned = false
	if _, err := service.Course(ctx, adminOtherUserID, adminCourseID); !errors.Is(err, ErrReportingForbidden) {
		t.Fatalf("unassigned course error = %v", err)
	}
	if store.courseCalls != 1 {
		t.Fatalf("unassigned course reached report query: %d", store.courseCalls)
	}
}

func TestReportingValidatesEnrollmentFilterBeforePersistence(t *testing.T) {
	ctx := context.Background()
	store := &reportingStoreStub{assigned: true}
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{
		permissionDecisionKey(adminInstructorID, PermissionReportingRead): true,
	}}
	service, _ := NewReportingService(store, authorizer)
	invalid := EnrollmentStatus("unknown")
	if _, err := service.Enrollments(ctx, adminInstructorID, adminCourseID, &invalid, 20, 0); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("invalid status error = %v", err)
	}
	if store.enrollmentsCalls != 0 {
		t.Fatalf("invalid filter persistence calls = %d", store.enrollmentsCalls)
	}
}

type reportingStoreStub struct {
	overview             AcademyAdministrationOverview
	course               CourseAdministrationSnapshot
	enrollment           EnrollmentAdministrationSnapshot
	assigned             bool
	overviewCalls        int
	courseCalls          int
	enrollmentsCalls     int
	enrollmentCalls      int
	assignmentCheckCalls int
}

func (stub *reportingStoreStub) Overview(context.Context, *CohortID, int, int) (AcademyAdministrationOverview, error) {
	stub.overviewCalls++
	return stub.overview, nil
}
func (stub *reportingStoreStub) Course(context.Context, CourseID) (CourseAdministrationSnapshot, error) {
	stub.courseCalls++
	return stub.course, nil
}
func (stub *reportingStoreStub) Enrollments(context.Context, CourseID, *EnrollmentStatus, int, int) (EnrollmentAdministrationPage, error) {
	stub.enrollmentsCalls++
	return EnrollmentAdministrationPage{}, nil
}
func (stub *reportingStoreStub) Enrollment(context.Context, EnrollmentID) (EnrollmentAdministrationSnapshot, error) {
	stub.enrollmentCalls++
	return stub.enrollment, nil
}
func (stub *reportingStoreStub) HasActiveInstructorAssignment(context.Context, CourseID, UserID) (bool, error) {
	stub.assignmentCheckCalls++
	return stub.assigned, nil
}
