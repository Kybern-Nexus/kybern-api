package workforce

import (
	"errors"
	"testing"
	"time"
)

const (
	testMemberID     MemberID        = "10000000-0000-4000-8000-000000000001"
	testUserID       UserID          = "20000000-0000-4000-8000-000000000001"
	testMembershipID ArmMembershipID = "30000000-0000-4000-8000-000000000001"
)

func TestMemberLifecycle(t *testing.T) {
	createdAt := time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)
	member, err := NewMember(testMemberID, testUserID, RelationshipContractor, createdAt)
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	if member.Status != MemberStatusPending || member.Version != 1 || member.EligibleForStaffAccess() {
		t.Fatalf("new member = %#v", member)
	}

	activatedAt := createdAt.Add(time.Hour)
	member, err = member.Transition(MemberStatusActive, activatedAt)
	if err != nil {
		t.Fatalf("activate member: %v", err)
	}
	if member.ActivatedAt == nil || !member.ActivatedAt.Equal(activatedAt) ||
		!member.EligibleForStaffAccess() || member.Version != 2 {
		t.Fatalf("active member = %#v", member)
	}

	suspendedAt := activatedAt.Add(time.Hour)
	member, err = member.Transition(MemberStatusSuspended, suspendedAt)
	if err != nil {
		t.Fatalf("suspend member: %v", err)
	}
	if member.SuspendedAt == nil || member.EligibleForStaffAccess() {
		t.Fatalf("suspended member = %#v", member)
	}

	reactivatedAt := suspendedAt.Add(time.Hour)
	member, err = member.Transition(MemberStatusActive, reactivatedAt)
	if err != nil {
		t.Fatalf("reactivate member: %v", err)
	}
	if member.SuspendedAt != nil || !member.EligibleForStaffAccess() ||
		!member.ActivatedAt.Equal(activatedAt) {
		t.Fatalf("reactivated member = %#v", member)
	}

	endedAt := reactivatedAt.Add(time.Hour)
	member, err = member.Transition(MemberStatusEnded, endedAt)
	if err != nil {
		t.Fatalf("end member: %v", err)
	}
	if member.EndedAt == nil || !member.EndedAt.Equal(endedAt) || member.EligibleForStaffAccess() {
		t.Fatalf("ended member = %#v", member)
	}
	if _, err := member.Transition(MemberStatusActive, endedAt.Add(time.Hour)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("transition ended member error = %v", err)
	}
}

func TestMemberTransitionRules(t *testing.T) {
	tests := []struct {
		from MemberStatus
		to   MemberStatus
		want bool
	}{
		{MemberStatusPending, MemberStatusActive, true},
		{MemberStatusPending, MemberStatusEnded, true},
		{MemberStatusPending, MemberStatusSuspended, false},
		{MemberStatusActive, MemberStatusSuspended, true},
		{MemberStatusActive, MemberStatusEnded, true},
		{MemberStatusActive, MemberStatusPending, false},
		{MemberStatusSuspended, MemberStatusActive, true},
		{MemberStatusSuspended, MemberStatusEnded, true},
		{MemberStatusEnded, MemberStatusActive, false},
	}
	for _, test := range tests {
		t.Run(string(test.from)+"_to_"+string(test.to), func(t *testing.T) {
			if got := test.from.CanTransitionTo(test.to); got != test.want {
				t.Fatalf("CanTransitionTo() = %t, want %t", got, test.want)
			}
		})
	}
}

