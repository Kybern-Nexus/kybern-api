package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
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
	ReviewedAt            time.Time `json:"reviewed_at"`
	EvidenceSHA256        string    `json:"evidence_sha256"`
	ReferenceReviewSHA256 string    `json:"reference_review_sha256,omitempty"`
}
type FinancialEvidenceDocument struct {
	Version            int                             `json:"version"`
	Scope              string                          `json:"scope"`
	Rows               []billing.LegacyPaymentEvidence `json:"rows"`
	ReferenceReview    string                          `json:"reference_review,omitempty"`
	ReferenceSignature string                          `json:"reference_signature,omitempty"`
}
type VerifiedFinancialEvidenceReview struct {
	reviewKeySHA256 [32]byte
	reviewSHA256    string
	config          FinancialEvidenceReview
	evidence        FinancialEvidenceDocument
	referenceReview VerifiedFinancialReferenceReview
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
	if !decode(raw, &c) || !decode(evidence, &document) || c.validate(now) != nil || c.EvidenceSHA256 != hex.EncodeToString(digest[:]) || document.Version != c.Version || document.Scope != "normalized_legacy_payment_evidence" || (document.Version < 3 && int64(len(document.Rows)) != c.SourceRows) || (document.Version >= 3 && int64(len(document.Rows)) > c.SourceRows) {
		return VerifiedFinancialEvidenceReview{}, ErrConfig
	}
	var referenceReview VerifiedFinancialReferenceReview
	if document.Version >= 3 {
		signature, err := base64.StdEncoding.DecodeString(document.ReferenceSignature)
		referenceRaw, rawErr := base64.StdEncoding.DecodeString(document.ReferenceReview)
		if err != nil || rawErr != nil || len(referenceRaw) == 0 {
			return VerifiedFinancialEvidenceReview{}, ErrConfig
		}
		referenceReview, err = VerifyFinancialReferenceReview(referenceRaw, signature, key, now)
		if err != nil || !sameFinancialSnapshot(c.Config, referenceReview.config.Config) || referenceReview.reviewKeySHA256 != sha256.Sum256(key) {
			return VerifiedFinancialEvidenceReview{}, ErrConfig
		}
		referenceDigest := sha256.Sum256(referenceRaw)
		if c.ReferenceReviewSHA256 != hex.EncodeToString(referenceDigest[:]) || !c.ReviewedAt.After(referenceReview.config.ReviewedAt) {
			return VerifiedFinancialEvidenceReview{}, ErrConfig
		}
	} else if document.ReferenceReview != "" || document.ReferenceSignature != "" || c.ReferenceReviewSHA256 != "" {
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
		if document.Version < 4 {
			for _, field := range []string{"evidence_sha256", "evidence_record_ref", "fee_evidence_sha256", "fee_record_ref"} {
				if _, ok := fields.Rows[i][field]; ok {
					return VerifiedFinancialEvidenceReview{}, ErrConfig
				}
			}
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
		if document.Version == 4 && (!validEvidenceArtifactBinding(row.EvidenceSHA256, row.EvidenceRecordRef) || !validEvidenceArtifactBinding(row.FeeEvidenceSHA256, row.FeeRecordRef)) {
			return VerifiedFinancialEvidenceReview{}, ErrConfig
		}
		email, e := identity.NormalizeEmail(row.PayerEmailKey)
		if e != nil {
			return VerifiedFinancialEvidenceReview{}, ErrConfig
		}
		document.Rows[i].PayerEmailKey = email
	}
	reviewDigest := sha256.Sum256(raw)
	return VerifiedFinancialEvidenceReview{reviewKeySHA256: sha256.Sum256(key), reviewSHA256: hex.EncodeToString(reviewDigest[:]), config: c, evidence: document, referenceReview: referenceReview, verified: true}, nil
}

func (c FinancialEvidenceReview) validate(now time.Time) error {
	b := c.Config
	b.Scope = Scope
	b.Version = 1 // Evidence versions are not shared import batching versions.
	d, e := hex.DecodeString(c.EvidenceSHA256)
	refDigest, refErr := hex.DecodeString(c.ReferenceReviewSHA256)
	if b.validate(now) != nil || (c.Version < 1 || c.Version > 4) || c.BatchSize != 0 || c.Scope != FinancialEvidenceScope || c.SourceRows < 1 || c.SourceRows > 20000 || c.CutoverAt.After(now) || !c.ReviewedAt.After(c.CutoverAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || e != nil || len(d) != 32 || hex.EncodeToString(d) != c.EvidenceSHA256 || c.Version >= 3 && (refErr != nil || len(refDigest) != 32 || hex.EncodeToString(refDigest) != c.ReferenceReviewSHA256) || c.Version < 3 && c.ReferenceReviewSHA256 != "" {
		return ErrConfig
	}
	return nil
}

type FinancialEvidenceReport struct {
	RunID                          string `json:"run_id"`
	Status                         string `json:"status"`
	PaystackPayments               int    `json:"paystack_payments"`
	ManualPayments                 int    `json:"manual_payments"`
	InstallmentEvidenceRequired    int64  `json:"installment_evidence_required"`
	PaymentEvidenceValidated       bool   `json:"payment_evidence_validated"`
	PaymentFeesReviewed            int    `json:"payment_fees_reviewed"`
	PaymentFeesUnknown             int    `json:"payment_fees_unknown"`
	SourceEvidenceBindings         int    `json:"source_evidence_bindings"`
	FeeEvidenceBindings            int    `json:"fee_evidence_bindings"`
	SelectedEvidenceArtifactsBound bool   `json:"selected_evidence_artifacts_bound"`
	DuplicateReferenceGroups       int    `json:"duplicate_reference_groups"`
	SamePaymentGroups              int    `json:"same_payment_groups"`
	DistinctPaymentGroups          int    `json:"distinct_payment_groups"`
	HeldDuplicateGroups            int    `json:"held_duplicate_groups"`
	AliasRowsExcluded              int    `json:"alias_rows_excluded"`
	RowsHeldForDuplicateReview     int    `json:"rows_held_for_duplicate_review"`
	FeeEvidenceValidated           bool   `json:"fee_evidence_validated"`
	ExternalAuthenticityVerified   bool   `json:"external_authenticity_verified"`
	ReviewedTuitionVerified        bool   `json:"reviewed_tuition_verified"`
	TargetCompared                 bool   `json:"target_compared"`
	FinanciallyReconciled          bool   `json:"financially_reconciled"`
	TargetWritten                  bool   `json:"target_written"`
	FullMigrationComplete          bool   `json:"full_migration_complete"`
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
	if !s.Snapshot.matchesPin(c) || s.Snapshot.Database != c.SourceDatabase || s.Snapshot.Rows != c.SourceRows || s.Snapshot.SHA256 != c.SourceSHA256 {
		return r, ErrSource
	}
	excluded, reviewed, e := financialReferenceSelection(source, v.referenceReview, v.evidence.Version >= 3)
	if e != nil {
		return r, e
	}
	groups, e := financialReferenceGroups(source)
	if e != nil {
		return r, ErrSource
	}
	r.DuplicateReferenceGroups = len(groups)
	decisions := map[string]FinancialReferenceGroupDecision{}
	if v.evidence.Version >= 3 {
		for _, decision := range v.referenceReview.config.Groups {
			decisions[decision.ReferenceSHA256] = decision
		}
	}
	for hash, members := range groups {
		decision, ok := decisions[hash]
		if !ok {
			r.HeldDuplicateGroups++
			r.RowsHeldForDuplicateReview += len(members)
			continue
		}
		switch decision.Disposition {
		case "same_payment":
			r.SamePaymentGroups++
			r.AliasRowsExcluded += len(members) - 1
		case "distinct_payments":
			r.DistinctPaymentGroups++
		}
	}
	evidenceRows := v.evidence.Rows
	if v.evidence.Version >= 3 {
		selected := map[string]bool{}
		for _, row := range evidenceRows {
			key := row.SourceTable + ":" + row.SourceID
			if excluded[key] || selected[key] {
				return r, ErrConfig
			}
			selected[key] = true
		}
		if !financialReferenceEvidenceRefsMatch(v.referenceReview, evidenceRows) {
			return r, ErrConfig
		}
		for _, row := range source.Payments {
			key := "payment_history:" + row.ID
			if !excluded[key] && !selected[key] {
				return r, ErrConfig
			}
		}
		for _, row := range source.WaitlistPayments {
			key := "waitlist_transactions:" + row.ID
			if !excluded[key] && !selected[key] {
				return r, ErrConfig
			}
		}
	}
	counts, e := billing.ValidateLegacyPaymentEvidenceWithReferenceReview(source, evidenceRows, c.CutoverAt, excluded, reviewed)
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
	r.FeeEvidenceValidated = c.Version >= 2 && counts.FeesUnknown == 0
	if v.evidence.Version == 4 {
		r.SourceEvidenceBindings = len(evidenceRows)
		r.FeeEvidenceBindings = counts.FeesReviewed
		r.SelectedEvidenceArtifactsBound = true
	}
	return r, nil
}

func validEvidenceArtifactBinding(digest, recordRef string) bool {
	b, err := hex.DecodeString(digest)
	return err == nil && len(b) == sha256.Size && hex.EncodeToString(b) == digest && validRosterEvidence(recordRef)
}

func financialReferenceEvidenceRefsMatch(review VerifiedFinancialReferenceReview, evidence []billing.LegacyPaymentEvidence) bool {
	expected := map[string]string{}
	for _, group := range review.config.Groups {
		switch group.Disposition {
		case "same_payment":
			key := group.Canonical.SourceTable + ":" + group.Canonical.SourceID
			expected[key] = group.Canonical.EvidenceRef
		case "distinct_payments":
			for _, member := range group.Members {
				expected[member.SourceTable+":"+member.SourceID] = member.EvidenceRef
			}
		default:
			return false
		}
	}
	for _, row := range evidence {
		if ref, ok := expected[row.SourceTable+":"+row.SourceID]; ok && row.EvidenceRef != ref {
			return false
		}
	}
	return true
}

// financialReferenceSelection verifies that the embedded signed review names
// the exact duplicate groups in this source snapshot. Unreviewed groups are
// excluded (held); a same-payment group retains only its named canonical row.
func financialReferenceSelection(source billing.LegacyFinancialSource, review VerifiedFinancialReferenceReview, required bool) (map[string]bool, map[string]bool, error) {
	excluded, reviewed := map[string]bool{}, map[string]bool{}
	groups, err := financialReferenceGroups(source)
	if err != nil {
		return nil, nil, ErrSource
	}
	if !required {
		if len(groups) != 0 {
			return nil, nil, billing.ErrLegacyPaymentEvidence
		}
		return excluded, reviewed, nil
	}
	if !review.verified || review.config.validate(time.Now()) != nil {
		return nil, nil, ErrConfig
	}
	decisions := map[string]FinancialReferenceGroupDecision{}
	for _, decision := range review.config.Groups {
		members, ok := groups[decision.ReferenceSHA256]
		if !ok || !financialReferenceMembersEqual(decision.Members, members) {
			return nil, nil, ErrSource
		}
		if decision.Disposition == "same_payment" && financialReferenceSamePayment(source, decision) != nil {
			return nil, nil, ErrSource
		}
		decisions[decision.ReferenceSHA256] = decision
	}
	for hash, members := range groups {
		decision, ok := decisions[hash]
		if !ok {
			for _, member := range members {
				excluded[member.SourceTable+":"+member.SourceID] = true
			}
			continue
		}
		if decision.Disposition == "distinct_payments" {
			for _, member := range members {
				reviewed[financialReferenceValue(source, member)] = true
			}
			continue
		}
		canonicalKey := decision.Canonical.SourceTable + ":" + decision.Canonical.SourceID
		for _, member := range members {
			key := member.SourceTable + ":" + member.SourceID
			if key != canonicalKey {
				excluded[key] = true
			}
		}
	}
	return excluded, reviewed, nil
}

func financialReferenceValue(source billing.LegacyFinancialSource, member FinancialReferenceSourceRow) string {
	if member.SourceTable == "payment_history" {
		for _, row := range source.Payments {
			if row.ID == member.SourceID {
				return row.Reference
			}
		}
	} else {
		for _, row := range source.WaitlistPayments {
			if row.ID == member.SourceID {
				return row.Reference
			}
		}
	}
	return ""
}
