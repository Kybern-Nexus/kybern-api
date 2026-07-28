package identity

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAuthorizationServiceUsesServerClock(t *testing.T) {
	now := testTime().Add(37 * time.Minute)
	store := &permissionStoreStub{allowed: true}
	service, err := NewAuthorizationService(store, authorizationClockStub{now: now})
	if err != nil {
		t.Fatalf("NewAuthorizationService() error = %v", err)
	}
	allowed, err := service.HasPermission(
		context.Background(), testUserID, "academy.course.manage",
	)
	if err != nil || !allowed {
		t.Fatalf("HasPermission() = %t, %v", allowed, err)
	}
	if !store.at.Equal(now) || store.userID != testUserID ||
		store.permissionKey != "academy.course.manage" {
		t.Errorf("permission evaluation input = %+v", store)
	}
}

func TestAuthorizationServiceFailsClosed(t *testing.T) {
	service, err := NewAuthorizationService(
		&permissionStoreStub{err: ErrPermissionNotFound},
		authorizationClockStub{now: testTime()},
	)
	if err != nil {
		t.Fatalf("NewAuthorizationService() error = %v", err)
	}
	allowed, err := service.HasPermission(
		context.Background(), testUserID, "academy.course.delete",
	)
	if allowed || !errors.Is(err, ErrPermissionNotFound) {
		t.Errorf("HasPermission() = %t, %v", allowed, err)
	}

	service.store = &permissionStoreStub{err: ErrRepositoryFailure}
	allowed, err = service.HasPermission(
		context.Background(), testUserID, "academy.course.manage",
	)
	if allowed || !errors.Is(err, ErrAuthorizationUnavailable) ||
		!errors.Is(err, ErrRepositoryFailure) {
		t.Errorf("repository failure result = %t, %v", allowed, err)
	}

	_, err = NewAuthorizationService(nil, authorizationClockStub{now: testTime()})
	if !errors.Is(err, ErrAuthorizationUnavailable) {
		t.Errorf("nil store constructor error = %v", err)
	}
	var nilService *AuthorizationService
	_, err = nilService.HasPermission(
		context.Background(), testUserID, "academy.course.manage",
	)
	if !errors.Is(err, ErrAuthorizationUnavailable) {
		t.Errorf("nil service error = %v", err)
	}
}

type authorizationClockStub struct {
	now time.Time
}

func (clock authorizationClockStub) Now() time.Time { return clock.now }

type permissionStoreStub struct {
	allowed       bool
	err           error
	userID        UserID
	permissionKey string
	at            time.Time
}

func (store *permissionStoreStub) HasPermissionAt(
	_ context.Context,
	userID UserID,
	permissionKey string,
	at time.Time,
) (bool, error) {
	store.userID = userID
	store.permissionKey = permissionKey
	store.at = at
	return store.allowed, store.err
}