func TestMemberValidationRejectsInvalidState(t *testing.T) {
	createdAt := time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)
	valid, err := NewMember(testMemberID, testUserID, RelationshipEmployee, createdAt)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		mutate func(*Member)
	}{
		{"invalid member ID", func(member *Member) { member.ID = "not-a-uuid" }},
		{"invalid user ID", func(member *Member) { member.UserID = "NOT-A-UUID" }},
		{"invalid relationship", func(member *Member) { member.Relationship = "intern" }},
		{"invalid status", func(member *Member) { member.Status = "deleted" }},
		{"zero version", func(member *Member) { member.Version = 0 }},
		{"pending activation", func(member *Member) { member.ActivatedAt = timePointer(createdAt) }},
		{"pending status mismatch", func(member *Member) {
			member.StatusChangedAt = createdAt.Add(time.Second)
			member.UpdatedAt = createdAt.Add(time.Second)
		}},
		{"status time before creation", func(member *Member) { member.StatusChangedAt = createdAt.Add(-time.Second) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate := valid
			test.mutate(&candidate)
			if err := candidate.Validate(); !errors.Is(err, ErrInvalidModel) {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func TestPendingMemberMayEndWithoutActivation(t *testing.T) {
	createdAt := time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)
	member, err := NewMember(testMemberID, testUserID, RelationshipEmployee, createdAt)
	if err != nil {
		t.Fatal(err)
	}
	member, err = member.Transition(MemberStatusEnded, createdAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("end pending member: %v", err)
	}
	if member.ActivatedAt != nil || member.EndedAt == nil {
		t.Fatalf("ended pending member = %#v", member)
	}
}

func TestArmMembershipEffectiveWindowAndEnd(t *testing.T) {
	createdAt := time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)
	startsAt := createdAt.Add(24 * time.Hour)
	scheduledEnd := startsAt.Add(30 * 24 * time.Hour)
	membership, err := NewArmMembership(
		testMembershipID,
		testMemberID,
		BusinessArmConsulting,
		startsAt,
		&scheduledEnd,
		createdAt,
	)
	if err != nil {
		t.Fatalf("create arm membership: %v", err)
	}
	if membership.EffectiveAt(startsAt.Add(-time.Second)) ||
		!membership.EffectiveAt(startsAt) ||
		membership.EffectiveAt(scheduledEnd) {
		t.Fatalf("unexpected scheduled effectiveness: %#v", membership)
	}

	endedAt := startsAt.Add(10 * 24 * time.Hour)
	membership, err = membership.End(endedAt)
	if err != nil {
		t.Fatalf("end arm membership: %v", err)
	}
	if !membership.EffectiveAt(endedAt.Add(-time.Second)) || membership.EffectiveAt(endedAt) {
		t.Fatalf("unexpected ended effectiveness: %#v", membership)
	}
	if _, err := membership.End(endedAt.Add(time.Hour)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("end twice error = %v", err)
	}
}

func TestFutureArmMembershipMayBeCancelledBeforeItStarts(t *testing.T) {
	createdAt := time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)
	startsAt := createdAt.Add(24 * time.Hour)
	membership, err := NewArmMembership(
		testMembershipID,
		testMemberID,
		BusinessArmAcademy,
		startsAt,
		nil,
		createdAt,
	)
	if err != nil {
		t.Fatal(err)
	}
	membership, err = membership.End(createdAt.Add(time.Hour))
	if err != nil {
		t.Fatalf("cancel future membership: %v", err)
	}
	if membership.EffectiveAt(startsAt) {
		t.Fatal("cancelled future membership became effective")
	}
}

func TestArmMembershipValidation(t *testing.T) {
	createdAt := time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)
	startsAt := createdAt.Add(time.Hour)
	endsAt := startsAt
	_, err := NewArmMembership(
		testMembershipID,
		testMemberID,
		BusinessArm("sales"),
		startsAt,
		nil,
		createdAt,
	)
	if !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("unsupported arm error = %v", err)
	}
	_, err = NewArmMembership(
		testMembershipID,
		testMemberID,
		BusinessArmStaffing,
		startsAt,
		&endsAt,
		createdAt,
	)
	if !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("invalid scheduled end error = %v", err)
	}
}

func TestApplicationAccessRequiresActiveMemberAndIdentityPermission(t *testing.T) {
	createdAt := time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)
	requirement, err := NewApplicationAccessRequirement("internal.product.access")
	if err != nil {
		t.Fatal(err)
	}
	member, err := NewMember(testMemberID, testUserID, RelationshipEmployee, createdAt)
	if err != nil {
		t.Fatal(err)
	}
	if requirement.Allows(member, true) {
		t.Fatal("pending member received staff application access")
	}
	member, err = member.Transition(MemberStatusActive, createdAt.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if requirement.Allows(member, false) {
		t.Fatal("active member without Identity permission received access")
	}
	if !requirement.Allows(member, true) {
		t.Fatal("active member with Identity permission was denied")
	}
	member, err = member.Transition(MemberStatusSuspended, createdAt.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if requirement.Allows(member, true) {
		t.Fatal("suspended member retained staff application access")
	}
}

func TestApplicationAccessRequirementRejectsInvalidPermissionKey(t *testing.T) {
	for _, key := range []string{"", "cmp", "CMP.access", "cmp..access", "cmp.access!"} {
		t.Run(key, func(t *testing.T) {
			if _, err := NewApplicationAccessRequirement(key); !errors.Is(err, ErrInvalidModel) {
				t.Fatalf("permission %q error = %v", key, err)
			}
		})
	}
}
