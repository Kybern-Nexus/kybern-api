package workforce_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

const (
	postgresWorkforceUserID  workforce.UserID   = "71000000-0000-4000-8000-000000000001"
	postgresConcurrentUserID workforce.UserID   = "71000000-0000-4000-8000-000000000002"
	postgresMissingMemberID  workforce.MemberID = "72000000-0000-4000-8000-000000000099"
)

type integrationIDs struct{ mu sync.Mutex }

func (ids *integrationIDs) NewID() string {
	ids.mu.Lock()
	defer ids.mu.Unlock()
	return uuid.NewString()
}

type integrationClock struct {
	mu    sync.Mutex
	value time.Time
}

func (clock *integrationClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	clock.value = clock.value.Add(time.Minute)
	return clock.value
}

func TestWorkforceLifecycleAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	store := workforce.NewPostgreSQLStore(pool)
	base := time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)
	service, err := workforce.NewService(store, &integrationIDs{}, &integrationClock{value: base})
	if err != nil {
		t.Fatal(err)
	}

	member := assertPostgreSQLOnboardingReplay(t, ctx, service)
	member = assertPostgreSQLActivationAndArms(t, ctx, service, member, base)
	assertPostgreSQLSuspensionReactivationAndOffboarding(t, ctx, service, member)
	assertPostgreSQLConcurrentLifecycle(t, ctx, service, store, base)
	assertPostgreSQLMemberListing(t, ctx, service)

	if _, err := store.Member(ctx, postgresMissingMemberID); !errors.Is(err, workforce.ErrMemberNotFound) {
		t.Fatalf("missing member error = %v", err)
	}
}

func assertPostgreSQLMemberListing(t *testing.T, ctx context.Context, service *workforce.Service) {
	t.Helper()
	page, err := service.ListMembers(ctx, workforce.MemberFilters{Limit: 1, Offset: 0})
	if err != nil || page.Total != 2 || len(page.Items) != 1 || page.Limit != 1 {
		t.Fatalf("bounded member page/error = %+v/%v", page, err)
	}
	relationship := workforce.RelationshipContractor
	page, err = service.ListMembers(ctx, workforce.MemberFilters{
		Relationship: &relationship, Limit: 20, Offset: 0,
	})
	if err != nil || page.Total != 1 || len(page.Items) != 1 ||
		page.Items[0].UserID != postgresConcurrentUserID {
		t.Fatalf("filtered member page/error = %+v/%v", page, err)
	}
}

func assertPostgreSQLOnboardingReplay(
	t *testing.T,
	ctx context.Context,
	service *workforce.Service,
) workforce.Member {
	t.Helper()
	created, err := service.Onboard(ctx, workforce.OnboardMemberInput{
		UserID: postgresWorkforceUserID, Relationship: workforce.RelationshipEmployee,
	})
	if err != nil {
		t.Fatalf("onboard Workforce member: %v", err)
	}
	if created.Replayed || created.Member.Status != workforce.MemberStatusPending {
		t.Fatalf("created member = %+v", created)
	}

	replayed, err := service.Onboard(ctx, workforce.OnboardMemberInput{
		UserID: postgresWorkforceUserID, Relationship: workforce.RelationshipEmployee,
	})
	if err != nil {
		t.Fatalf("replay Workforce onboarding: %v", err)
	}
	if !replayed.Replayed || replayed.Member.ID != created.Member.ID {
		t.Fatalf("replayed member = %+v, want %s", replayed, created.Member.ID)
	}

	if _, err := service.Onboard(ctx, workforce.OnboardMemberInput{
		UserID: postgresWorkforceUserID, Relationship: workforce.RelationshipContractor,
	}); !errors.Is(err, workforce.ErrConflict) {
		t.Fatalf("conflicting Workforce onboarding error = %v", err)
	}
	current, err := service.CurrentMemberByUser(ctx, postgresWorkforceUserID)
	if err != nil || current.ID != created.Member.ID {
		t.Fatalf("current member/error = %+v/%v", current, err)
	}
	loaded, err := service.Member(ctx, current.ID)
	if err != nil || loaded.ID != current.ID {
		t.Fatalf("loaded member/error = %+v/%v", loaded, err)
	}
	return current
}

