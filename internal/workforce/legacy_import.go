package workforce

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

const PermissionImportLegacyRoster = "workforce.legacy_import.apply"

// LegacyRosterMember is initial reviewed state, not a live lifecycle command.
// EvidenceDigest binds the external review without storing its confidential text.
type LegacyRosterMember struct {
	Member         Member
	Arms           []ArmMembership
	EvidenceDigest [32]byte
}

func (p LegacyRosterMember) validate() error {
	m := p.Member
	if m.Validate() != nil || m.Version != 1 || len(p.Arms) > 4 || m.ActivatedAt != nil && m.StatusChangedAt.Before(*m.ActivatedAt) {
		return ErrConflict
	}
	seen := map[BusinessArm]bool{}
	for _, a := range p.Arms {
		if a.Validate() != nil || a.Version != 1 || a.MemberID != m.ID || seen[a.Arm] || a.CreatedAt.Before(m.CreatedAt) || a.StartsAt.Before(m.CreatedAt) || !a.UpdatedAt.Equal(m.UpdatedAt) {
			return ErrConflict
		}
		if m.Status == MemberStatusEnded && (a.EndedAt == nil || a.EndedAt.After(*m.EndedAt)) {
			return ErrConflict
		}
		seen[a.Arm] = true
	}
	return nil
}

func (p LegacyRosterMember) digest() [32]byte {
	m := p.Member
	m.CreatedAt = m.CreatedAt.UTC()
	m.UpdatedAt = m.UpdatedAt.UTC()
	m.StatusChangedAt = m.StatusChangedAt.UTC()
	m.ActivatedAt = legacyUTC(m.ActivatedAt)
	m.SuspendedAt = legacyUTC(m.SuspendedAt)
	m.EndedAt = legacyUTC(m.EndedAt)
	arms := append([]ArmMembership{}, p.Arms...)
	for i := range arms {
		a := &arms[i]
		a.CreatedAt = a.CreatedAt.UTC()
		a.UpdatedAt = a.UpdatedAt.UTC()
		a.StartsAt = a.StartsAt.UTC()
		a.ScheduledEndsAt = legacyUTC(a.ScheduledEndsAt)
		a.EndedAt = legacyUTC(a.EndedAt)
	}
	sort.Slice(arms, func(i, j int) bool { return arms[i].ID < arms[j].ID })
	raw, _ := json.Marshal([]any{m, arms, p.EvidenceDigest})
	return sha256.Sum256(append([]byte("kybern/workforce/legacy-roster/v1\x00"), raw...))
}

func legacyUTC(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// LockLegacyRoster serializes the bounded rehearsal with live Workforce writes,
// including historical relationships not covered by the current-user index.
// Read-only preflight never acquires this lock. The caller must use a transaction.
func LockLegacyRoster(ctx context.Context, tx database.Transaction) error {
	if tx == nil {
		return ErrUnavailable
	}
	_, err := tx.Exec(ctx, `LOCK TABLE workforce.members,workforce.arm_memberships IN SHARE ROW EXCLUSIVE MODE`)
	if err != nil {
		return ErrUnavailable
	}
	return nil
}

// CheckLegacyRosterMember verifies immutable initial intent while preserving all
// later lifecycle changes and newly added arms. Missing original rows fail closed.
func CheckLegacyRosterMember(ctx context.Context, tx database.Transaction, p LegacyRosterMember) (bool, error) {
	if tx == nil {
		return false, ErrUnavailable
	}
	if err := p.validate(); err != nil {
		return false, err
	}
	var digest []byte
	err := tx.QueryRow(ctx, `SELECT initial_digest FROM workforce.legacy_import_receipts WHERE member_id=$1::uuid`, p.Member.ID).Scan(&digest)
	if errors.Is(err, pgx.ErrNoRows) {
		exists, err := LegacyRelationshipExists(ctx, tx, p.Member.UserID, p.Member.ID)
		if err != nil {
			return false, err
		}
		if exists {
			return false, ErrConflict
		}
		return false, nil
	}
	if err != nil {
		return false, ErrUnavailable
	}
	expected := p.digest()
	if !bytes.Equal(digest, expected[:]) {
		return false, ErrConflict
	}
	var matches bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workforce.members WHERE id=$1::uuid AND identity_user_id=$2::uuid AND relationship_kind=$3 AND created_at=$4)`, p.Member.ID, p.Member.UserID, p.Member.Relationship, p.Member.CreatedAt.Truncate(time.Microsecond)).Scan(&matches); err != nil {
		return false, ErrUnavailable
	}
	if !matches {
		return false, ErrConflict
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM workforce.legacy_arm_import_receipts WHERE member_id=$1::uuid`, p.Member.ID).Scan(&count); err != nil {
		return false, ErrUnavailable
	}
	if count != len(p.Arms) {
		return false, ErrConflict
	}
	for _, a := range p.Arms {
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workforce.legacy_arm_import_receipts r JOIN workforce.arm_memberships a ON a.id=r.arm_membership_id WHERE r.member_id=$1::uuid AND a.member_id=$1::uuid AND a.id=$2::uuid AND a.arm=$3 AND a.created_at=$4)`, p.Member.ID, a.ID, a.Arm, a.CreatedAt.Truncate(time.Microsecond)).Scan(&matches); err != nil {
			return false, ErrUnavailable
		}
		if !matches {
			return false, ErrConflict
		}
	}
	return true, nil
}

// ImportLegacyRosterMember commits only through the caller's transaction, with
// its journal. No live creation events, invitation messages, or grants are emitted.
func ImportLegacyRosterMember(ctx context.Context, tx database.Transaction, p LegacyRosterMember) (bool, error) {
	replay, err := CheckLegacyRosterMember(ctx, tx, p)
	if err != nil || replay {
		return replay, err
	}
	m := p.Member
	if _, err := tx.Exec(ctx, `INSERT INTO workforce.members(id,identity_user_id,relationship_kind,status,status_changed_at,activated_at,suspended_at,ended_at,version,created_at,updated_at) VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,1,$9,$10)`, m.ID, m.UserID, m.Relationship, m.Status, m.StatusChangedAt, m.ActivatedAt, m.SuspendedAt, m.EndedAt, m.CreatedAt, m.UpdatedAt); err != nil {
		return false, repositoryError("import legacy member", err)
	}
	digest := p.digest()
	if _, err := tx.Exec(ctx, `INSERT INTO workforce.legacy_import_receipts(member_id,initial_digest) VALUES($1::uuid,$2)`, m.ID, digest[:]); err != nil {
		return false, ErrUnavailable
	}
	for _, a := range p.Arms {
		if _, err := tx.Exec(ctx, `INSERT INTO workforce.arm_memberships(id,member_id,arm,status,starts_at,scheduled_ends_at,ended_at,version,created_at,updated_at) VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,$7,1,$8,$9)`, a.ID, a.MemberID, a.Arm, a.Status, a.StartsAt, a.ScheduledEndsAt, a.EndedAt, a.CreatedAt, a.UpdatedAt); err != nil {
			return false, repositoryError("import legacy arm", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO workforce.legacy_arm_import_receipts(arm_membership_id,member_id) VALUES($1::uuid,$2::uuid)`, a.ID, m.ID); err != nil {
			return false, ErrUnavailable
		}
	}
	return false, nil
}
