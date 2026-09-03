package workforce

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type serviceStoreStub struct {
	createMember     func(context.Context, Member, UserID) (MemberMutationResult, error)
	member           func(context.Context, MemberID) (Member, error)
	currentMember    func(context.Context, UserID) (Member, error)
	listMembers      func(context.Context, MemberFilters) (MemberPage, error)
	transitionMember func(context.Context, MemberID, int64, MemberStatus, time.Time, UserID) (MemberTransitionResult, error)
	createMembership func(context.Context, ArmMembership, UserID) (ArmMembershipMutationResult, error)
	membership       func(context.Context, ArmMembershipID) (ArmMembership, error)
	listMemberships  func(context.Context, MemberID) ([]ArmMembership, error)
	endMembership    func(context.Context, ArmMembershipID, int64, time.Time, UserID) (ArmMembershipMutationResult, error)
}

func (stub serviceStoreStub) CreateMember(ctx context.Context, value Member, actorID UserID) (MemberMutationResult, error) {
	return stub.createMember(ctx, value, actorID)
}

func (stub serviceStoreStub) Member(ctx context.Context, id MemberID) (Member, error) {
	return stub.member(ctx, id)
}

func (stub serviceStoreStub) CurrentMemberByUser(ctx context.Context, id UserID) (Member, error) {
	return stub.currentMember(ctx, id)
}

func (stub serviceStoreStub) ListMembers(ctx context.Context, filters MemberFilters) (MemberPage, error) {
	return stub.listMembers(ctx, filters)
}

func (stub serviceStoreStub) TransitionMember(ctx context.Context, id MemberID, version int64, status MemberStatus, at time.Time, actorID UserID) (MemberTransitionResult, error) {
	return stub.transitionMember(ctx, id, version, status, at, actorID)
}

func (stub serviceStoreStub) CreateArmMembership(ctx context.Context, value ArmMembership, actorID UserID) (ArmMembershipMutationResult, error) {
	return stub.createMembership(ctx, value, actorID)
}

func (stub serviceStoreStub) ArmMembership(ctx context.Context, id ArmMembershipID) (ArmMembership, error) {
	return stub.membership(ctx, id)
}

func (stub serviceStoreStub) ListArmMemberships(ctx context.Context, id MemberID) ([]ArmMembership, error) {
	return stub.listMemberships(ctx, id)
}

func (stub serviceStoreStub) EndArmMembership(ctx context.Context, id ArmMembershipID, version int64, at time.Time, actorID UserID) (ArmMembershipMutationResult, error) {
	return stub.endMembership(ctx, id, version, at, actorID)
}

type fixedServiceIDs struct{ value string }

func (ids fixedServiceIDs) NewID() string { return ids.value }

type fixedServiceClock struct{ value time.Time }

func (clock fixedServiceClock) Now() time.Time { return clock.value }

func completeServiceStoreStub() serviceStoreStub {
	return serviceStoreStub{
		createMember: func(_ context.Context, value Member, _ UserID) (MemberMutationResult, error) {
			return MemberMutationResult{Member: value}, nil
		},
		member:        func(context.Context, MemberID) (Member, error) { return Member{}, ErrMemberNotFound },
		currentMember: func(context.Context, UserID) (Member, error) { return Member{}, ErrMemberNotFound },
		listMembers:   func(context.Context, MemberFilters) (MemberPage, error) { return MemberPage{}, nil },
		transitionMember: func(_ context.Context, _ MemberID, _ int64, status MemberStatus, _ time.Time, _ UserID) (MemberTransitionResult, error) {
			return MemberTransitionResult{StaffAccessRevocationDue: status == MemberStatusSuspended || status == MemberStatusEnded}, nil
		},
		createMembership: func(_ context.Context, value ArmMembership, _ UserID) (ArmMembershipMutationResult, error) {
			return ArmMembershipMutationResult{Membership: value}, nil
		},
		membership: func(context.Context, ArmMembershipID) (ArmMembership, error) {
			return ArmMembership{}, ErrArmMembershipNotFound
		},
		listMemberships: func(context.Context, MemberID) ([]ArmMembership, error) { return []ArmMembership{}, nil },
		endMembership: func(context.Context, ArmMembershipID, int64, time.Time, UserID) (ArmMembershipMutationResult, error) {
			return ArmMembershipMutationResult{}, nil
		},
	}
}

func TestServiceOnboardsPendingMember(t *testing.T) {
	now := time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)
	stub := completeServiceStoreStub()
	var received Member
	stub.createMember = func(_ context.Context, value Member, actorID UserID) (MemberMutationResult, error) {
		if actorID != testUserID {
			t.Fatalf("actor ID = %q", actorID)
		}
		received = value
		return MemberMutationResult{Member: value}, nil
	}
	service, err := NewService(stub, fixedServiceIDs{string(testMemberID)}, fixedServiceClock{now})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Onboard(context.Background(), OnboardMemberInput{
		UserID: testUserID, Relationship: RelationshipEmployee, ActorID: testUserID,
	})
	if err != nil {
		t.Fatalf("onboard member: %v", err)
	}
	if received.Status != MemberStatusPending || received.Version != 1 ||
		received.ID != testMemberID || result.Member.ID != testMemberID {
		t.Fatalf("onboarded member = %+v", received)
	}
}

