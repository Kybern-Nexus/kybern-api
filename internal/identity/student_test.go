package identity

import (
	"context"
	"errors"
	"testing"
	"time"
)

const (
	studentTestUserID       UserID = "91000000-0000-4000-8000-000000000001"
	studentTestRoleID       RoleID = "92000000-0000-4000-8000-000000000002"
	studentTestAssignmentID        = "93000000-0000-4000-8000-000000000003"
	studentTestCausationID         = "94000000-0000-4000-8000-000000000004"
)

func TestProvisionStudentCreatesCausallyLinkedRoleAssignment(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	user := activeStudentTestUser(t, now.Add(-time.Hour))
	role := Role{
		ID: studentTestRoleID, Key: StudentRoleKey, Name: "Academy student",
		Description: "Learns through the Academy.", System: true,
		CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour),
	}
	store := &studentProvisioningStoreStub{result: StudentProvisioning{
		User: user, Role: role,
		Assignment: RoleAssignment{
			ID: studentTestAssignmentID, UserID: user.ID, RoleID: role.ID, GrantedAt: now,
		},
		Created: true,
	}}
	service, err := NewStudentProvisioningService(
		store,
		&sequenceIDGenerator{ids: []string{studentTestAssignmentID}},
		&fixedAuthenticationClock{now: now},
	)
	if err != nil {
		t.Fatalf("NewStudentProvisioningService() error = %v", err)
	}

	provisioned, err := service.ProvisionStudent(context.Background(), ProvisionStudentInput{
		UserID: user.ID, CausationID: studentTestCausationID,
	})
	if err != nil || !provisioned.Created || provisioned.Assignment.RoleID != role.ID ||
		store.candidate.ID != studentTestAssignmentID || store.candidate.UserID != user.ID ||
		!store.candidate.GrantedAt.Equal(now) || store.causationID != studentTestCausationID {
		t.Fatalf("ProvisionStudent() = %+v, %v; store = %+v", provisioned, err, store)
	}
}

func TestProvisionStudentPreservesInactiveAndValidatesCausation(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	store := &studentProvisioningStoreStub{err: ErrStudentSubjectNotActive}
	service, err := NewStudentProvisioningService(
		store,
		&sequenceIDGenerator{ids: []string{studentTestAssignmentID}},
		&fixedAuthenticationClock{now: now},
	)
	if err != nil {
		t.Fatalf("NewStudentProvisioningService() error = %v", err)
	}
	_, err = service.ProvisionStudent(context.Background(), ProvisionStudentInput{
		UserID: studentTestUserID, CausationID: studentTestCausationID,
	})
	if !errors.Is(err, ErrStudentSubjectNotActive) {
		t.Fatalf("inactive ProvisionStudent() error = %v", err)
	}
	_, err = service.ProvisionStudent(context.Background(), ProvisionStudentInput{
		UserID: studentTestUserID, CausationID: "not-an-event-id",
	})
	if !errors.Is(err, ErrInvalidModel) || store.calls != 1 {
		t.Fatalf("invalid causation error/calls = %v/%d", err, store.calls)
	}
}

func activeStudentTestUser(t *testing.T, createdAt time.Time) User {
	t.Helper()
	user, err := NewUser(studentTestUserID, "student@example.com", createdAt)
	if err != nil {
		t.Fatalf("NewUser() error = %v", err)
	}
	activatedAt := createdAt.Add(time.Minute)
	user.Status = UserStatusActive
	user.StatusChangedAt = activatedAt
	user.UpdatedAt = activatedAt
	if err := user.Validate(); err != nil {
		t.Fatalf("active user validation = %v", err)
	}
	return user
}

type studentProvisioningStoreStub struct {
	result      StudentProvisioning
	err         error
	candidate   RoleAssignment
	causationID string
	calls       int
}

func (store *studentProvisioningStoreStub) ProvisionStudent(
	_ context.Context,
	candidate RoleAssignment,
	causationID string,
) (StudentProvisioning, error) {
	store.calls++
	store.candidate = candidate
	store.causationID = causationID
	return store.result, store.err
}
