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

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

const FinancialEvidenceScope = "financial_payment_evidence_review"
const MaxFinancialEvidenceBytes = 16 * 1024 * 1024

type FinancialEvidenceReview struct {
	Config
	ReviewedAt     time.Time `json:"reviewed_at"`
	EvidenceSHA256 string    `json:"evidence_sha256"`
}
type FinancialEvidenceDocument struct {
	Version int                             `json:"version"`
	Scope   string                          `json:"scope"`
	Rows    []billing.LegacyPaymentEvidence `json:"rows"`
}
type VerifiedFinancialEvidenceReview struct {
	reviewKeySHA256 [32]byte
	reviewSHA256    string
	config          FinancialEvidenceReview
	evidence        FinancialEvidenceDocument
	verified        bool
}

func VerifyFinancialEvidenceReview(raw, signature []byte, key ed25519.PublicKey, evidence []byte, now time.Time) (VerifiedFinancialEvidenceReview, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(evidence) == 0 || len(evidence) > MaxFinancialEvidenceBytes || len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, raw, signature) || !uniqueFields(raw) || !uniqueFields(evidence) {
		return VerifiedFinancialEvidenceReview{}, ErrConfig
	}
	decode := func(raw []byte, target any) bool {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		return d.Decode(target) == nil && d.Decode(new(any)) == io.EOF
	}
	var c FinancialEvidenceReview
	var document FinancialEvidenceDocument
	digest := sha256.Sum256(evidence)
	if !decode(raw, &c) || !decode(evidence, &document) || c.validate(now) != nil || c.EvidenceSHA256 != hex.EncodeToString(digest[:]) || document.Version != c.Version || document.Scope != "normalized_legacy_payment_evidence" || int64(len(document.Rows)) != c.SourceRows {
		return VerifiedFinancialEvidenceReview{}, ErrConfig
	}
	// Version 1 keeps its exact original field contract. Even explicit null may
	// not smuggle a new fee decision into an old-scope approval.
	var fields struct {
		Rows []map[string]json.RawMessage `json:"rows"`
	}
	if json.Unmarshal(evidence, &fields) != nil {
		return VerifiedFinancialEvidenceReview{}, ErrConfig
	}
	for i, row := range document.Rows {
		if !validRosterEvidence(row.EvidenceRef) {
			return VerifiedFinancialEvidenceReview{}, ErrConfig
		}
		if document.Version == 1 {
			if _, ok := fields.Rows[i]["fee_minor"]; ok {
				return VerifiedFinancialEvidenceReview{}, ErrConfig
			}
			if _, ok := fields.Rows[i]["fee_evidence_ref"]; ok {
				return VerifiedFinancialEvidenceReview{}, ErrConfig
			}
		} else if row.FeeMinor == nil || !validRosterEvidence(row.FeeEvidenceRef) || *row.FeeMinor < 0 || *row.FeeMinor > row.AmountMinor {
			return VerifiedFinancialEvidenceReview{}, ErrConfig
		}
		email, e := identity.NormalizeEmail(row.PayerEmailKey)
		if e != nil {
			return VerifiedFinancialEvidenceReview{}, ErrConfig
		}
		document.Rows[i].PayerEmailKey = email
	}
	reviewDigest := sha256.Sum256(raw)
	return VerifiedFinancialEvidenceReview{reviewKeySHA256: sha256.Sum256(key), reviewSHA256: hex.EncodeToString(reviewDigest[:]), config: c, evidence: document, verified: true}, nil
}

func (c FinancialEvidenceReview) validate(now time.Time) error {
	b := c.Config
	b.Scope = Scope
	b.Version = 1 // Evidence versions are not shared import batching versions.
	d, e := hex.DecodeString(c.EvidenceSHA256)
	if b.validate(now) != nil || (c.Version != 1 && c.Version != 2) || c.BatchSize != 0 || c.Scope != FinancialEvidenceScope || c.SourceRows < 1 || c.SourceRows > 20000 || c.CutoverAt.After(now) || !c.ReviewedAt.After(c.CutoverAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || e != nil || len(d) != 32 || hex.EncodeToString(d) != c.EvidenceSHA256 {
		return ErrConfig
	}
	return nil
}

type FinancialEvidenceReport struct {
	RunID                        string `json:"run_id"`
	Status                       string `json:"status"`
	PaystackPayments             int    `json:"paystack_payments"`
	ManualPayments               int    `json:"manual_payments"`
	InstallmentEvidenceRequired  int64  `json:"installment_evidence_required"`
	PaymentEvidenceValidated     bool   `json:"payment_evidence_validated"`
	PaymentFeesReviewed          int    `json:"payment_fees_reviewed"`
	PaymentFeesUnknown           int    `json:"payment_fees_unknown"`
	FeeEvidenceValidated         bool   `json:"fee_evidence_validated"`
	ExternalAuthenticityVerified bool   `json:"external_authenticity_verified"`
	ReviewedTuitionVerified      bool   `json:"reviewed_tuition_verified"`
	TargetCompared               bool   `json:"target_compared"`
	FinanciallyReconciled        bool   `json:"financially_reconciled"`
	TargetWritten                bool   `json:"target_written"`
	FullMigrationComplete        bool   `json:"full_migration_complete"`
}

func ValidateFinancialEvidenceReview(ctx context.Context, v VerifiedFinancialEvidenceReview, sourceURL, targetURL string) (FinancialEvidenceReport, error) {
	r := FinancialEvidenceReport{Status: "blocked"}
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
	if s.Snapshot.Database != c.SourceDatabase || s.Snapshot.Rows != c.SourceRows || s.Snapshot.SHA256 != c.SourceSHA256 {
		return r, ErrSource
	}
	counts, e := billing.ValidateLegacyPaymentEvidence(source, v.evidence.Rows, c.CutoverAt)
	if e != nil {
		return r, e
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
		for _, p := range []string{identity.PermissionImportLegacyPrincipals, billing.PermissionRecordManualPayment} {
			if e := checkTargetPermission(ctx, tx, c.Config, p); e != nil {
				return e
			}
		}
		return c.validate(time.Now())
	})
	if e != nil {
		return r, safeError(ctx, e)
	}
	r.Status = "payment_evidence_validated_read_only"
	r.PaystackPayments = counts.PaystackPayments
	r.ManualPayments = counts.ManualPayments
	r.InstallmentEvidenceRequired = s.Reasons["installment_lock_evidence_required"]
	r.PaymentEvidenceValidated = true
	r.PaymentFeesReviewed, r.PaymentFeesUnknown = counts.FeesReviewed, counts.FeesUnknown
	r.FeeEvidenceValidated = c.Version == 2 && counts.FeesUnknown == 0
	return r, nil
}