func TestServiceLifecycleExposesRevocationBoundary(t *testing.T) {
	now := time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)
	stub := completeServiceStoreStub()
	var statuses []MemberStatus
	stub.transitionMember = func(_ context.Context, id MemberID, version int64, status MemberStatus, at time.Time, actorID UserID) (MemberTransitionResult, error) {
		statuses = append(statuses, status)
		if id != testMemberID || version != 4 || !at.Equal(now) || actorID != testUserID {
			t.Fatalf("transition arguments = %q/%d/%s", id, version, at)
		}
		return MemberTransitionResult{StaffAccessRevocationDue: status == MemberStatusSuspended || status == MemberStatusEnded}, nil
	}
	service, err := NewService(stub, fixedServiceIDs{string(testMembershipID)}, fixedServiceClock{now})
	if err != nil {
		t.Fatal(err)
	}
	input := ChangeMemberStatusInput{MemberID: testMemberID, ExpectedVersion: 4, ActorID: testUserID}
	if result, err := service.Suspend(context.Background(), input); err != nil || !result.StaffAccessRevocationDue {
		t.Fatalf("suspend result/error = %+v/%v", result, err)
	}
	if result, err := service.Reactivate(context.Background(), input); err != nil || result.StaffAccessRevocationDue {
		t.Fatalf("reactivate result/error = %+v/%v", result, err)
	}
	if result, err := service.Offboard(context.Background(), input); err != nil || !result.StaffAccessRevocationDue {
		t.Fatalf("offboard result/error = %+v/%v", result, err)
	}
	want := []MemberStatus{MemberStatusSuspended, MemberStatusActive, MemberStatusEnded}
	for index := range want {
		if statuses[index] != want[index] {
			t.Fatalf("transition statuses = %v, want %v", statuses, want)
		}
	}
}

func TestServiceRejectsInvalidLifecycleInputs(t *testing.T) {
	service, err := NewService(
		completeServiceStoreStub(),
		fixedServiceIDs{string(testMembershipID)},
		fixedServiceClock{time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Suspend(context.Background(), ChangeMemberStatusInput{
		MemberID: testMemberID, ExpectedVersion: 0,
	}); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("invalid version error = %v", err)
	}
	if _, err := service.AssignArm(context.Background(), AssignArmInput{
		MemberID: testMemberID, Arm: "sales", StartsAt: time.Now(),
	}); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("invalid arm error = %v", err)
	}
	if _, err := service.EndArm(context.Background(), EndArmInput{
		MembershipID: "not-a-uuid", ExpectedVersion: 1,
	}); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("invalid membership error = %v", err)
	}
}

func TestServiceRequiresStableActorIdentifiersForEveryMutation(t *testing.T) {
	service, err := NewService(
		completeServiceStoreStub(),
		fixedServiceIDs{string(testMembershipID)},
		fixedServiceClock{time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)},
	)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		run  func() error
	}{
		{name: "onboard", run: func() error {
			_, err := service.Onboard(context.Background(), OnboardMemberInput{
				UserID: testUserID, Relationship: RelationshipEmployee,
			})
			return err
		}},
		{name: "transition", run: func() error {
			_, err := service.Suspend(context.Background(), ChangeMemberStatusInput{
				MemberID: testMemberID, ExpectedVersion: 1,
			})
			return err
		}},
		{name: "assign arm", run: func() error {
			_, err := service.AssignArm(context.Background(), AssignArmInput{
				MemberID: testMemberID, Arm: BusinessArmAcademy, StartsAt: time.Now(),
			})
			return err
		}},
		{name: "end arm", run: func() error {
			_, err := service.EndArm(context.Background(), EndArmInput{
				MembershipID: testMembershipID, ExpectedVersion: 1,
			})
			return err
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.run(); !errors.Is(err, ErrInvalidModel) || !strings.Contains(err.Error(), "actor_id") {
				t.Fatalf("missing actor error = %v", err)
			}
		})
	}
}

func TestServiceSanitizesUnexpectedStoreErrors(t *testing.T) {
	stub := completeServiceStoreStub()
	stub.createMember = func(context.Context, Member, UserID) (MemberMutationResult, error) {
		return MemberMutationResult{}, errors.New("postgres password=secret host=private")
	}
	service, err := NewService(
		stub,
		fixedServiceIDs{string(testMemberID)},
		fixedServiceClock{time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Onboard(context.Background(), OnboardMemberInput{
		UserID: testUserID, Relationship: RelationshipContractor, ActorID: testUserID,
	})
	if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("sanitized error = %v", err)
	}
}

func TestNewServiceRequiresDependencies(t *testing.T) {
	if _, err := NewService(nil, fixedServiceIDs{string(testMemberID)}, fixedServiceClock{time.Now()}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("nil store error = %v", err)
	}
}
