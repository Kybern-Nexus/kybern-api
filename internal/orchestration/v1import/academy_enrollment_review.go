package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

const AcademyEnrollmentReviewScope = "academy_enrollment_review"

type AcademyEnrollmentReview struct {
	Config
	ReviewedAt time.Time                   `json:"reviewed_at"`
	Students   []AcademyEnrollmentDecision `json:"students"`
}

// Candidate is a proposed destination, not approval of payment or live access.
// Hold records an unresolved student without inventing a destination or state.
type AcademyEnrollmentDecision struct {
	SourceID    string                      `json:"source_id"`
	EvidenceRef string                      `json:"evidence_ref"`
	Disposition string                      `json:"disposition"`
	HoldReason  string                      `json:"hold_reason,omitempty"`
	UserID      string                      `json:"user_id,omitempty"`
	CourseID    string                      `json:"course_id,omitempty"`
	Status      academy.EnrollmentStatus    `json:"status,omitempty"`
	CohortID    string                      `json:"cohort_id,omitempty"`
	Lifecycle   *AcademyEnrollmentLifecycle `json:"lifecycle,omitempty"`
}

func (AcademyEnrollmentReview) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED ACADEMY ENROLLMENT REVIEW]")
}
func (AcademyEnrollmentDecision) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED ACADEMY ENROLLMENT DECISION]")
}
func (VerifiedAcademyEnrollmentReview) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED VERIFIED ACADEMY ENROLLMENT REVIEW]")
}

type VerifiedAcademyEnrollmentReview struct {
	config          AcademyEnrollmentReview
	verified        bool
	reviewKeySHA256 [32]byte
	reviewSHA256    string
}

func VerifyAcademyEnrollmentReview(raw, signature []byte, key ed25519.PublicKey, now time.Time) (VerifiedAcademyEnrollmentReview, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, raw, signature) || !uniqueFields(raw) {
		return VerifiedAcademyEnrollmentReview{}, ErrConfig
	}
	var c AcademyEnrollmentReview
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || c.validate(now) != nil {
		return VerifiedAcademyEnrollmentReview{}, ErrConfig
	}
	if c.Version == 1 {
		var fields struct {
			Students []map[string]json.RawMessage `json:"students"`
		}
		if json.Unmarshal(raw, &fields) != nil {
			return VerifiedAcademyEnrollmentReview{}, ErrConfig
		}
		for _, row := range fields.Students {
			for _, key := range []string{"cohort_id", "lifecycle"} {
				if _, ok := row[key]; ok {
					return VerifiedAcademyEnrollmentReview{}, ErrConfig
				}
			}
		}
	}
	digest := sha256.Sum256(raw)
	return VerifiedAcademyEnrollmentReview{config: c, verified: true, reviewKeySHA256: sha256.Sum256(key), reviewSHA256: hex.EncodeToString(digest[:])}, nil
}