func assertPostgreSQLActivationAndArms(
	t *testing.T,
	ctx context.Context,
	service *workforce.Service,
	member workforce.Member,
	base time.Time,
) workforce.Member {
	t.Helper()
	activated, err := service.Activate(ctx, workforce.ChangeMemberStatusInput{
		MemberID: member.ID, ExpectedVersion: member.Version,
	})
	if err != nil {
		t.Fatalf("activate Workforce member: %v", err)
	}
	if activated.Replayed || !activated.Member.EligibleForStaffAccess() {
		t.Fatalf("activated member = %+v", activated)
	}
	member = activated.Member

	startsAt := base.Add(24 * time.Hour)
	endsAt := startsAt.Add(30 * 24 * time.Hour)
	academy, err := service.AssignArm(ctx, workforce.AssignArmInput{
		MemberID: member.ID, Arm: workforce.BusinessArmAcademy,
		StartsAt: startsAt, ScheduledEndsAt: &endsAt,
	})
	if err != nil {
		t.Fatalf("assign Academy membership: %v", err)
	}
	replayed, err := service.AssignArm(ctx, workforce.AssignArmInput{
		MemberID: member.ID, Arm: workforce.BusinessArmAcademy,
		StartsAt: startsAt, ScheduledEndsAt: &endsAt,
	})
	if err != nil || !replayed.Replayed || replayed.Membership.ID != academy.Membership.ID {
		t.Fatalf("replay Academy membership/error = %+v/%v", replayed, err)
	}
	if _, err := service.AssignArm(ctx, workforce.AssignArmInput{
		MemberID: member.ID, Arm: workforce.BusinessArmAcademy,
		StartsAt: startsAt.Add(time.Hour), ScheduledEndsAt: &endsAt,
	}); !errors.Is(err, workforce.ErrConflict) {
		t.Fatalf("overlapping arm assignment error = %v", err)
	}
	if _, err := service.AssignArm(ctx, workforce.AssignArmInput{
		MemberID: member.ID, Arm: workforce.BusinessArmConsulting,
		StartsAt: startsAt, ScheduledEndsAt: &endsAt,
	}); err != nil {
		t.Fatalf("assign concurrent Consulting membership: %v", err)
	}
	staffing, err := service.AssignArm(ctx, workforce.AssignArmInput{
		MemberID: member.ID, Arm: workforce.BusinessArmStaffing,
		StartsAt: startsAt, ScheduledEndsAt: &endsAt,
	})
	if err != nil {
		t.Fatalf("assign Staffing membership: %v", err)
	}
	ended, err := service.EndArm(ctx, workforce.EndArmInput{
		MembershipID: staffing.Membership.ID, ExpectedVersion: staffing.Membership.Version,
	})
	if err != nil || ended.Membership.Status != workforce.ArmMembershipStatusEnded {
		t.Fatalf("end Staffing membership/error = %+v/%v", ended, err)
	}
	endReplay, err := service.EndArm(ctx, workforce.EndArmInput{
		MembershipID: staffing.Membership.ID, ExpectedVersion: staffing.Membership.Version,
	})
	if err != nil || !endReplay.Replayed {
		t.Fatalf("replay Staffing membership end/error = %+v/%v", endReplay, err)
	}
	memberships, err := service.ListArmMemberships(ctx, member.ID)
	if err != nil || len(memberships) != 3 {
		t.Fatalf("arm memberships/error = %+v/%v", memberships, err)
	}
	return member
}

