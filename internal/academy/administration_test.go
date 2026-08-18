package academy

import (
	"context"
	"errors"
	"testing"
	"time"
)

const (
	adminActorID      UserID                       = "21000000-0000-4000-8000-000000000001"
	adminInstructorID UserID                       = "22000000-0000-4000-8000-000000000002"
	adminOtherUserID  UserID                       = "23000000-0000-4000-8000-000000000003"
	adminCohortID     CohortID                     = "24000000-0000-4000-8000-000000000004"
	adminCourseID     CourseID                     = "25000000-0000-4000-8000-000000000005"
	adminAssignmentID CourseInstructorAssignmentID = "26000000-0000-4000-8000-000000000006"
	adminCurriculumID CurriculumVersionID          = "27000000-0000-4000-8000-000000000007"
)

func TestAdministrationServiceRequiresDependencies(t *testing.T) {
	store := &administrationStoreStub{}
	authorizer := &administrationAuthorizerStub{}
	ids := &academyIDGeneratorStub{}
	clock := administrationClockStub{now: administrationTestTime()}
	tests := []struct {
		name       string
		store      AdministrationStore
		authorizer AdministrationAuthorizer
		ids        AcademyIDGenerator
		clock      AdministrationClock
	}{
		{name: "store", authorizer: authorizer, ids: ids, clock: clock},
		{name: "authorizer", store: store, ids: ids, clock: clock},
		{name: "IDs", store: store, authorizer: authorizer, clock: clock},
		{name: "clock", store: store, authorizer: authorizer, ids: ids},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := NewAdministrationService(
				test.store, test.authorizer, test.ids, test.clock,
			)
			if !errors.Is(err, ErrAdministrationUnavailable) {
				t.Fatalf("NewAdministrationService() error = %v", err)
			}
		})
	}
}

func TestAdministrationServiceDeniesBeforePersistence(t *testing.T) {
	store := &administrationStoreStub{}
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{}}
	service := newAdministrationTestService(t, store, authorizer, administrationTestTime())
	_, err := service.CreateCohort(context.Background(), validCreateCohortInput())
	if !errors.Is(err, ErrAdministrationForbidden) {
		t.Fatalf("CreateCohort() error = %v, want forbidden", err)
	}
	if store.createCohortCalls != 0 {
		t.Errorf("CreateCohort() persistence calls = %d, want 0", store.createCohortCalls)
	}
	if authorizer.requests != 1 || authorizer.lastPermission != PermissionCohortAdminister {
		t.Errorf("authorization requests = %d/%q", authorizer.requests, authorizer.lastPermission)
	}
}

func TestAdministrationServiceCreatesCourseWithEligibleLead(t *testing.T) {
	now := administrationTestTime()
	cohort := validAdministrationCohort(t, now)
	store := &administrationStoreStub{cohort: cohort}
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{
		permissionDecisionKey(adminActorID, PermissionCourseAdminister):      true,
		permissionDecisionKey(adminInstructorID, PermissionCurriculumManage): true,
	}}
	ids := &academyIDGeneratorStub{ids: []string{
		string(adminCourseID), string(adminAssignmentID),
	}}
	service, err := NewAdministrationService(
		store, authorizer, ids, administrationClockStub{now: now.Add(time.Minute)},
	)
	if err != nil {
		t.Fatalf("NewAdministrationService() error = %v", err)
	}
	course, lead, err := service.CreateCourse(context.Background(), CreateCourseInput{
		ActorID: adminActorID, CohortID: cohort.ID,
		LeadInstructor: adminInstructorID, Code: "devops", Name: "DevOps",
		Description: "DevOps engineering.",
	})
	if err != nil {
		t.Fatalf("CreateCourse() error = %v", err)
	}
	if course.ID != adminCourseID || course.CohortID != cohort.ID ||
		course.LeadInstructorAssignmentID != adminAssignmentID ||
		lead.ID != adminAssignmentID || lead.InstructorUserID != adminInstructorID ||
		lead.Role != CourseInstructorRoleLead {
		t.Errorf("created course/lead = %+v / %+v", course, lead)
	}
	if store.createCourseCalls != 1 || authorizer.requests != 2 {
		t.Errorf("calls = store %d / authorizer %d", store.createCourseCalls, authorizer.requests)
	}
}

