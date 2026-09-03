package workforce_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

const (
	postgresWorkforceUserID  workforce.UserID   = "71000000-0000-4000-8000-000000000001"
	postgresConcurrentUserID workforce.UserID   = "71000000-0000-4000-8000-000000000002"
	postgresRollbackUserID   workforce.UserID   = "71000000-0000-4000-8000-000000000003"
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
	assertPostgreSQLWorkforceEvents(t, ctx, pool)

	if _, err := store.Member(ctx, postgresMissingMemberID); !errors.Is(err, workforce.ErrMemberNotFound) {
		t.Fatalf("missing member error = %v", err)
	}
}

func TestWorkforceEventFailureRollbackAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	service, err := workforce.NewService(
		workforce.NewPostgreSQLStore(pool), &integrationIDs{},
		&integrationClock{value: time.Date(2026, time.September, 3, 8, 0, 0, 0, time.UTC)},
	)
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.Onboard(ctx, workforce.OnboardMemberInput{
		UserID: postgresRollbackUserID, Relationship: workforce.RelationshipEmployee,
		ActorID: postgresRollbackUserID,
	})
	if err != nil {
		t.Fatalf("onboard rollback probe: %v", err)
	}
	if _, err := pool.Exec(ctx, `CREATE FUNCTION reject_workforce_status_event() RETURNS trigger
		LANGUAGE plpgsql AS $$ BEGIN
			IF NEW.event_type = 'workforce.member.status_changed.v1' THEN
				RAISE EXCEPTION 'outbox unavailable';
			END IF;
			RETURN NEW;
		END $$`); err != nil {
		t.Fatalf("create outbox failure-probe function: %v", err)
	}
	if _, err := pool.Exec(ctx, `CREATE TRIGGER reject_workforce_status_event
		BEFORE INSERT ON shared.outbox_events FOR EACH ROW
		EXECUTE FUNCTION reject_workforce_status_event()`); err != nil {
		t.Fatalf("install outbox failure probe: %v", err)
	}

	if _, err := service.Activate(ctx, workforce.ChangeMemberStatusInput{
		MemberID: created.Member.ID, ExpectedVersion: created.Member.Version,
		ActorID: postgresRollbackUserID,
	}); !errors.Is(err, workforce.ErrUnavailable) || strings.Contains(err.Error(), "outbox unavailable") {
		t.Fatalf("failed event publication error = %v", err)
	}
	stored, err := service.Member(ctx, created.Member.ID)
	if err != nil {
		t.Fatalf("load rollback probe: %v", err)
	}
	if stored.Status != workforce.MemberStatusPending || stored.Version != created.Member.Version {
		t.Fatalf("business mutation committed without event: %+v", stored)
	}
	var eventCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM shared.outbox_events WHERE subject=$1`, created.Member.ID).Scan(&eventCount); err != nil {
		t.Fatalf("count rollback-probe events: %v", err)
	}
	if eventCount != 1 {
		t.Fatalf("rollback-probe event count = %d, want member-created event only", eventCount)
	}
	if _, err := pool.Exec(ctx, `DROP TRIGGER reject_workforce_status_event ON shared.outbox_events`); err != nil {
		t.Fatalf("remove outbox failure probe: %v", err)
	}
	if _, err := pool.Exec(ctx, `DROP FUNCTION reject_workforce_status_event()`); err != nil {
		t.Fatalf("remove outbox failure-probe function: %v", err)
	}
	activated, err := service.Activate(ctx, workforce.ChangeMemberStatusInput{
		MemberID: created.Member.ID, ExpectedVersion: created.Member.Version,
		ActorID: postgresRollbackUserID,
	})
	if err != nil || activated.Member.Status != workforce.MemberStatusActive {
		t.Fatalf("retry after event recovery = %+v/%v", activated, err)
	}
}

func assertPostgreSQLWorkforceEvents(t *testing.T, ctx context.Context, pool *database.Pool) {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT event_type,event_version,source,subject,payload,status
		FROM shared.outbox_events WHERE event_type LIKE 'workforce.%' ORDER BY created_at,id`)
	if err != nil {
		t.Fatalf("query Workforce events: %v", err)
	}
	defer rows.Close()
	counts := map[string]int{}
	allowedKeys := map[string]map[string]bool{
		workforce.MemberCreatedEventType:        keySet("memberId", "identityUserId", "actorUserId", "relationship", "status", "createdAt"),
		workforce.MemberStatusChangedEventType:  keySet("memberId", "identityUserId", "actorUserId", "from", "to", "changedAt"),
		workforce.ArmMembershipCreatedEventType: keySet("armMembershipId", "memberId", "identityUserId", "actorUserId", "arm", "status", "startsAt", "scheduledEndsAt", "createdAt"),
		workforce.ArmMembershipEndedEventType:   keySet("armMembershipId", "memberId", "identityUserId", "actorUserId", "arm", "status", "trigger", "endedAt"),
	}
	requiredKeys := map[string][]string{
		workforce.MemberCreatedEventType:        {"memberId", "identityUserId", "actorUserId", "relationship", "status", "createdAt"},
		workforce.MemberStatusChangedEventType:  {"memberId", "identityUserId", "actorUserId", "from", "to", "changedAt"},
		workforce.ArmMembershipCreatedEventType: {"armMembershipId", "memberId", "identityUserId", "actorUserId", "arm", "status", "startsAt", "createdAt"},
		workforce.ArmMembershipEndedEventType:   {"armMembershipId", "memberId", "identityUserId", "actorUserId", "arm", "status", "trigger", "endedAt"},
	}
	for rows.Next() {
		var eventType, source, subject, status string
		var version int
		var payload []byte
		if err := rows.Scan(&eventType, &version, &source, &subject, &payload, &status); err != nil {
			t.Fatalf("scan Workforce event: %v", err)
		}
		counts[eventType]++
		if _, err := uuid.Parse(subject); version != workforce.EventVersion || source != workforce.EventSource ||
			status != "pending" || err != nil {
			t.Fatalf("invalid Workforce envelope: type=%q version=%d source=%q subject=%q status=%q", eventType, version, source, subject, status)
		}
		lower := strings.ToLower(string(payload))
		for _, forbidden := range []string{"email", "password", "credential", "session", "token", "secret"} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("Workforce event %q contains forbidden field %q: %s", eventType, forbidden, payload)
			}
		}
		var decoded map[string]any
		if err := json.Unmarshal(payload, &decoded); err != nil {
			t.Fatalf("decode Workforce event %q: %v", eventType, err)
		}
		allowed, ok := allowedKeys[eventType]
		if !ok {
			t.Fatalf("unexpected Workforce event type %q", eventType)
		}
		for key := range decoded {
			if !allowed[key] {
				t.Fatalf("Workforce event %q contains unapproved key %q", eventType, key)
			}
			if strings.HasSuffix(key, "Id") {
				identifier, ok := decoded[key].(string)
				if !ok {
					t.Fatalf("Workforce event %q identifier %q is not a string", eventType, key)
				}
				if _, err := uuid.Parse(identifier); err != nil {
					t.Fatalf("Workforce event %q identifier %q is invalid: %q", eventType, key, identifier)
				}
			}
		}
		for _, key := range requiredKeys[eventType] {
			if _, ok := decoded[key]; !ok {
				t.Fatalf("Workforce event %q is missing required key %q", eventType, key)
			}
		}
		subjectKey := "memberId"
		if strings.Contains(eventType, "arm_membership") {
			subjectKey = "armMembershipId"
		}
		if decoded[subjectKey] != subject {
			t.Fatalf("Workforce event %q subject %q does not match payload %s=%v", eventType, subject, subjectKey, decoded[subjectKey])
		}
		if eventType == workforce.ArmMembershipEndedEventType {
			trigger := decoded["trigger"]
			if trigger != string(workforce.ArmMembershipEndExplicit) &&
				trigger != string(workforce.ArmMembershipEndByOffboarding) {
				t.Fatalf("Workforce arm-end event has unbounded trigger %v", trigger)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate Workforce events: %v", err)
	}
	want := map[string]int{
		workforce.MemberCreatedEventType: 2, workforce.MemberStatusChangedEventType: 6,
		workforce.ArmMembershipCreatedEventType: 3, workforce.ArmMembershipEndedEventType: 3,
	}
	for eventType, wantCount := range want {
		if counts[eventType] != wantCount {
			t.Fatalf("Workforce event %q count = %d, want %d (replays must not duplicate events)", eventType, counts[eventType], wantCount)
		}
	}
}

