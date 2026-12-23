package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

const FinancialTuitionScope = "financial_historical_tuition_review"

type FinancialTuitionReview struct {
	Config
	ReviewedAt             time.Time                       `json:"reviewed_at"`
	EnrollmentSourceRows   int64                           `json:"enrollment_source_rows"`
	EnrollmentSourceSHA256 string                          `json:"enrollment_source_sha256"`
	Students               []billing.LegacyTuitionDecision `json:"students"`
}
type VerifiedFinancialTuitionReview struct {
	reviewKeySHA256 [32]byte
	reviewSHA256    string
	config          FinancialTuitionReview
	verified        bool
}

func VerifyFinancialTuitionReview(raw, signature []byte, key ed25519.PublicKey, now time.Time) (VerifiedFinancialTuitionReview, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, raw, signature) || !uniqueFields(raw) {
		return VerifiedFinancialTuitionReview{}, ErrConfig
	}
	var c FinancialTuitionReview
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || c.validate(now) != nil {
		return VerifiedFinancialTuitionReview{}, ErrConfig
	}
	digest := sha256.Sum256(raw)
	return VerifiedFinancialTuitionReview{reviewKeySHA256: sha256.Sum256(key), reviewSHA256: hex.EncodeToString(digest[:]), config: c, verified: true}, nil
}
func (c FinancialTuitionReview) validate(now time.Time) error {
	b := c.Config
	b.Scope = Scope
	digest, e := hex.DecodeString(c.EnrollmentSourceSHA256)
	if b.validate(now) != nil || c.Scope != FinancialTuitionScope || c.Version != 1 || c.BatchSize != 0 || c.SourceRows > 20000 || c.CutoverAt.After(now) || !c.ReviewedAt.After(c.CutoverAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || c.EnrollmentSourceRows < 1 || c.EnrollmentSourceRows > 10000 || int64(len(c.Students)) != c.EnrollmentSourceRows || e != nil || len(digest) != 32 || hex.EncodeToString(digest) != c.EnrollmentSourceSHA256 {
		return ErrConfig
	}
	seen, destinations := map[string]bool{}, map[string]bool{}
	for _, d := range c.Students {
		if !canonicalUUID(d.SourceID) || seen[d.SourceID] || !validRosterEvidence(d.EvidenceRef) {
			return ErrConfig
		}
		seen[d.SourceID] = true
		switch d.Disposition {
		case "hold":
			if d.TuitionAmountMinor != nil || d.CatalogueAmountMinor != nil || d.Currency != "" || d.PriceBasis != "" || d.HistoricalPriceEvidenceRef != "" || d.UserID != "" || d.CourseID != "" {
				return ErrConfig
			}
			switch d.HoldReason {
			case "historical_price_unresolved", "mapping_unresolved", "source_state_unresolved":
			default:
				return ErrConfig
			}
		case "candidate":
			if !canonicalUUID(d.UserID) || !canonicalUUID(d.CourseID) || d.TuitionAmountMinor == nil || *d.TuitionAmountMinor <= 0 || d.CatalogueAmountMinor == nil || *d.CatalogueAmountMinor < 0 || d.Currency != billing.CurrencyNGN || d.HoldReason != "" {
				return ErrConfig
			}
			if d.PriceBasis == "catalogue" {
				if *d.TuitionAmountMinor != *d.CatalogueAmountMinor || d.HistoricalPriceEvidenceRef != "" {
					return ErrConfig
				}
			} else if d.PriceBasis == "historical" {
				if *d.TuitionAmountMinor == *d.CatalogueAmountMinor || !validRosterEvidence(d.HistoricalPriceEvidenceRef) {
					return ErrConfig
				}
			} else {
				return ErrConfig
			}
			key := d.UserID + ":" + d.CourseID
			if destinations[key] {
				return ErrConfig
			}
			destinations[key] = true
		default:
			return ErrConfig
		}
	}
	return nil
}

type FinancialTuitionReport struct {
	RunID                       string `json:"run_id"`
	Status                      string `json:"status"`
	Students                    int    `json:"students"`
	Candidates                  int    `json:"candidates"`
	Held                        int    `json:"held"`
	HistoricalPrices            int    `json:"historical_prices"`
	OutstandingBalances         int    `json:"outstanding_balances"`
	InstallmentEvidenceRequired int64  `json:"installment_evidence_required"`
	TuitionReviewValidated      bool   `json:"tuition_review_validated"`
	AllStudentTuitionValidated  bool   `json:"all_student_tuition_validated"`
	PaymentEvidenceValidated    bool   `json:"payment_evidence_validated"`
	ObligationsVerified         bool   `json:"obligations_verified"`
	TargetCompared              bool   `json:"target_compared"`
	FinanciallyReconciled       bool   `json:"financially_reconciled"`
	TargetWritten               bool   `json:"target_written"`
	FullMigrationComplete       bool   `json:"full_migration_complete"`
}

func ValidateFinancialTuitionReview(ctx context.Context, v VerifiedFinancialTuitionReview, sourceURL, targetURL string) (FinancialTuitionReport, error) {
	return validateFinancialTuitionReview(ctx, v, nil, sourceURL, targetURL)
}

// ValidateFinancialTuitionReviewWithReferenceReview validates the historical
// tuition proposal against the same signed economic-payment selection used by
// payment evidence and financial planning. Standalone tuition review remains
// strict and does not accept an implicit duplicate disposition.
func ValidateFinancialTuitionReviewWithReferenceReview(ctx context.Context, v VerifiedFinancialTuitionReview, reference VerifiedFinancialReferenceReview, sourceURL, targetURL string) (FinancialTuitionReport, error) {
	return validateFinancialTuitionReview(ctx, v, &reference, sourceURL, targetURL)
}

func validateFinancialTuitionReview(ctx context.Context, v VerifiedFinancialTuitionReview, reference *VerifiedFinancialReferenceReview, sourceURL, targetURL string) (FinancialTuitionReport, error) {
	r := FinancialTuitionReport{Status: "blocked"}
	c := v.config
	if !v.verified || c.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	r.RunID = c.RunID
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var source billing.LegacyFinancialSource
	s, e := inspectFinancialSource(ctx, sourceURL, c.CutoverAt, func(input billing.LegacyFinancialSource) { source = input })
	if e != nil {
		return r, e
	}
	if !s.Snapshot.matchesPin(c) || s.Snapshot.Database != c.SourceDatabase || s.Snapshot.Rows != c.SourceRows || s.Snapshot.SHA256 != c.SourceSHA256 {
		return r, ErrSource
	}
	students := map[string]enrollmentSourceStudent{}
	enrollment, e := inspectAcademyEnrollmentRows(ctx, sourceURL, c.CutoverAt, func(row enrollmentSourceStudent) {
		if row.ID != nil {
			students[*row.ID] = row
		}
	})
	if e != nil {
		return r, e
	}
	if !enrollment.Snapshot.matchesPin(c) || enrollment.Snapshot.Database != c.SourceDatabase || enrollment.Snapshot.Rows != c.EnrollmentSourceRows || enrollment.Snapshot.SHA256 != c.EnrollmentSourceSHA256 {
		return r, ErrSource
	}
	var counts billing.LegacyTuitionCounts
	if reference == nil {
		counts, e = billing.ValidateLegacyTuition(source, c.Students, c.CutoverAt)
	} else {
		if !reference.verified || reference.config.validate(time.Now()) != nil || !sameFinancialSnapshot(c.Config, reference.config.Config) || reference.reviewKeySHA256 != v.reviewKeySHA256 {
			return r, ErrConfig
		}
		excluded, reviewed, selectionErr := financialReferenceSelection(source, *reference, true)
		if selectionErr != nil {
			return r, selectionErr
		}
		counts, e = billing.ValidateLegacyTuitionWithReferenceReview(source, c.Students, c.CutoverAt, excluded, reviewed)
	}
	if e != nil {
		return r, e
	}
	if len(students) != len(source.Students) {
		return r, ErrSource
	}
	for _, decision := range c.Students {
		if _, ok := students[decision.SourceID]; !ok {
			return r, ErrSource
		}
	}
	if targetURL == "" {
		return r, ErrTarget
	}
	db, e := database.Open(ctx, targetURL)
	if e != nil {
		return r, ErrUnavailable
	}
	defer db.Close()
	e = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, e := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY; SET LOCAL statement_timeout='10s'`); e != nil {
			return ErrUnavailable
		}
		for _, p := range []string{identity.PermissionImportLegacyPrincipals, billing.PermissionRecordManualPayment, academy.PermissionCourseAdminister} {
			if e := checkTargetPermission(ctx, tx, c.Config, p); e != nil {
				return e
			}
		}
		registry := migration.NewLegacyIDRepository(tx)
		lookup := func(entity, id, target, expected string) (migration.LegacyIDMapping, error) {
			m, e := registry.Lookup(ctx, migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: entity, SourceID: id, TargetEntity: target})
			if e != nil || expected != "" && m.TargetID != expected {
				return m, ErrTarget
			}
			return m, nil
		}
		for _, d := range c.Students {
			if d.Disposition == "hold" {
				continue
			}
			row, ok := students[d.SourceID]
			if !ok || !row.cohortPresent || !canonicalLegacyInteger(row.CohortID) || row.CreatedAt == nil || row.CreatedAt.IsZero() || row.CreatedAt.After(c.CutoverAt) {
				return ErrSource
			}
			if _, e := lookup("students", d.SourceID, "auth.users", d.UserID); e != nil {
				return e
			}
			cohort, e := lookup("cohorts", *row.CohortID, "academy.cohorts", "")
			if e != nil {
				return e
			}
			course, e := lookup("cohorts", *row.CohortID, "academy.courses", d.CourseID)
			if e != nil {
				return e
			}
			if cohort.CreatedByRunID != course.CreatedByRunID {
				return ErrTarget
			}
			imported, _, e := identity.InspectLegacySubject(ctx, tx, identity.UserID(d.UserID))
			if e != nil {
				return ErrUnavailable
			}
			if !imported {
				return ErrTarget
			}
			present, conflict, e := academy.InspectLegacyEnrollmentDestination(ctx, tx, academy.CohortID(cohort.TargetID), academy.CourseID(course.TargetID), academy.UserID(d.UserID))
			if e != nil {
				return ErrUnavailable
			}
			if !present || conflict {
				return ErrConflict
			}
			amount, e := academy.InspectLegacyCourseTuition(ctx, tx, academy.CohortID(cohort.TargetID), academy.CourseID(course.TargetID))
			if e != nil {
				return ErrUnavailable
			}
			if amount != *d.CatalogueAmountMinor {
				return ErrTarget
			}
		}
		return c.validate(time.Now())
	})
	if e != nil {
		return r, safeError(ctx, e)
	}
	r.Status = "tuition_review_validated_read_only"
	r.Students = len(c.Students)
	r.Candidates = counts.Candidates
	r.Held = counts.Held
	r.HistoricalPrices = counts.HistoricalPrices
	r.OutstandingBalances = counts.OutstandingBalances
	r.InstallmentEvidenceRequired = s.Reasons["installment_lock_evidence_required"]
	r.TuitionReviewValidated = true
	r.AllStudentTuitionValidated = counts.Held == 0
	return r, nil
}