func assertPostgreSQLSuspensionReactivationAndOffboarding(
	t *testing.T,
	ctx context.Context,
	service *workforce.Service,
	member workforce.Member,
) {
	t.Helper()
	suspended, err := service.Suspend(ctx, workforce.ChangeMemberStatusInput{
		MemberID: member.ID, ExpectedVersion: member.Version,
	})
	if err != nil || !suspended.StaffAccessRevocationDue || suspended.Member.EligibleForStaffAccess() {
		t.Fatalf("suspended member/error = %+v/%v", suspended, err)
	}
	replay, err := service.Suspend(ctx, workforce.ChangeMemberStatusInput{
		MemberID: member.ID, ExpectedVersion: member.Version,
	})
	if err != nil || !replay.Replayed || !replay.StaffAccessRevocationDue {
		t.Fatalf("replayed suspension/error = %+v/%v", replay, err)
	}
	reactivated, err := service.Reactivate(ctx, workforce.ChangeMemberStatusInput{
		MemberID: member.ID, ExpectedVersion: suspended.Member.Version,
	})
	if err != nil || !reactivated.Member.EligibleForStaffAccess() {
		t.Fatalf("reactivated member/error = %+v/%v", reactivated, err)
	}
	offboarded, err := service.Offboard(ctx, workforce.ChangeMemberStatusInput{
		MemberID: member.ID, ExpectedVersion: reactivated.Member.Version,
	})
	if err != nil || !offboarded.StaffAccessRevocationDue || len(offboarded.EndedArmMemberships) != 2 {
		t.Fatalf("offboarded member/error = %+v/%v", offboarded, err)
	}
	for _, membership := range offboarded.EndedArmMemberships {
		if membership.Status != workforce.ArmMembershipStatusEnded {
			t.Fatalf("offboarding left active membership: %+v", membership)
		}
	}
	replayed, err := service.Offboard(ctx, workforce.ChangeMemberStatusInput{
		MemberID: member.ID, ExpectedVersion: reactivated.Member.Version,
	})
	if err != nil || !replayed.Replayed || !replayed.StaffAccessRevocationDue {
		t.Fatalf("replayed offboarding/error = %+v/%v", replayed, err)
	}
	if _, err := service.Offboard(ctx, workforce.ChangeMemberStatusInput{
		MemberID: member.ID, ExpectedVersion: member.Version,
	}); !errors.Is(err, workforce.ErrConcurrentUpdate) {
		t.Fatalf("stale offboarding replay error = %v", err)
	}
	if _, err := service.AssignArm(ctx, workforce.AssignArmInput{
		MemberID: member.ID, Arm: workforce.BusinessArmContracting,
		StartsAt: offboarded.Member.UpdatedAt,
	}); !errors.Is(err, workforce.ErrInvalidTransition) {
		t.Fatalf("ended-member arm assignment error = %v", err)
	}
	if _, err := service.CurrentMemberByUser(ctx, postgresWorkforceUserID); !errors.Is(err, workforce.ErrMemberNotFound) {
		t.Fatalf("ended current-member lookup error = %v", err)
	}
}

func assertPostgreSQLConcurrentLifecycle(
	t *testing.T,
	ctx context.Context,
	service *workforce.Service,
	store *workforce.PostgreSQLStore,
	base time.Time,
) {
	t.Helper()
	created, err := service.Onboard(ctx, workforce.OnboardMemberInput{
		UserID: postgresConcurrentUserID, Relationship: workforce.RelationshipContractor,
	})
	if err != nil {
		t.Fatalf("onboard concurrent member: %v", err)
	}
	activated, err := service.Activate(ctx, workforce.ChangeMemberStatusInput{
		MemberID: created.Member.ID, ExpectedVersion: created.Member.Version,
	})
	if err != nil {
		t.Fatalf("activate concurrent member: %v", err)
	}

	start := make(chan struct{})
	errorsFound := make(chan error, 2)
	for _, status := range []workforce.MemberStatus{workforce.MemberStatusSuspended, workforce.MemberStatusEnded} {
		status := status
		go func() {
			<-start
			_, transitionErr := store.TransitionMember(
				ctx, activated.Member.ID, activated.Member.Version, status, base.Add(48*time.Hour),
			)
			errorsFound <- transitionErr
		}()
	}
	close(start)
	var successes, conflicts int
	for range 2 {
		transitionErr := <-errorsFound
		switch {
		case transitionErr == nil:
			successes++
		case errors.Is(transitionErr, workforce.ErrConcurrentUpdate):
			conflicts++
		default:
			t.Fatalf("concurrent lifecycle error = %v", transitionErr)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent outcomes: successes=%d conflicts=%d", successes, conflicts)
	}
	stored, err := service.Member(ctx, activated.Member.ID)
	if err != nil {
		t.Fatalf("load concurrently updated member: %v", err)
	}
	if stored.Version != activated.Member.Version+1 ||
		(stored.Status != workforce.MemberStatusSuspended && stored.Status != workforce.MemberStatusEnded) {
		t.Fatalf("concurrently updated member = %+v", stored)
	}
}
