package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/workforceaccess"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
	"github.com/google/uuid"
)

const WorkforceRosterScope = "workforce_roster"

// WorkforceRosterReview is an external reviewed roster, not inferred V1 roles.
// Version 1 supports one relationship per Identity user and one interval per arm.
type WorkforceRosterReview struct {
	Version        int                     `json:"version"`
	Scope          string                  `json:"scope"`
	RunID          string                  `json:"run_id"`
	Namespace      string                  `json:"namespace"`
	ActorID        string                  `json:"actor_id"`
	TargetDatabase string                  `json:"target_database"`
	CutoverAt      time.Time               `json:"cutover_at"`
	ExpiresAt      time.Time               `json:"expires_at"`
	Members        []WorkforceMemberReview `json:"members"`
}

type WorkforceMemberReview struct {
	UserID          string                     `json:"user_id"`
	EvidenceRef     string                     `json:"evidence_ref"`
	Relationship    workforce.RelationshipKind `json:"relationship"`
	Status          workforce.MemberStatus     `json:"status"`
	CreatedAt       time.Time                  `json:"created_at"`
	StatusChangedAt time.Time                  `json:"status_changed_at"`
	ActivatedAt     *time.Time                 `json:"activated_at,omitempty"`
	SuspendedAt     *time.Time                 `json:"suspended_at,omitempty"`
	EndedAt         *time.Time                 `json:"ended_at,omitempty"`
	Arms            []WorkforceArmReview       `json:"arms"`
}

type WorkforceArmReview struct {
	Arm             workforce.BusinessArm `json:"arm"`
	StartsAt        time.Time             `json:"starts_at"`
	CreatedAt       time.Time             `json:"created_at"`
	ScheduledEndsAt *time.Time            `json:"scheduled_ends_at,omitempty"`
	EndedAt         *time.Time            `json:"ended_at,omitempty"`
}

type VerifiedWorkforceRoster struct {
	config   WorkforceRosterReview
	verified bool
}

func VerifyWorkforceRoster(raw, signature []byte, key ed25519.PublicKey, now time.Time) (VerifiedWorkforceRoster, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, raw, signature) || !uniqueFields(raw) {
		return VerifiedWorkforceRoster{}, ErrConfig
	}
	var c WorkforceRosterReview
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || c.validate(now) != nil {
		return VerifiedWorkforceRoster{}, ErrConfig
	}
	return VerifiedWorkforceRoster{config: c, verified: true}, nil
}

func (c WorkforceRosterReview) validate(now time.Time) error {
	if (c.Version != 1 && c.Version != 2) || c.Scope != WorkforceRosterScope || !canonicalUUID(c.RunID) || !canonicalUUID(c.Namespace) || !canonicalUUID(c.ActorID) || !rehearsalDatabase(c.TargetDatabase) || now.IsZero() || c.CutoverAt.IsZero() || c.CutoverAt.After(now) || !c.ExpiresAt.After(now) || len(c.Members) == 0 || len(c.Members) > 1000 {
		return ErrConfig
	}
	seen := map[string]bool{}
	for _, r := range c.Members {
		if !canonicalUUID(r.UserID) || seen[r.UserID] || !validRosterEvidence(r.EvidenceRef) || len(r.Arms) > 4 {
			return ErrConfig
		}
		seen[r.UserID] = true
		m := c.member(r)
		if m.Validate() != nil || m.ActivatedAt != nil && m.StatusChangedAt.Before(*m.ActivatedAt) {
			return ErrConfig
		}
		arms := map[workforce.BusinessArm]bool{}
		for _, a := range r.Arms {
			model := c.arm(m, a)
			if arms[a.Arm] || model.Validate() != nil || a.CreatedAt.Before(r.CreatedAt) || a.StartsAt.Before(r.CreatedAt) {
				return ErrConfig
			}
			arms[a.Arm] = true
			if m.Status == workforce.MemberStatusEnded && (a.EndedAt == nil || a.EndedAt.After(*m.EndedAt)) {
				return ErrConfig
			}
		}
	}
	return nil
}

func validRosterEvidence(s string) bool {
	if len(s) == 0 || len(s) > 128 || strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._/-", r)) {
			return false
		}
	}
	return true
}

func (c WorkforceRosterReview) member(r WorkforceMemberReview) workforce.Member {
	id := uuid.NewSHA1(uuid.MustParse(c.Namespace), []byte("kybern/workforce-roster/member/v1\x00"+r.UserID)).String()
	return workforce.Member{ID: workforce.MemberID(id), UserID: workforce.UserID(r.UserID), Relationship: r.Relationship, Status: r.Status, CreatedAt: r.CreatedAt, UpdatedAt: c.CutoverAt, StatusChangedAt: r.StatusChangedAt, ActivatedAt: r.ActivatedAt, SuspendedAt: r.SuspendedAt, EndedAt: r.EndedAt, Version: 1}
}