func TestAdministrationServiceRejectsIneligibleLead(t *testing.T) {
	now := administrationTestTime()
	store := &administrationStoreStub{cohort: validAdministrationCohort(t, now)}
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{
		permissionDecisionKey(adminActorID, PermissionCourseAdminister): true,
	}}
	service := newAdministrationTestService(t, store, authorizer, now)
	_, _, err := service.CreateCourse(context.Background(), CreateCourseInput{
		ActorID: adminActorID, CohortID: adminCohortID,
		LeadInstructor: adminInstructorID, Code: "devops", Name: "DevOps",
	})
	if !errors.Is(err, ErrInstructorNotEligible) {
		t.Fatalf("CreateCourse() error = %v, want ineligible instructor", err)
	}
	if store.findCohortCalls != 0 || store.createCourseCalls != 0 {
		t.Errorf("persistence calls = find %d / create %d", store.findCohortCalls, store.createCourseCalls)
	}
}

func TestAdministrationServiceRequiresPublishedCourseToOpenCohort(t *testing.T) {
	now := administrationTestTime()
	store := &administrationStoreStub{
		cohort: validAdministrationCohort(t, now), publishedCourses: 0,
	}
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{
		permissionDecisionKey(adminActorID, PermissionCohortAdminister): true,
	}}
	service := newAdministrationTestService(t, store, authorizer, now.Add(time.Minute))
	_, err := service.OpenCohortApplications(context.Background(), CohortMutationInput{
		ActorID: adminActorID, CohortID: adminCohortID,
	})
	if !errors.Is(err, ErrAdministrationConflict) {
		t.Fatalf("OpenCohortApplications() error = %v, want conflict", err)
	}
	if store.updateCohortCalls != 0 {
		t.Errorf("UpdateCohort() calls = %d, want 0", store.updateCohortCalls)
	}
}

func TestAdministrationServiceRejectsCurriculumSubmissionByDifferentInstructor(t *testing.T) {
	now := administrationTestTime()
	course, assignment := validAdministrationCourse(t, now)
	version, err := NewCurriculumVersion(
		adminCurriculumID, course, assignment, 1, now.Add(time.Minute),
	)
	if err != nil {
		t.Fatalf("NewCurriculumVersion() error = %v", err)
	}
	otherAssignment, err := NewCourseInstructorAssignment(
		"28000000-0000-4000-8000-000000000008", course.ID,
		adminOtherUserID, CourseInstructorRoleAssistant, adminActorID,
		now.Add(time.Minute),
	)
	if err != nil {
		t.Fatalf("NewCourseInstructorAssignment() error = %v", err)
	}
	store := &administrationStoreStub{
		version: version, activeAssignment: otherAssignment, hasCurriculumContent: true,
	}
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{
		permissionDecisionKey(adminOtherUserID, PermissionCurriculumManage): true,
	}}
	service := newAdministrationTestService(t, store, authorizer, now.Add(2*time.Minute))
	_, err = service.SubmitCurriculum(context.Background(), CurriculumMutationInput{
		ActorID: adminOtherUserID, VersionID: version.ID,
	})
	if !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("SubmitCurriculum() error = %v, want invalid model", err)
	}
	if store.updateCurriculumCalls != 0 {
		t.Errorf("UpdateCurriculumVersion() calls = %d, want 0", store.updateCurriculumCalls)
	}
}

