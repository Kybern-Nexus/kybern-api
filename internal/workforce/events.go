package workforce

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
)

var errEventPublication = errors.New("Workforce event publication failed")

const (
	MemberCreatedEventType        = "workforce.member.created.v1"
	MemberStatusChangedEventType  = "workforce.member.status_changed.v1"
	ArmMembershipCreatedEventType = "workforce.arm_membership.created.v1"
	ArmMembershipEndedEventType   = "workforce.arm_membership.ended.v1"
	EventSource                   = "kybern-api/workforce"
	EventVersion                  = 1
	ArmMembershipEndExplicit      = ArmMembershipEndTrigger("explicit")
	ArmMembershipEndByOffboarding = ArmMembershipEndTrigger("member_offboarded")
)

type ArmMembershipEndTrigger string

type MemberCreatedEventPayload struct {
	MemberID       MemberID         `json:"memberId"`
	IdentityUserID UserID           `json:"identityUserId"`
	ActorUserID    UserID           `json:"actorUserId"`
	Relationship   RelationshipKind `json:"relationship"`
	Status         MemberStatus     `json:"status"`
	CreatedAt      time.Time        `json:"createdAt"`
}

type MemberStatusChangedEventPayload struct {
	MemberID       MemberID     `json:"memberId"`
	IdentityUserID UserID       `json:"identityUserId"`
	ActorUserID    UserID       `json:"actorUserId"`
	From           MemberStatus `json:"from"`
	To             MemberStatus `json:"to"`
	ChangedAt      time.Time    `json:"changedAt"`
}

type ArmMembershipCreatedEventPayload struct {
	ArmMembershipID ArmMembershipID     `json:"armMembershipId"`
	MemberID        MemberID            `json:"memberId"`
	IdentityUserID  UserID              `json:"identityUserId"`
	ActorUserID     UserID              `json:"actorUserId"`
	Arm             BusinessArm         `json:"arm"`
	Status          ArmMembershipStatus `json:"status"`
	StartsAt        time.Time           `json:"startsAt"`
	ScheduledEndsAt *time.Time          `json:"scheduledEndsAt,omitempty"`
	CreatedAt       time.Time           `json:"createdAt"`
}

type ArmMembershipEndedEventPayload struct {
	ArmMembershipID ArmMembershipID         `json:"armMembershipId"`
	MemberID        MemberID                `json:"memberId"`
	IdentityUserID  UserID                  `json:"identityUserId"`
	ActorUserID     UserID                  `json:"actorUserId"`
	Arm             BusinessArm             `json:"arm"`
	Status          ArmMembershipStatus     `json:"status"`
	Trigger         ArmMembershipEndTrigger `json:"trigger"`
	EndedAt         time.Time               `json:"endedAt"`
}

func enqueueWorkforceEvent(
	ctx context.Context,
	tx database.Transaction,
	eventType string,
	subject string,
	payload any,
	occurredAt time.Time,
) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("%w: encode event: %v", errEventPublication, err)
	}
	if _, err := outbox.NewRepository(tx).Enqueue(ctx, outbox.Event{
		Type: eventType, Version: EventVersion, Source: EventSource,
		Subject: subject, Payload: encoded, OccurredAt: occurredAt,
	}); err != nil {
		return fmt.Errorf("%w: enqueue event: %v", errEventPublication, err)
	}
	return nil
}