func keySet(values ...string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		result[value] = true
	}
	return result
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
		UserID: postgresWorkforceUserID, Relationship: workforce.RelationshipEmployee, ActorID: postgresWorkforceUserID,
	})
	if err != nil {
		t.Fatalf("onboard Workforce member: %v", err)
	}
	if created.Replayed || created.Member.Status != workforce.MemberStatusPending {
		t.Fatalf("created member = %+v", created)
	}

	replayed, err := service.Onboard(ctx, workforce.OnboardMemberInput{
		UserID: postgresWorkforceUserID, Relationship: workforce.RelationshipEmployee, ActorID: postgresWorkforceUserID,
	})
	if err != nil {
		t.Fatalf("replay Workforce onboarding: %v", err)
	}
	if !replayed.Replayed || replayed.Member.ID != created.Member.ID {
		t.Fatalf("replayed member = %+v, want %s", replayed, created.Member.ID)
	}

	if _, err := service.Onboard(ctx, workforce.OnboardMemberInput{
		UserID: postgresWorkforceUserID, Relationship: workforce.RelationshipContractor, ActorID: postgresWorkforceUserID,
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
		MemberID: member.ID, ExpectedVersion: member.Version, ActorID: postgresWorkforceUserID,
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
		StartsAt: startsAt, ScheduledEndsAt: &endsAt, ActorID: postgresWorkforceUserID,
	})
	if err != nil {
		t.Fatalf("assign Academy membership: %v", err)
	}
	replayed, err := service.AssignArm(ctx, workforce.AssignArmInput{
		MemberID: member.ID, Arm: workforce.BusinessArmAcademy,
		StartsAt: startsAt, ScheduledEndsAt: &endsAt, ActorID: postgresWorkforceUserID,
	})
	if err != nil || !replayed.Replayed || replayed.Membership.ID != academy.Membership.ID {
		t.Fatalf("replay Academy membership/error = %+v/%v", replayed, err)
	}
	if _, err := service.AssignArm(ctx, workforce.AssignArmInput{
		MemberID: member.ID, Arm: workforce.BusinessArmAcademy,
		StartsAt: startsAt.Add(time.Hour), ScheduledEndsAt: &endsAt, ActorID: postgresWorkforceUserID,
	}); !errors.Is(err, workforce.ErrConflict) {
		t.Fatalf("overlapping arm assignment error = %v", err)
	}
	if _, err := service.AssignArm(ctx, workforce.AssignArmInput{
		MemberID: member.ID, Arm: workforce.BusinessArmConsulting,
		StartsAt: startsAt, ScheduledEndsAt: &endsAt, ActorID: postgresWorkforceUserID,
	}); err != nil {
		t.Fatalf("assign concurrent Consulting membership: %v", err)
	}
	staffing, err := service.AssignArm(ctx, workforce.AssignArmInput{
		MemberID: member.ID, Arm: workforce.BusinessArmStaffing,
		StartsAt: startsAt, ScheduledEndsAt: &endsAt, ActorID: postgresWorkforceUserID,
	})
	if err != nil {
		t.Fatalf("assign Staffing membership: %v", err)
	}
	ended, err := service.EndArm(ctx, workforce.EndArmInput{
		MembershipID: staffing.Membership.ID, ExpectedVersion: staffing.Membership.Version, ActorID: postgresWorkforceUserID,
	})
	if err != nil || ended.Membership.Status != workforce.ArmMembershipStatusEnded {
		t.Fatalf("end Staffing membership/error = %+v/%v", ended, err)
	}
	endReplay, err := service.EndArm(ctx, workforce.EndArmInput{
		MembershipID: staffing.Membership.ID, ExpectedVersion: staffing.Membership.Version, ActorID: postgresWorkforceUserID,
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
		MemberID: member.ID, ExpectedVersion: member.Version, ActorID: postgresWorkforceUserID,
	})
	if err != nil || !suspended.StaffAccessRevocationDue || suspended.Member.EligibleForStaffAccess() {
		t.Fatalf("suspended member/error = %+v/%v", suspended, err)
	}
	replay, err := service.Suspend(ctx, workforce.ChangeMemberStatusInput{
		MemberID: member.ID, ExpectedVersion: member.Version, ActorID: postgresWorkforceUserID,
	})
	if err != nil || !replay.Replayed || !replay.StaffAccessRevocationDue {
		t.Fatalf("replayed suspension/error = %+v/%v", replay, err)
	}
	reactivated, err := service.Reactivate(ctx, workforce.ChangeMemberStatusInput{
		MemberID: member.ID, ExpectedVersion: suspended.Member.Version, ActorID: postgresWorkforceUserID,
	})
	if err != nil || !reactivated.Member.EligibleForStaffAccess() {
		t.Fatalf("reactivated member/error = %+v/%v", reactivated, err)
	}
	offboarded, err := service.Offboard(ctx, workforce.ChangeMemberStatusInput{
		MemberID: member.ID, ExpectedVersion: reactivated.Member.Version, ActorID: postgresWorkforceUserID,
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
		MemberID: member.ID, ExpectedVersion: reactivated.Member.Version, ActorID: postgresWorkforceUserID,
	})
	if err != nil || !replayed.Replayed || !replayed.StaffAccessRevocationDue {
		t.Fatalf("replayed offboarding/error = %+v/%v", replayed, err)
	}
	if _, err := service.Offboard(ctx, workforce.ChangeMemberStatusInput{
		MemberID: member.ID, ExpectedVersion: member.Version, ActorID: postgresWorkforceUserID,
	}); !errors.Is(err, workforce.ErrConcurrentUpdate) {
		t.Fatalf("stale offboarding replay error = %v", err)
	}
	if _, err := service.AssignArm(ctx, workforce.AssignArmInput{
		MemberID: member.ID, Arm: workforce.BusinessArmContracting,
		StartsAt: offboarded.Member.UpdatedAt, ActorID: postgresWorkforceUserID,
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
		UserID: postgresConcurrentUserID, Relationship: workforce.RelationshipContractor, ActorID: postgresConcurrentUserID,
	})
	if err != nil {
		t.Fatalf("onboard concurrent member: %v", err)
	}
	activated, err := service.Activate(ctx, workforce.ChangeMemberStatusInput{
		MemberID: created.Member.ID, ExpectedVersion: created.Member.Version, ActorID: postgresConcurrentUserID,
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
				ctx, activated.Member.ID, activated.Member.Version, status, base.Add(48*time.Hour), postgresConcurrentUserID,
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
