package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

const ApplicantIdentityScope = "academy_applicant_identities"
const PermissionApplyApplicantIdentities = "identity.legacy_applicant.apply"

type ApplicantSourceRef struct {
	Table string `json:"table"`
	ID    string `json:"id"`
}

func (r ApplicantSourceRef) valid() bool {
	return (r.Table == "waitlist" || r.Table == "cohort_applications") && (migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: r.Table, SourceID: r.ID, TargetEntity: "auth.users"}).Validate() == nil
}
func (r ApplicantSourceRef) key() string { return r.Table + ":" + r.ID }

type ApplicantIdentityGroup struct {
	Disposition string               `json:"disposition"` // create_pending or hold
	Canonical   *ApplicantSourceRef  `json:"canonical,omitempty"`
	Sources     []ApplicantSourceRef `json:"sources"`
	EvidenceRef string               `json:"evidence_ref"`
	HoldReason  string               `json:"hold_reason,omitempty"`
}

type ApplicantIdentityReview struct {
	Config
	TargetSchemaVersion int                      `json:"target_schema_version"`
	ReviewedAt          time.Time                `json:"reviewed_at"`
	Groups              []ApplicantIdentityGroup `json:"groups"`
}
type VerifiedApplicantIdentities struct {
	config   ApplicantIdentityReview
	digest   [32]byte
	verified bool
}

func (ApplicantIdentityReview) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED APPLICANT IDENTITY REVIEW]")
}
func (VerifiedApplicantIdentities) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED VERIFIED APPLICANT IDENTITIES]")
}

