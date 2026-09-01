package consulting

import (
	"context"
	"errors"
	"testing"
	"time"
)

const (
	testConsultingActor    UserID = "65000000-0000-4000-8000-000000000101"
	testConsultingAssignee UserID = "65000000-0000-4000-8000-000000000102"
	testConsultingLeadID   LeadID = "65000000-0000-4000-8000-000000000103"
)

func TestAdministrationServiceRequiresPermissionBeforePrivateReads(t *testing.T) {
	store := &administrationStoreStub{}
	service := newAdministrationService(t, store, &consultingAuthorizerStub{})
	if _, err := service.List(context.Background(), testConsultingActor, LeadFilters{Limit: 20}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("List() error = %v, want ErrForbidden", err)
	}
	if store.calls != 0 {
		t.Fatalf("store calls = %d, want 0", store.calls)
	}
}

func TestAdministrationServiceValidatesFilters(t *testing.T) {
	service := newAdministrationService(t, &administrationStoreStub{}, &consultingAuthorizerStub{allowed: true})
	invalidStatus := LeadStatus("unknown")
	if _, err := service.List(context.Background(), testConsultingActor, LeadFilters{Status: &invalidStatus, Limit: 20}); !errors.Is(err, ErrInvalidLead) {
		t.Fatalf("invalid status error = %v", err)
	}
	invalidAssignee := UserID("not-a-uuid")
	if _, err := service.List(context.Background(), testConsultingActor, LeadFilters{AssignedTo: &invalidAssignee, Limit: 20}); !errors.Is(err, ErrInvalidLead) {
		t.Fatalf("invalid assignee error = %v", err)
	}
	if _, err := service.List(context.Background(), testConsultingActor, LeadFilters{Limit: 101}); !errors.Is(err, ErrInvalidLead) {
		t.Fatalf("invalid pagination error = %v", err)
	}
}

func TestAdministrationServiceAssignmentChecksTargetPermissionAndNormalizesReason(t *testing.T) {
	store := &administrationStoreStub{}
	authorizer := &consultingAuthorizerStub{allowed: true, targetAllowed: true}
	service := newAdministrationService(t, store, authorizer)
	lead, err := service.Assign(context.Background(), AssignLeadInput{
		ActorID: testConsultingActor, LeadID: testConsultingLeadID, AssignedTo: userPointer(testConsultingAssignee),
		Reason: "  Primary owner for discovery.  ", ExpectedVersion: 1,
	})
	if err != nil {
		t.Fatalf("Assign() error = %v", err)
	}
	if lead.AssignedTo == nil || *lead.AssignedTo != testConsultingAssignee || store.assignment.Reason != "Primary owner for discovery." {
		t.Fatalf("assignment result/history = %+v/%+v", lead, store.assignment)
	}
	if authorizer.calls != 2 || authorizer.lastUser != testConsultingAssignee {
		t.Fatalf("authorization calls/target = %d/%s", authorizer.calls, authorizer.lastUser)
	}

	authorizer.targetAllowed = false
	if _, err := service.Assign(context.Background(), AssignLeadInput{
		ActorID: testConsultingActor, LeadID: testConsultingLeadID, AssignedTo: userPointer(testConsultingAssignee),
		Reason: "Reassign.", ExpectedVersion: 2,
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unauthorized target error = %v", err)
	}
}

func TestAdministrationServiceEnforcesLifecycleAndOptimisticVersion(t *testing.T) {
	store := &administrationStoreStub{detail: LeadDetail{Lead: Lead{ID: testConsultingLeadID, Status: LeadStatusNew, Version: 2}}}
	service := newAdministrationService(t, store, &consultingAuthorizerStub{allowed: true})
	lead, err := service.ChangeStatus(context.Background(), ChangeLeadStatusInput{
		ActorID: testConsultingActor, LeadID: testConsultingLeadID, Status: LeadStatusContacted,
		Reason: "Initial discovery call completed.", ExpectedVersion: 2,
	})
	if err != nil {
		t.Fatalf("ChangeStatus() error = %v", err)
	}
	if lead.Status != LeadStatusContacted || store.status.From != LeadStatusNew || store.status.To != LeadStatusContacted {
		t.Fatalf("status result/history = %+v/%+v", lead, store.status)
	}
	if _, err := service.ChangeStatus(context.Background(), ChangeLeadStatusInput{
		ActorID: testConsultingActor, LeadID: testConsultingLeadID, Status: LeadStatusWon,
		Reason: "Skip stages.", ExpectedVersion: 2,
	}); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("invalid transition error = %v", err)
	}
	if _, err := service.ChangeStatus(context.Background(), ChangeLeadStatusInput{
		ActorID: testConsultingActor, LeadID: testConsultingLeadID, Status: LeadStatusContacted,
		Reason: "Stale.", ExpectedVersion: 1,
	}); !errors.Is(err, ErrConcurrentUpdate) {
		t.Fatalf("stale transition error = %v", err)
	}
}

