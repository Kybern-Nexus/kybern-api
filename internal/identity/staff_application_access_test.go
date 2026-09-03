package identity

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

const (
	staffAccessActorID      UserID                        = "a1000000-0000-4000-8000-000000000001"
	staffAccessUserID       UserID                        = "a1000000-0000-4000-8000-000000000002"
	staffAccessGrantID      StaffApplicationAccessGrantID = "a1000000-0000-4000-8000-000000000003"
	staffAccessAssignmentID RoleAssignmentID              = "a1000000-0000-4000-8000-000000000004"
)

func TestStaffApplicationAccessGrantRequiresPermissionAndBuildsGrant(t *testing.T) {
	now := testTime().Add(6 * time.Hour)
	store := &staffApplicationAccessStoreStub{}
	authorizer := &invitationAuthorizerStub{allowed: true}
	service, err := NewStaffApplicationAccessService(
		store, authorizer,
		&sequenceIDGenerator{ids: []string{string(staffAccessGrantID), string(staffAccessAssignmentID)}},
		&fixedAuthenticationClock{now: now},
	)
	if err != nil {
		t.Fatal(err)
	}

	result, err := service.Grant(context.Background(), GrantStaffApplicationAccessInput{
		ActorID: staffAccessActorID, UserID: staffAccessUserID,
		RoleKey: "ops.console.operator", PermissionKey: "ops.console.access",
	})
	if err != nil {
		t.Fatalf("Grant() error = %v", err)
	}
	if authorizer.permission != PermissionManageStaffApplicationAccess ||
		authorizer.userID != staffAccessActorID {
		t.Fatalf("authorization input = %q/%q", authorizer.userID, authorizer.permission)
	}
	if result.Grant.ID != staffAccessGrantID || store.grant.UserID != staffAccessUserID ||
		store.grant.GrantedBy != staffAccessActorID || store.grant.Status != StaffApplicationAccessActive ||
		store.grant.Version != 1 || !store.grant.GrantedAt.Equal(now) ||
		store.assignment.ID != staffAccessAssignmentID || store.assignment.GrantedBy == nil ||
		*store.assignment.GrantedBy != staffAccessActorID ||
		store.roleKey != "ops.console.operator" || store.permissionKey != "ops.console.access" {
		t.Fatalf("grant/store state = %+v / %+v", result, store)
	}
}