func TestAdministrationServiceRejectsCurriculumSelfReview(t *testing.T) {
	now := administrationTestTime()
	course, assignment := validAdministrationCourse(t, now)
	version, err := NewCurriculumVersion(
		adminCurriculumID, course, assignment, 1, now.Add(time.Minute),
	)
	if err != nil {
		t.Fatalf("NewCurriculumVersion() error = %v", err)
	}
	if err := version.Submit(assignment, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	store := &administrationStoreStub{version: version}
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{
		permissionDecisionKey(adminInstructorID, PermissionCurriculumReview): true,
	}}
	service := newAdministrationTestService(t, store, authorizer, now.Add(3*time.Minute))
	_, _, err = service.ApproveCurriculum(context.Background(), CurriculumMutationInput{
		ActorID: adminInstructorID, VersionID: version.ID,
	})
	if !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("ApproveCurriculum() error = %v, want separation failure", err)
	}
	if store.reviewCurriculumCalls != 0 {
		t.Errorf("ReviewCurriculumVersion() calls = %d, want 0", store.reviewCurriculumCalls)
	}
}

func TestAdministrationServiceWrapsAuthorizationFailure(t *testing.T) {
	authorizerError := errors.New("identity unavailable")
	service := newAdministrationTestService(
		t, &administrationStoreStub{},
		&administrationAuthorizerStub{err: authorizerError},
		administrationTestTime(),
	)
	_, err := service.CreateCohort(context.Background(), validCreateCohortInput())
	if !errors.Is(err, ErrAdministrationUnavailable) || !errors.Is(err, authorizerError) {
		t.Fatalf("CreateCohort() error = %v", err)
	}
}

type administrationAuthorizerStub struct {
	decisions      map[string]bool
	err            error
	requests       int
	lastPermission string
}

func (stub *administrationAuthorizerStub) HasPermission(
	_ context.Context,
	userID UserID,
	permission string,
) (bool, error) {
	stub.requests++
	stub.lastPermission = permission
	if stub.err != nil {
		return false, stub.err
	}
	return stub.decisions[permissionDecisionKey(userID, permission)], nil
}

func permissionDecisionKey(userID UserID, permission string) string {
	return string(userID) + ":" + permission
}

type academyIDGeneratorStub struct {
	ids   []string
	index int
	err   error
}

func (stub *academyIDGeneratorStub) NewID() (string, error) {
	if stub.err != nil {
		return "", stub.err
	}
	if stub.index >= len(stub.ids) {
		return "29000000-0000-4000-8000-000000000009", nil
	}
	id := stub.ids[stub.index]
	stub.index++
	return id, nil
}

type administrationClockStub struct{ now time.Time }

func (stub administrationClockStub) Now() time.Time { return stub.now }

type administrationStoreStub struct {
	AdministrationStore
	cohort                Cohort
	course                Course
	version               CurriculumVersion
	activeAssignment      CourseInstructorAssignment
	publishedCourses      int
	createCohortCalls     int
	findCohortCalls       int
	updateCohortCalls     int
	createCourseCalls     int
	updateCurriculumCalls int
	reviewCurriculumCalls int
	hasCurriculumContent  bool
}

func (stub *administrationStoreStub) CreateCohort(
	_ context.Context,
	cohort Cohort,
	_ UserID,
) (Cohort, error) {
	stub.createCohortCalls++
	stub.cohort = cohort
	return cohort, nil
}

func (stub *administrationStoreStub) FindCohort(
	context.Context,
	CohortID,
) (Cohort, error) {
	stub.findCohortCalls++
	return stub.cohort, nil
}

func (stub *administrationStoreStub) UpdateCohort(
	_ context.Context,
	cohort Cohort,
	_ time.Time,
	_ UserID,
) (Cohort, error) {
	stub.updateCohortCalls++
	stub.cohort = cohort
	return cohort, nil
}

func (stub *administrationStoreStub) CountPublishedCourses(
	context.Context,
	CohortID,
) (int, error) {
	return stub.publishedCourses, nil
}