func VerifyApplicantIdentities(raw, sig []byte, key ed25519.PublicKey, now time.Time) (VerifiedApplicantIdentities, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, raw, sig) || !uniqueFields(raw) {
		return VerifiedApplicantIdentities{}, ErrConfig
	}
	v := VerifiedApplicantIdentities{digest: sha256.Sum256(raw), verified: true}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&v.config) != nil || d.Decode(new(any)) != io.EOF || v.validate(now) != nil {
		return VerifiedApplicantIdentities{}, ErrConfig
	}
	return v, nil
}
func (v VerifiedApplicantIdentities) validate(now time.Time) error {
	c := v.config
	b := c.Config
	b.Scope = Scope
	if !v.verified || b.validate(now) != nil || c.Version != 1 || c.BatchSize != 0 || c.Scope != ApplicantIdentityScope || c.TargetSchemaVersion != AcademyApplyTargetVersion || !projectionDate(c.CutoverAt) || c.CutoverAt.After(now) || c.ReviewedAt.Before(c.CutoverAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || c.SourceRows < 1 || c.SourceRows > 1000 || len(c.Groups) < 1 || len(c.Groups) > 1000 {
		return ErrConfig
	}
	seen := map[string]bool{}
	for _, g := range c.Groups {
		if !validRosterEvidence(g.EvidenceRef) || len(g.Sources) == 0 || len(g.Sources) > 1000 {
			return ErrConfig
		}
		canonical := false
		for _, r := range g.Sources {
			if !r.valid() || seen[r.key()] {
				return ErrConfig
			}
			seen[r.key()] = true
			if g.Canonical != nil && r == *g.Canonical {
				canonical = true
			}
		}
		if g.Disposition == "create_pending" {
			if !canonical || g.HoldReason != "" {
				return ErrConfig
			}
		} else if g.Disposition == "hold" {
			if g.Canonical != nil || (g.HoldReason != "existing_identity" && g.HoldReason != "paid_or_ambiguous" && g.HoldReason != "invalid_source" && g.HoldReason != "review_required") {
				return ErrConfig
			}
		} else {
			return ErrConfig
		}
	}
	if int64(len(seen)) != c.SourceRows {
		return ErrConfig
	}
	return nil
}

type preparedApplicantIdentity struct {
	group ApplicantIdentityGroup
	email string
	id    string
}

// Require an explicit complete normalized-email group. Equal addresses are not
// automatic identity proof: the signed evidence attests the chosen grouping.
func prepareApplicantIdentities(c ApplicantIdentityReview, s pendingSource) ([]preparedApplicantIdentity, error) {
	out := []preparedApplicantIdentity{}
	selectedEmails := map[string]bool{}
	for _, g := range c.Groups {
		for _, r := range g.Sources {
			if _, ok := s.rows[r.key()]; !ok {
				return nil, ErrSource
			}
		}
		if g.Disposition == "hold" {
			continue
		}
		var email string
		refs := map[string]bool{}
		for _, r := range g.Sources {
			e, _, err := unpaidApplicant(c.Config, r.Table, r.ID, s)
			if err != nil || email != "" && email != e {
				return nil, ErrConflict
			}
			email = e
			refs[r.key()] = true
		}
		if selectedEmails[email] || len(s.accounts[email]) != 0 {
			return nil, ErrConflict
		}
		selectedEmails[email] = true
		for k, f := range s.rows {
			e, err := identity.NormalizeEmail(stringValue(f["email"]))
			if err == nil && e == email && !refs[k] {
				return nil, ErrConflict
			}
		}
		r := *g.Canonical
		out = append(out, preparedApplicantIdentity{g, email, financialEntityID(c.Config, "applicant-identity", r.Table, r.ID)})
	}
	return out, nil
}

type ApplicantIdentityReport struct {
	Status                string `json:"status"`
	Candidates            int64  `json:"candidates"`
	Created               int64  `json:"created"`
	Replayed              int64  `json:"replayed"`
	Mappings              int64  `json:"mappings"`
	Held                  int64  `json:"held"` // source rows, not groups
	TargetWritten         bool   `json:"target_written"`
	NotificationsSent     bool   `json:"notifications_sent"`
	FullMigrationComplete bool   `json:"full_migration_complete"`
}

func RunApplicantIdentities(ctx context.Context, v VerifiedApplicantIdentities, sourceURL, targetURL string, apply bool) (ApplicantIdentityReport, error) {
	blocked := ApplicantIdentityReport{Status: "blocked"}
	if v.validate(time.Now()) != nil {
		return blocked, ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	c := v.config
	conn, source, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return blocked, err
	}
	defer conn.Close(context.Background())
	defer source.Rollback(context.Background())
	s, snapshot, err := readPendingSource(ctx, source, name)
	if err != nil {
		return blocked, err
	}
	if name != c.SourceDatabase || !snapshot.matchesPin(c) || snapshot.Rows != c.SourceRows || snapshot.SHA256 != c.SourceSHA256 {
		return blocked, ErrSource
	}
	prepared, err := prepareApplicantIdentities(c, s)
	if err != nil {
		return blocked, err
	}
	report := ApplicantIdentityReport{Status: "validated", Candidates: int64(len(prepared))}
	for _, g := range c.Groups {
		if g.Disposition == "hold" {
			report.Held += int64(len(g.Sources))
		}
	}
	target, err := database.Open(ctx, targetURL)
	if err != nil {
		return blocked, ErrUnavailable
	}
	defer target.Close()
	err = target.WithinTransaction(ctx, func(tx database.Transaction) error {
		if !apply {
			if _, e := tx.Exec(ctx, `SET TRANSACTION READ ONLY`); e != nil {
				return ErrUnavailable
			}
		}
		if _, e := tx.Exec(ctx, `SET LOCAL lock_timeout='5s'; SET LOCAL statement_timeout='30s'`); e != nil {
			return ErrUnavailable
		}
		if apply {
			var locked bool
			if tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(730003,14)`).Scan(&locked) != nil {
				return ErrUnavailable
			}
			if !locked {
				return ErrBusy
			}
			// Role reads first exclude role writers before taking the user write
			// lock; do not upgrade a previously shared auth.users lock to insert.
			if _, e := tx.Exec(ctx, `LOCK TABLE auth.role_assignments,auth.roles,auth.role_permissions,auth.permissions IN SHARE MODE; LOCK TABLE auth.users IN SHARE ROW EXCLUSIVE MODE; LOCK TABLE shared.legacy_id_mappings IN SHARE ROW EXCLUSIVE MODE`); e != nil {
				return ErrUnavailable
			}
		}
		for _, permission := range []string{identity.PermissionImportLegacyPrincipals, PermissionApplyApplicantIdentities} {
			if e := checkTargetPermission(ctx, tx, c.Config, permission); e != nil {
				return e
			}
		}
		journal := migration.NewImportJournal(tx)
		registry := migration.NewLegacyIDRepository(tx)
		progress := migration.ImportProgress{}
		createdAt := time.Now().UTC().Truncate(time.Microsecond)
		if apply {
			var e error
			progress, e = journal.Start(ctx, migration.ImportIntent{RunID: c.RunID, Scope: ApplicantIdentityScope, Digest: v.digest, SourceRows: c.SourceRows, BatchSize: int(c.SourceRows)})
			if e != nil {
				return journalError(e)
			}
			if progress.Processed != 0 && !progress.Completed {
				return ErrConflict
			}
			if tx.QueryRow(ctx, `SELECT created_at FROM shared.import_runs WHERE id=$1::uuid`, c.RunID).Scan(&createdAt) != nil {
				return ErrUnavailable
			}
		}
		var selectedRows int64
		for _, p := range prepared {
			u, e := identity.NewUser(identity.UserID(p.id), p.email, createdAt)
			if e != nil {
				return ErrConflict
			}
			principal := identity.LegacyPrincipal{User: u}
			if !apply {
				var exists bool
				if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.users WHERE id=$1::uuid OR normalized_email=$2)`, p.id, p.email).Scan(&exists) != nil {
					return ErrUnavailable
				}
				if exists {
					return ErrConflict
				}
			} else if progress.Completed {
				ok, e := identity.CheckLegacyPrincipal(ctx, tx, principal)
				if e != nil || !ok {
					return ErrConflict
				}
				report.Replayed++
			} else {
				replay, e := identity.ImportLegacyPrincipal(ctx, tx, principal)
				if e != nil || replay {
					return ErrConflict
				}
				report.Created++
			}
			for _, ref := range p.group.Sources {
				method := migration.LegacyIDMappingAlias
				if ref == *p.group.Canonical {
					method = migration.LegacyIDMappingGenerated
				}
				m := migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: ref.Table, SourceID: ref.ID, TargetEntity: "auth.users"}, TargetID: p.id, Method: method, CreatedByRunID: c.RunID}
				if !apply {
					if _, e := registry.Lookup(ctx, m.Key); e == nil {
						return ErrConflict
					} else if !errors.Is(e, migration.ErrLegacyIDMappingNotFound) {
						return ErrUnavailable
					}
				} else if progress.Completed {
					stored, e := registry.Lookup(ctx, m.Key)
					if e != nil || stored.LegacyIDMappingRequest != m {
						return ErrConflict
					}
				} else {
					stored, e := registry.Resolve(ctx, m)
					if e != nil || stored.Replayed {
						return ErrConflict
					}
				}
				selectedRows++
				report.Mappings++
			}
		}
		if apply && !progress.Completed {
			if _, e := journal.Advance(ctx, c.RunID, progress, selectedRows, report.Held); e != nil {
				return journalError(e)
			}
			if e := journal.Complete(ctx, c.RunID); e != nil {
				return journalError(e)
			}
			report.TargetWritten = true
		}
		for _, permission := range []string{identity.PermissionImportLegacyPrincipals, PermissionApplyApplicantIdentities} {
			if e := checkTargetPermission(ctx, tx, c.Config, permission); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return blocked, safeError(ctx, err)
	}
	if apply {
		report.Status = "applicant_identities_provisioned"
		if !report.TargetWritten {
			report.Status = "applicant_identities_replayed"
		}
	}
	return report, nil
}