func (c AcademyEnrollmentReview) validate(now time.Time) error {
	b := c.Config
	b.Scope = Scope
	b.Version = 1 // Review versions are independent of shared import batching.
	if b.validate(now) != nil || c.Scope != AcademyEnrollmentReviewScope || (c.Version != 1 && c.Version != 2) || c.BatchSize != 0 || c.CutoverAt.After(now) || !c.ReviewedAt.After(c.CutoverAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || len(c.Students) < 1 || len(c.Students) > 10000 || int64(len(c.Students)) != c.SourceRows {
		return ErrConfig
	}
	seen, destinations := map[string]bool{}, map[string]bool{}
	for _, v := range c.Students {
		if !canonicalUUID(v.SourceID) || seen[v.SourceID] || !validRosterEvidence(v.EvidenceRef) {
			return ErrConfig
		}
		seen[v.SourceID] = true
		switch v.Disposition {
		case "candidate":
			if !canonicalUUID(v.UserID) || !canonicalUUID(v.CourseID) || v.HoldReason != "" || (v.Status != academy.EnrollmentStatusActive && v.Status != academy.EnrollmentStatusSuspended && v.Status != academy.EnrollmentStatusDisqualified) {
				return ErrConfig
			}
			if c.Version == 1 {
				if v.CohortID != "" || v.Lifecycle != nil {
					return ErrConfig
				}
			} else if !canonicalUUID(v.CohortID) || validateAcademyLifecycle(v, c.CutoverAt) != nil {
				return ErrConfig
			}
			key := v.UserID + ":" + v.CourseID
			if destinations[key] {
				return ErrConfig
			}
			destinations[key] = true
		case "hold":
			if v.UserID != "" || v.CourseID != "" || v.Status != "" || v.CohortID != "" || v.Lifecycle != nil {
				return ErrConfig
			}
			switch v.HoldReason {
			case "source_state_unresolved", "mapping_unresolved", "financial_evidence_pending", "duplicate_enrollment", "lifecycle_evidence_pending":
			default:
				return ErrConfig
			}
		default:
			return ErrConfig
		}
	}
	return nil
}

type AcademyEnrollmentReviewReport struct {
	RunID                      string           `json:"run_id"`
	Status                     string           `json:"status"`
	Students                   int              `json:"students"`
	Candidates                 int              `json:"candidates"`
	Held                       int              `json:"held"`
	Active                     int              `json:"active"`
	Suspended                  int              `json:"suspended"`
	Disqualified               int              `json:"disqualified"`
	IdentityActivationEligible int              `json:"identity_activation_eligible"`
	FinancialReviewRequired    int              `json:"financial_review_required"`
	SourceReasons              map[string]int64 `json:"source_reasons"`
	ReviewValidated            bool             `json:"review_validated"`
	LifecycleEvidenceReviewed  int              `json:"lifecycle_evidence_reviewed"`
	EnrollmentImportReady      bool             `json:"enrollment_import_ready"`
	BillingReconciled          bool             `json:"billing_reconciled"`
	StudentRolesAssigned       bool             `json:"student_roles_assigned"`
	TargetWritten              bool             `json:"target_written"`
	FullMigrationComplete      bool             `json:"full_migration_complete"`
}

func ValidateAcademyEnrollmentReview(ctx context.Context, v VerifiedAcademyEnrollmentReview, sourceURL, targetURL string) (AcademyEnrollmentReviewReport, error) {
	r := AcademyEnrollmentReviewReport{Status: "blocked"}
	c := v.config
	if !v.verified || c.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	r.RunID = c.RunID
	students := map[string]enrollmentSourceStudent{}
	s, e := inspectAcademyEnrollmentRows(ctx, sourceURL, c.CutoverAt, func(row enrollmentSourceStudent) { students[*row.ID] = row })
	if e != nil {
		return r, e
	}
	if !s.Snapshot.matchesPin(c) || s.Snapshot.Database != c.SourceDatabase || s.Snapshot.Rows != c.SourceRows || s.Snapshot.SHA256 != c.SourceSHA256 {
		return r, ErrSource
	}
	for _, decision := range c.Students {
		student, ok := students[decision.SourceID]
		if !ok {
			return r, ErrSource
		}
		if decision.Disposition == "candidate" && !enrollmentCandidateMatchesSource(student, decision, c.CutoverAt) {
			return r, ErrSource
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if targetURL == "" {
		return r, ErrTarget
	}
	db, e := database.Open(ctx, targetURL)
	if e != nil {
		return r, ErrUnavailable
	}
	defer db.Close()
	eligible := 0
	e = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, e := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY; SET LOCAL statement_timeout='10s'`); e != nil {
			return ErrUnavailable
		}
		for _, p := range []string{identity.PermissionImportLegacyPrincipals, academy.PermissionEnrollmentAdminister, academy.PermissionCohortAdminister} {
			if e := checkTargetPermission(ctx, tx, c.Config, p); e != nil {
				return e
			}
		}
		registry := migration.NewLegacyIDRepository(tx)
		lookup := func(entity, source, target, expected string) (migration.LegacyIDMapping, error) {
			m, e := registry.Lookup(ctx, migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: entity, SourceID: source, TargetEntity: target})
			if e != nil || expected != "" && m.TargetID != expected {
				return m, ErrTarget
			}
			return m, nil
		}
		for _, decision := range c.Students {
			if decision.Disposition == "hold" {
				continue
			}
			student := students[decision.SourceID]
			if _, e := lookup("students", decision.SourceID, "auth.users", decision.UserID); e != nil {
				return e
			}
			cohort, e := lookup("cohorts", *student.CohortID, "academy.cohorts", "")
			if e != nil {
				return e
			}
			course, e := lookup("cohorts", *student.CohortID, "academy.courses", decision.CourseID)
			if e != nil {
				return e
			}
			if cohort.CreatedByRunID != course.CreatedByRunID {
				return ErrTarget
			}
			if c.Version == 2 && cohort.TargetID != decision.CohortID {
				return ErrTarget
			}
			imported, activation, e := identity.InspectLegacySubject(ctx, tx, identity.UserID(decision.UserID))
			if e != nil {
				return ErrUnavailable
			}
			if !imported {
				return ErrTarget
			}
			present, conflict, e := academy.InspectLegacyEnrollmentDestination(ctx, tx, academy.CohortID(cohort.TargetID), academy.CourseID(course.TargetID), academy.UserID(decision.UserID))
			if e != nil {
				return ErrUnavailable
			}
			if !present || conflict {
				return ErrConflict
			}
			if activation {
				eligible++
			}
		}
		return c.validate(time.Now())
	})
	if e != nil {
		return r, safeError(ctx, e)
	}
	r.Status = "enrollment_review_validated_read_only"
	r.Students = len(c.Students)
	r.SourceReasons = s.Reasons
	r.IdentityActivationEligible = eligible
	r.ReviewValidated = true
	for _, decision := range c.Students {
		if decision.Disposition == "hold" {
			r.Held++
			continue
		}
		r.Candidates++
		if c.Version == 2 {
			r.LifecycleEvidenceReviewed++
		}
		switch decision.Status {
		case academy.EnrollmentStatusActive:
			r.Active++
		case academy.EnrollmentStatusSuspended:
			r.Suspended++
		case academy.EnrollmentStatusDisqualified:
			r.Disqualified++
		}
	}
	r.FinancialReviewRequired = r.Candidates
	return r, nil
}

func enrollmentCandidateMatchesSource(s enrollmentSourceStudent, d AcademyEnrollmentDecision, cutover time.Time) bool {
	if !s.cohortPresent || !canonicalLegacyInteger(s.CohortID) || s.CreatedAt == nil || s.CreatedAt.IsZero() || s.CreatedAt.After(cutover) {
		return false
	}
	status := strings.ToLower(strings.TrimSpace(stringValue(s.Status)))
	lock := strings.ToLower(strings.TrimSpace(stringValue(s.ManuallyLocked)))
	// Null lock evidence needs review rather than assuming unlocked access.
	if lock != "true" && lock != "false" {
		return false
	}
	if status == "disqualified" {
		return d.Status == academy.EnrollmentStatusDisqualified
	}
	if status != "active" && status != "suspended" {
		return false
	}
	if status == "suspended" || lock == "true" {
		return d.Status == academy.EnrollmentStatusSuspended
	}
	return d.Status == academy.EnrollmentStatusActive
}
