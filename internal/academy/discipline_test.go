package academy

import (
	"context"
	"errors"
	"testing"
	"time"
)

const (
	disciplineActorID  UserID               = "71000000-0000-4000-8000-000000000001"
	disciplineActionID DisciplinaryActionID = "71000000-0000-4000-8000-000000000002"
)

func TestDisciplineWarningRetainsReasonWithoutChangingEnrollment(t *testing.T) {
	now := administrationTestTime()
	enrollment := activeDisciplineEnrollment(t, now)
	now = enrollment.UpdatedAt
	store := &disciplineStoreStub{enrollment: enrollment}
	service := newDisciplineTestService(t, store, now.Add(time.Minute))

	action, err := service.Issue(context.Background(), IssueDisciplinaryActionInput{
		ActorID: disciplineActorID, EnrollmentID: enrollment.ID,
		Type: DisciplinaryActionWarning, Reason: "Missed the required conduct review.",
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	if action.Status != DisciplinaryActionRecorded || action.Reason != "Missed the required conduct review." ||
		store.changedEnrollment != nil || store.enrollment.Status != EnrollmentStatusActive {
		t.Fatalf("warning = %+v, enrollment = %+v", action, store.enrollment)
	}
}

func TestDisciplineSuspensionResolutionPreservesPaymentLock(t *testing.T) {
	now := administrationTestTime()
	enrollment := activeDisciplineEnrollment(t, now)
	now = enrollment.UpdatedAt
	lockID := EnrollmentPaymentLockID("71000000-0000-4000-8000-000000000003")
	enrollment.PaymentLockID = &lockID
	store := &disciplineStoreStub{enrollment: enrollment}
	service := newDisciplineTestService(t, store, now.Add(time.Minute))

	action, err := service.Issue(context.Background(), IssueDisciplinaryActionInput{
		ActorID: disciplineActorID, EnrollmentID: enrollment.ID,
		Type: DisciplinaryActionSuspension, Reason: "Pending a conduct investigation.",
	})
	if err != nil || store.enrollment.Status != EnrollmentStatusSuspended || store.enrollment.CanAccess() {
		t.Fatalf("Issue() = %+v, %v; enrollment = %+v", action, err, store.enrollment)
	}
	service.clock = administrationClockStub{now: action.UpdatedAt.Add(time.Minute)}
	resolved, err := service.Resolve(context.Background(), ResolveDisciplinaryActionInput{
		ActorID: disciplineActorID, EnrollmentID: enrollment.ID, ActionID: action.ID,
		ExpectedUpdatedAt: action.UpdatedAt, ResolutionNote: "Investigation completed and access may resume.",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if resolved.Status != DisciplinaryActionResolved || store.enrollment.Status != EnrollmentStatusActive ||
		store.enrollment.PaymentLockID == nil || *store.enrollment.PaymentLockID != lockID || store.enrollment.CanAccess() {
		t.Fatalf("resolved = %+v, enrollment = %+v", resolved, store.enrollment)
	}
}

func TestDisciplineRejectsUnauthorizedAndStaleResolution(t *testing.T) {
	now := administrationTestTime()
	enrollment := activeDisciplineEnrollment(t, now)
	now = enrollment.UpdatedAt
	store := &disciplineStoreStub{enrollment: enrollment}
	service, err := NewDisciplineService(store, &administrationAuthorizerStub{}, &academyIDGeneratorStub{}, administrationClockStub{now: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Issue(context.Background(), IssueDisciplinaryActionInput{ActorID: disciplineActorID, EnrollmentID: enrollment.ID, Type: DisciplinaryActionProbation, Reason: "Academic engagement requires review."})
	if !errors.Is(err, ErrDisciplineForbidden) || store.createCalls != 0 {
		t.Fatalf("unauthorized Issue() error = %v, calls = %d", err, store.createCalls)
	}

	service = newDisciplineTestService(t, store, now.Add(time.Minute))
	action, err := service.Issue(context.Background(), IssueDisciplinaryActionInput{ActorID: disciplineActorID, EnrollmentID: enrollment.ID, Type: DisciplinaryActionProbation, Reason: "Academic engagement requires review."})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Resolve(context.Background(), ResolveDisciplinaryActionInput{ActorID: disciplineActorID, EnrollmentID: enrollment.ID, ActionID: action.ID, ExpectedUpdatedAt: action.UpdatedAt.Add(-time.Second), ResolutionNote: "Resolved."})
	if !errors.Is(err, ErrConcurrentDisciplineUpdate) || store.resolveCalls != 0 {
		t.Fatalf("stale Resolve() error = %v, calls = %d", err, store.resolveCalls)
	}
}

func TestDisqualificationIsExplicitAndReversibleWithoutBecomingCancellation(t *testing.T) {
	now := administrationTestTime()
	enrollment := activeDisciplineEnrollment(t, now)
	now = enrollment.UpdatedAt
	if err := enrollment.Disqualify("Serious code of conduct breach.", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if enrollment.Status != EnrollmentStatusDisqualified || enrollment.CancelledAt != nil || enrollment.CanAccess() {
		t.Fatalf("disqualified enrollment = %+v", enrollment)
	}
	if err := enrollment.Reinstate(now.Add(2 * time.Minute)); err != nil {
		t.Fatal(err)
	}
	if enrollment.Status != EnrollmentStatusActive || enrollment.DisqualifiedAt != nil || enrollment.DisqualificationReason != "" {
		t.Fatalf("reinstated enrollment = %+v", enrollment)
	}
}

func activeDisciplineEnrollment(t *testing.T, now time.Time) Enrollment {
	t.Helper()
	enrollment := newTestEnrollment(t)
	at := enrollment.UpdatedAt.Add(time.Minute)
	if now.After(at) {
		at = now
	}
	if err := enrollment.Activate(at); err != nil {
		t.Fatal(err)
	}
	return enrollment
}

func newDisciplineTestService(t *testing.T, store *disciplineStoreStub, now time.Time) *DisciplineService {
	t.Helper()
	service, err := NewDisciplineService(store, &administrationAuthorizerStub{decisions: map[string]bool{
		permissionDecisionKey(disciplineActorID, PermissionDisciplineManage): true,
	}}, &academyIDGeneratorStub{ids: []string{string(disciplineActionID)}}, administrationClockStub{now: now})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

type disciplineStoreStub struct {
	enrollment        Enrollment
	action            DisciplinaryAction
	changedEnrollment *Enrollment
	createCalls       int
	resolveCalls      int
}

func (stub *disciplineStoreStub) FindEnrollment(context.Context, EnrollmentID) (Enrollment, error) {
	return stub.enrollment, nil
}
func (stub *disciplineStoreStub) FindDisciplinaryAction(context.Context, DisciplinaryActionID) (DisciplinaryAction, error) {
	return stub.action, nil
}
func (stub *disciplineStoreStub) ListDisciplinaryActions(context.Context, EnrollmentID, int) ([]DisciplinaryAction, error) {
	return []DisciplinaryAction{stub.action}, nil
}
func (stub *disciplineStoreStub) CreateDisciplinaryAction(_ context.Context, action DisciplinaryAction, enrollment *Enrollment, _ time.Time) (DisciplinaryAction, error) {
	stub.createCalls++
	stub.action = action
	stub.changedEnrollment = enrollment
	if enrollment != nil {
		stub.enrollment = *enrollment
	}
	return action, nil
}
func (stub *disciplineStoreStub) ResolveDisciplinaryAction(_ context.Context, action DisciplinaryAction, enrollment *Enrollment, _, _ time.Time) (DisciplinaryAction, error) {
	stub.resolveCalls++
	stub.action = action
	stub.changedEnrollment = enrollment
	if enrollment != nil {
		stub.enrollment = *enrollment
	}
	return action, nil
}