func TestAdministrationServiceAppendsBoundedNotes(t *testing.T) {
	store := &administrationStoreStub{}
	service := newAdministrationService(t, store, &consultingAuthorizerStub{allowed: true})
	note, err := service.AddNote(context.Background(), AddLeadNoteInput{
		ActorID: testConsultingActor, LeadID: testConsultingLeadID, Body: "  Customer prefers an afternoon discovery call.  ",
	})
	if err != nil {
		t.Fatalf("AddNote() error = %v", err)
	}
	if note.Body != "Customer prefers an afternoon discovery call." || note.AuthorID != testConsultingActor {
		t.Fatalf("note = %+v", note)
	}
	if _, err := service.AddNote(context.Background(), AddLeadNoteInput{
		ActorID: testConsultingActor, LeadID: testConsultingLeadID, Body: " ",
	}); !errors.Is(err, ErrInvalidLead) {
		t.Fatalf("empty note error = %v", err)
	}
}

func TestLeadLifecycleTransitionMatrix(t *testing.T) {
	allowed := map[[2]LeadStatus]bool{
		{LeadStatusNew, LeadStatusContacted}:          true,
		{LeadStatusNew, LeadStatusLost}:               true,
		{LeadStatusNew, LeadStatusSpam}:               true,
		{LeadStatusContacted, LeadStatusQualified}:    true,
		{LeadStatusContacted, LeadStatusLost}:         true,
		{LeadStatusContacted, LeadStatusSpam}:         true,
		{LeadStatusQualified, LeadStatusProposalSent}: true,
		{LeadStatusQualified, LeadStatusWon}:          true,
		{LeadStatusQualified, LeadStatusLost}:         true,
		{LeadStatusQualified, LeadStatusSpam}:         true,
		{LeadStatusProposalSent, LeadStatusWon}:       true,
		{LeadStatusProposalSent, LeadStatusLost}:      true,
		{LeadStatusLost, LeadStatusContacted}:         true,
		{LeadStatusSpam, LeadStatusNew}:               true,
	}
	statuses := []LeadStatus{LeadStatusNew, LeadStatusContacted, LeadStatusQualified, LeadStatusProposalSent, LeadStatusWon, LeadStatusLost, LeadStatusSpam}
	for _, from := range statuses {
		for _, to := range statuses {
			if got, want := leadTransitionAllowed(from, to), allowed[[2]LeadStatus{from, to}]; got != want {
				t.Errorf("transition %s -> %s = %t, want %t", from, to, got, want)
			}
		}
	}
	if !LeadStatusWon.Terminal() || !LeadStatusLost.Terminal() || !LeadStatusSpam.Terminal() || LeadStatusContacted.Terminal() {
		t.Fatal("terminal disposition classification is incorrect")
	}
}

type consultingAuthorizerStub struct {
	allowed       bool
	targetAllowed bool
	calls         int
	lastUser      UserID
}

func (stub *consultingAuthorizerStub) HasPermission(_ context.Context, user UserID, _ string) (bool, error) {
	stub.calls++
	stub.lastUser = user
	if user == testConsultingAssignee {
		return stub.targetAllowed, nil
	}
	return stub.allowed, nil
}

type administrationStoreStub struct {
	calls      int
	detail     LeadDetail
	assignment LeadAssignmentHistory
	status     LeadStatusHistory
}

func (stub *administrationStoreStub) ListLeads(context.Context, LeadFilters) (LeadPage, error) {
	stub.calls++
	return LeadPage{}, nil
}

func (stub *administrationStoreStub) LeadDetail(context.Context, LeadID) (LeadDetail, error) {
	stub.calls++
	return stub.detail, nil
}

func (stub *administrationStoreStub) Lead(context.Context, LeadID) (Lead, error) {
	stub.calls++
	return stub.detail.Lead, nil
}

func (stub *administrationStoreStub) AssignLead(_ context.Context, value LeadAssignmentHistory, expected int64) (Lead, error) {
	stub.calls++
	stub.assignment = value
	return Lead{ID: value.LeadID, AssignedTo: value.To, Version: expected + 1}, nil
}

func (stub *administrationStoreStub) ChangeLeadStatus(_ context.Context, value LeadStatusHistory, expected int64) (Lead, error) {
	stub.calls++
	stub.status = value
	return Lead{ID: value.LeadID, Status: value.To, Version: expected + 1}, nil
}

func (stub *administrationStoreStub) AddLeadNote(_ context.Context, value LeadNote) (LeadNote, error) {
	stub.calls++
	return value, nil
}

func newAdministrationService(t *testing.T, store AdministrationStore, authorizer Authorizer) *AdministrationService {
	t.Helper()
	service, err := NewAdministrationService(store, authorizer,
		fixedLeadIDs{"65000000-0000-4000-8000-000000000104"},
		fixedLeadClock{time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func userPointer(value UserID) *UserID { return &value }