func TestStaffApplicationAccessRejectsUnauthorizedActorBeforeStore(t *testing.T) {
	store := &staffApplicationAccessStoreStub{}
	service, err := NewStaffApplicationAccessService(
		store, &invitationAuthorizerStub{},
		&sequenceIDGenerator{ids: []string{string(staffAccessGrantID), string(staffAccessAssignmentID)}},
		&fixedAuthenticationClock{now: testTime()},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Grant(context.Background(), GrantStaffApplicationAccessInput{
		ActorID: staffAccessActorID, UserID: staffAccessUserID,
		RoleKey: "ops.console.operator", PermissionKey: "ops.console.access",
	})
	if !errors.Is(err, ErrStaffAccessForbidden) || store.grantCalls != 0 {
		t.Fatalf("unauthorized Grant() error/calls = %v/%d", err, store.grantCalls)
	}
}

func TestStaffApplicationAccessRevocationPreservesTypedErrorsAndSanitizesFailures(t *testing.T) {
	now := testTime().Add(6 * time.Hour)
	store := &staffApplicationAccessStoreStub{revokeErr: ErrStaffAccessConcurrent}
	service, err := NewStaffApplicationAccessService(
		store, &invitationAuthorizerStub{allowed: true},
		&sequenceIDGenerator{ids: []string{string(staffAccessGrantID), string(staffAccessAssignmentID)}},
		&fixedAuthenticationClock{now: now},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Revoke(context.Background(), RevokeStaffApplicationAccessInput{
		ActorID: staffAccessActorID, GrantID: staffAccessGrantID, ExpectedVersion: 2,
	})
	if !errors.Is(err, ErrStaffAccessConcurrent) || store.revokeVersion != 2 ||
		store.revokeActor != staffAccessActorID || !store.revokeAt.Equal(now) {
		t.Fatalf("typed Revoke() error/store = %v/%+v", err, store)
	}

	store.revokeErr = errors.New("postgres password=secret host=private")
	_, err = service.Revoke(context.Background(), RevokeStaffApplicationAccessInput{
		ActorID: staffAccessActorID, GrantID: staffAccessGrantID, ExpectedVersion: 2,
	})
	if !errors.Is(err, ErrStaffAccessUnavailable) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("sanitized Revoke() error = %v", err)
	}
}

func TestStaffApplicationAccessRevokeAllUsesOnlySubjectAndActorIdentifiers(t *testing.T) {
	now := testTime().Add(6 * time.Hour)
	store := &staffApplicationAccessStoreStub{all: []StaffApplicationAccessGrant{{ID: staffAccessGrantID}}}
	service, err := NewStaffApplicationAccessService(
		store, &invitationAuthorizerStub{allowed: true},
		&sequenceIDGenerator{ids: []string{string(staffAccessGrantID), string(staffAccessAssignmentID)}},
		&fixedAuthenticationClock{now: now},
	)
	if err != nil {
		t.Fatal(err)
	}
	grants, err := service.RevokeAll(context.Background(), RevokeAllStaffApplicationAccessInput{
		ActorID: staffAccessActorID, UserID: staffAccessUserID,
	})
	if err != nil || len(grants) != 1 || store.allUser != staffAccessUserID ||
		store.allActor != staffAccessActorID || !store.allAt.Equal(now) {
		t.Fatalf("RevokeAll() grants/error/store = %+v/%v/%+v", grants, err, store)
	}
}

type staffApplicationAccessStoreStub struct {
	grant         StaffApplicationAccessGrant
	assignment    RoleAssignment
	roleKey       string
	permissionKey string
	grantResult   StaffApplicationAccessResult
	grantErr      error
	grantCalls    int
	revokeID      StaffApplicationAccessGrantID
	revokeVersion int64
	revokeActor   UserID
	revokeAt      time.Time
	revokeResult  StaffApplicationAccessResult
	revokeErr     error
	allUser       UserID
	allActor      UserID
	allAt         time.Time
	all           []StaffApplicationAccessGrant
	allErr        error
	listPage      StaffApplicationAccessPage
	listErr       error
}

func (store *staffApplicationAccessStoreStub) GrantStaffApplicationAccess(
	_ context.Context,
	grant StaffApplicationAccessGrant,
	assignment RoleAssignment,
	roleKey string,
	permissionKey string,
) (StaffApplicationAccessResult, error) {
	store.grantCalls++
	store.grant = grant
	store.assignment = assignment
	store.roleKey = roleKey
	store.permissionKey = permissionKey
	if store.grantErr != nil {
		return StaffApplicationAccessResult{}, store.grantErr
	}
	if store.grantResult.Grant.ID == "" {
		store.grantResult.Grant = grant
	}
	return store.grantResult, nil
}

func (store *staffApplicationAccessStoreStub) RevokeStaffApplicationAccess(
	_ context.Context,
	id StaffApplicationAccessGrantID,
	version int64,
	actor UserID,
	at time.Time,
) (StaffApplicationAccessResult, error) {
	store.revokeID = id
	store.revokeVersion = version
	store.revokeActor = actor
	store.revokeAt = at
	return store.revokeResult, store.revokeErr
}

func (store *staffApplicationAccessStoreStub) RevokeAllStaffApplicationAccess(
	_ context.Context,
	user UserID,
	actor UserID,
	at time.Time,
) ([]StaffApplicationAccessGrant, error) {
	store.allUser = user
	store.allActor = actor
	store.allAt = at
	return store.all, store.allErr
}

func (store *staffApplicationAccessStoreStub) ListStaffApplicationAccess(
	context.Context,
	UserID,
	*StaffApplicationAccessStatus,
	int,
	int,
) (StaffApplicationAccessPage, error) {
	return store.listPage, store.listErr
}