func (stub *administrationStoreStub) CreateCourse(
	_ context.Context,
	course Course,
	lead CourseInstructorAssignment,
	_ UserID,
) (Course, CourseInstructorAssignment, error) {
	stub.createCourseCalls++
	stub.course = course
	return course, lead, nil
}

func (stub *administrationStoreStub) FindCourse(
	context.Context,
	CourseID,
) (Course, error) {
	return stub.course, nil
}

func (stub *administrationStoreStub) FindActiveInstructorAssignment(
	context.Context,
	CourseID,
	UserID,
	time.Time,
) (CourseInstructorAssignment, error) {
	return stub.activeAssignment, nil
}

func (stub *administrationStoreStub) FindCurriculumVersion(
	context.Context,
	CurriculumVersionID,
) (CurriculumVersion, error) {
	return stub.version, nil
}

func (stub *administrationStoreStub) HasCurriculumContent(
	context.Context,
	CurriculumVersionID,
) (bool, error) {
	return stub.hasCurriculumContent, nil
}

func (stub *administrationStoreStub) UpdateCurriculumVersion(
	_ context.Context,
	version CurriculumVersion,
	_ time.Time,
	_ UserID,
) (CurriculumVersion, error) {
	stub.updateCurriculumCalls++
	stub.version = version
	return version, nil
}

func (stub *administrationStoreStub) ReviewCurriculumVersion(
	_ context.Context,
	version CurriculumVersion,
	review CurriculumReview,
	_ time.Time,
	_ UserID,
) (CurriculumVersion, CurriculumReview, error) {
	stub.reviewCurriculumCalls++
	stub.version = version
	return version, review, nil
}

func newAdministrationTestService(
	t *testing.T,
	store AdministrationStore,
	authorizer AdministrationAuthorizer,
	now time.Time,
) *AdministrationService {
	t.Helper()
	service, err := NewAdministrationService(
		store,
		authorizer,
		&academyIDGeneratorStub{},
		administrationClockStub{now: now},
	)
	if err != nil {
		t.Fatalf("NewAdministrationService() error = %v", err)
	}
	return service
}

func validCreateCohortInput() CreateCohortInput {
	now := administrationTestTime()
	return CreateCohortInput{
		ActorID: adminActorID, Code: "cohort-2", Name: "Cohort 2",
		Description: "Second intake.", Capacity: 200,
		ApplicationsOpenAt:  now.Add(time.Hour),
		ApplicationsCloseAt: now.Add(48 * time.Hour),
		StartsAt:            now.Add(72 * time.Hour), EndsAt: now.Add(12 * 7 * 24 * time.Hour),
	}
}

func validAdministrationCohort(t *testing.T, now time.Time) Cohort {
	t.Helper()
	cohort, err := NewCohort(NewCohortParams{
		ID: adminCohortID, Code: "cohort-2", Name: "Cohort 2",
		Description: "Second intake.", Capacity: 200,
		ApplicationsOpenAt:  now.Add(time.Hour),
		ApplicationsCloseAt: now.Add(48 * time.Hour),
		StartsAt:            now.Add(72 * time.Hour), EndsAt: now.Add(12 * 7 * 24 * time.Hour),
		CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("NewCohort() error = %v", err)
	}
	return cohort
}

func validAdministrationCourse(
	t *testing.T,
	now time.Time,
) (Course, CourseInstructorAssignment) {
	t.Helper()
	assignment, err := NewCourseInstructorAssignment(
		adminAssignmentID, adminCourseID, adminInstructorID,
		CourseInstructorRoleLead, adminActorID, now,
	)
	if err != nil {
		t.Fatalf("NewCourseInstructorAssignment() error = %v", err)
	}
	course, err := NewCourse(NewCourseParams{
		ID: adminCourseID, CohortID: adminCohortID,
		LeadInstructor: assignment, Code: "devops", Name: "DevOps",
		Description: "DevOps engineering.", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("NewCourse() error = %v", err)
	}
	return course, assignment
}

func administrationTestTime() time.Time {
	return time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
}