func (c WorkforceRosterReview) arm(m workforce.Member, a WorkforceArmReview) workforce.ArmMembership {
	id := uuid.NewSHA1(uuid.MustParse(c.Namespace), []byte("kybern/workforce-roster/arm/v1\x00"+string(m.ID)+"\x00"+string(a.Arm))).String()
	status := workforce.ArmMembershipStatusActive
	if a.EndedAt != nil {
		status = workforce.ArmMembershipStatusEnded
	}
	return workforce.ArmMembership{ID: workforce.ArmMembershipID(id), MemberID: m.ID, Arm: a.Arm, Status: status, StartsAt: a.StartsAt, CreatedAt: a.CreatedAt, UpdatedAt: c.CutoverAt, ScheduledEndsAt: a.ScheduledEndsAt, EndedAt: a.EndedAt, Version: 1}
}

type WorkforceRosterReport struct {
	RunID                 string `json:"run_id"`
	Scope                 string `json:"scope"`
	Status                string `json:"status"`
	Members               int    `json:"members"`
	ArmMemberships        int    `json:"arm_memberships"`
	RecordsWritten        int    `json:"records_written"`
	ImportedMembers       int    `json:"imported_members"`
	ReplayedMembers       int    `json:"replayed_members"`
	AccessGranted         bool   `json:"access_granted"`
	FullMigrationComplete bool   `json:"full_migration_complete"`
}

// ValidateWorkforceRoster is a snapshot preflight, never a reservation or write
// authorization. Apply rechecks conditions in its transaction; version 2 also
// recognizes exact historical receipts without restoring current live state.
func ValidateWorkforceRoster(ctx context.Context, v VerifiedWorkforceRoster, targetURL string) (WorkforceRosterReport, error) {
	report := WorkforceRosterReport{Scope: WorkforceRosterScope, Status: "blocked"}
	c := v.config
	if !v.verified || c.validate(time.Now()) != nil {
		return report, ErrConfig
	}
	report.RunID = c.RunID
	if targetURL == "" {
		return report, ErrTarget
	}
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return report, ErrUnavailable
	}
	defer db.Close()
	guard := Config{ActorID: c.ActorID, TargetDatabase: c.TargetDatabase, ExpiresAt: c.ExpiresAt}
	permissions := []string{identity.PermissionImportLegacyPrincipals, workforceaccess.PermissionManageMembers, workforceaccess.PermissionManageArmMemberships}
	if c.Version == 2 {
		permissions = append(permissions, workforce.PermissionImportLegacyRoster)
	}
	count := 0
	err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY`); err != nil {
			return ErrUnavailable
		}
		for _, p := range permissions {
			if err := checkTargetPermission(ctx, tx, guard, p); err != nil {
				return err
			}
		}
		for _, r := range c.Members {
			imported, eligible, err := identity.InspectLegacySubject(ctx, tx, identity.UserID(r.UserID))
			if err != nil {
				return ErrUnavailable
			}
			if !imported {
				return ErrConflict
			}
			m := c.member(r)
			var exists bool
			if c.Version == 2 {
				exists, err = workforce.CheckLegacyRosterMember(ctx, tx, c.legacyMember(r))
			} else {
				exists, err = workforce.LegacyRelationshipExists(ctx, tx, m.UserID, m.ID)
			}
			if err != nil {
				return workforceImportError(err)
			}
			if c.Version == 1 && exists || !exists && r.Status == workforce.MemberStatusActive && !eligible {
				return ErrConflict
			}
			count += len(r.Arms)
		}
		return checkTargetPermission(ctx, tx, guard, identity.PermissionImportLegacyPrincipals)
	})
	if err != nil {
		return report, safeError(ctx, err)
	}
	report.Status = "validated_read_only"
	report.Members = len(c.Members)
	report.ArmMemberships = count
	return report, nil
}

func (c WorkforceRosterReview) legacyMember(r WorkforceMemberReview) workforce.LegacyRosterMember {
	m := c.member(r)
	p := workforce.LegacyRosterMember{Member: m, EvidenceDigest: sha256.Sum256([]byte(r.EvidenceRef))}
	for _, a := range r.Arms {
		p.Arms = append(p.Arms, c.arm(m, a))
	}
	return p
}
