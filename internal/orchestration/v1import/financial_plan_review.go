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

const FinancialPlanScope = "financial_obligation_allocation_review"

type FinancialPlanReview struct {
	Config
	ReviewedAt           time.Time                           `json:"reviewed_at"`
	PaymentReviewSHA256  string                              `json:"payment_review_sha256"`
	TuitionReviewSHA256  string                              `json:"tuition_review_sha256"`
	Obligations          []billing.LegacyObligationProposal  `json:"obligations"`
	Allocations          []billing.LegacyAllocationProposal  `json:"allocations"`
	InstallmentDecisions []billing.LegacyInstallmentDecision `json:"installment_decisions,omitempty"`
	ReceiptDecisions     []billing.LegacyReceiptDecision     `json:"receipt_decisions,omitempty"`
}
type VerifiedFinancialPlanReview struct {
	config          FinancialPlanReview
	payments        VerifiedFinancialEvidenceReview
	tuition         VerifiedFinancialTuitionReview
	verified        bool
	reviewKeySHA256 [32]byte
	reviewSHA256    string
}

func sameFinancialSnapshot(a, b Config) bool {
	return a.ActorID == b.ActorID && a.SourceDatabase == b.SourceDatabase && a.TargetDatabase == b.TargetDatabase && a.SourceCommit == b.SourceCommit && a.MigrationTree == b.MigrationTree && a.SourceRows == b.SourceRows && a.SourceSHA256 == b.SourceSHA256 && a.CutoverAt.Equal(b.CutoverAt)
}

func VerifyFinancialPlanReview(raw, signature []byte, key ed25519.PublicKey, p VerifiedFinancialEvidenceReview, t VerifiedFinancialTuitionReview, now time.Time) (VerifiedFinancialPlanReview, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, raw, signature) || !uniqueFields(raw) || !p.verified || !t.verified || p.reviewKeySHA256 != sha256.Sum256(key) || t.reviewKeySHA256 != sha256.Sum256(key) {
		return VerifiedFinancialPlanReview{}, ErrConfig
	}
	var c FinancialPlanReview
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	digest := sha256.Sum256(raw)
	v := VerifiedFinancialPlanReview{payments: p, tuition: t, verified: true, reviewKeySHA256: sha256.Sum256(key), reviewSHA256: hex.EncodeToString(digest[:])}
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF {
		return VerifiedFinancialPlanReview{}, ErrConfig
	}
	v.config = c
	if v.validate(now) != nil {
		return VerifiedFinancialPlanReview{}, ErrConfig
	}
	return v, nil
}
func (v VerifiedFinancialPlanReview) validate(now time.Time) error {
	c := v.config
	b := c.Config
	b.Scope = Scope
	// The shared import config remains version 1. Version 2 adds an explicit
	// installment decision for every obligation without upgrading old approvals.
	b.Version = 1
	hash := func(s string) bool {
		d, e := hex.DecodeString(s)
		return e == nil && len(d) == 32 && hex.EncodeToString(d) == s
	}
	allocationRowsMatch := int64(len(c.Allocations)) == c.SourceRows
	if c.Version == 4 {
		allocationRowsMatch = len(c.Allocations) == len(v.payments.evidence.Rows) && v.payments.evidence.Version == 3 && v.payments.referenceReview.verified
	} else if c.Version == 5 {
		allocationRowsMatch = len(c.Allocations) == len(v.payments.evidence.Rows) && v.payments.evidence.Version == 4 && v.payments.referenceReview.verified
	} else if v.payments.evidence.Version >= 3 {
		return ErrConfig
	}
	if (c.Version == 4 && v.payments.evidence.Version != 3) || (c.Version == 5 && v.payments.evidence.Version != 4) {
		return ErrConfig
	}
	if !v.verified || !v.payments.verified || !v.tuition.verified || b.validate(now) != nil || c.Scope != FinancialPlanScope || (c.Version < 1 || c.Version > 5) || c.BatchSize != 0 || c.SourceRows < 1 || c.SourceRows > 20000 || !c.ReviewedAt.After(c.CutoverAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || v.payments.config.validate(now) != nil || v.tuition.config.validate(now) != nil || !sameFinancialSnapshot(c.Config, v.payments.config.Config) || !sameFinancialSnapshot(c.Config, v.tuition.config.Config) || !hash(c.PaymentReviewSHA256) || !hash(c.TuitionReviewSHA256) || c.PaymentReviewSHA256 != v.payments.reviewSHA256 || c.TuitionReviewSHA256 != v.tuition.reviewSHA256 || c.ReviewedAt.Before(v.payments.config.ReviewedAt) || c.ReviewedAt.Before(v.tuition.config.ReviewedAt) || !allocationRowsMatch || len(c.Obligations) > 10000 {
		return ErrConfig
	}
	receiptRowsMatch := c.Version == 3 && int64(len(c.ReceiptDecisions)) == c.SourceRows || (c.Version == 4 || c.Version == 5) && len(c.ReceiptDecisions) == len(c.Allocations)
	if c.Version == 1 && len(c.InstallmentDecisions) != 0 || c.Version >= 2 && len(c.InstallmentDecisions) != len(c.Obligations) || c.Version < 3 && len(c.ReceiptDecisions) != 0 || c.Version >= 3 && !receiptRowsMatch {
		return ErrConfig
	}
	for _, d := range c.ReceiptDecisions {
		if !validRosterEvidence(d.EvidenceRef) {
			return ErrConfig
		}
	}
	for _, d := range c.InstallmentDecisions {
		if !canonicalUUID(d.SourceStudentID) || !validRosterEvidence(d.EvidenceRef) {
			return ErrConfig
		}
		if d.Plan != nil && d.Plan.Lock != nil && !validRosterEvidence(d.Plan.Lock.EvidenceRef) {
			return ErrConfig
		}
	}
	for _, o := range c.Obligations {
		if !canonicalUUID(o.SourceStudentID) || !validRosterEvidence(o.EvidenceRef) || o.AmountDueMinor <= 0 || o.Currency != billing.CurrencyNGN || o.CreatedAt.IsZero() || o.CreatedAt.After(c.CutoverAt) {
			return ErrConfig
		}
	}
	for _, a := range c.Allocations {
		if !validRosterEvidence(a.EvidenceRef) {
			return ErrConfig
		}
		switch a.Disposition {
		case "allocate":
			if !canonicalUUID(a.SourceStudentID) || a.HoldReason != "" {
				return ErrConfig
			}
		case "hold":
			if a.SourceStudentID != "" {
				return ErrConfig
			}
			switch a.HoldReason {
			case "destination_unresolved", "duplicate_review_required", "financial_review_pending":
			default:
				return ErrConfig
			}
		default:
			return ErrConfig
		}
	}
	return nil
}

type FinancialPlanReport struct {
	RunID                        string `json:"run_id"`
	Status                       string `json:"status"`
	Obligations                  int    `json:"obligations"`
	AllocatedPayments            int    `json:"allocated_payments"`
	HeldPayments                 int    `json:"held_payments"`
	DuplicateReferenceGroups     int    `json:"duplicate_reference_groups"`
	SamePaymentGroups            int    `json:"same_payment_groups"`
	DistinctPaymentGroups        int    `json:"distinct_payment_groups"`
	HeldDuplicateGroups          int    `json:"held_duplicate_groups"`
	AliasRowsExcluded            int    `json:"alias_rows_excluded"`
	Pending                      int    `json:"pending_obligations"`
	Partial                      int    `json:"partial_obligations"`
	Paid                         int    `json:"paid_obligations"`
	HeldStudents                 int    `json:"held_students"`
	InstallmentEvidenceRequired  int64  `json:"installment_evidence_required"`
	PlanValidated                bool   `json:"plan_validated"`
	ExternalAuthenticityVerified bool   `json:"external_authenticity_verified"`
	InstallmentsVerified         bool   `json:"installments_verified"`
	InstallmentReviewValidated   bool   `json:"installment_review_validated"`
	InstallmentPlans             int    `json:"installment_plans"`
	PendingInstallmentPlans      int    `json:"pending_installment_plans"`
	ActiveInstallmentPlans       int    `json:"active_installment_plans"`
	PaidInstallmentPlans         int    `json:"paid_installment_plans"`
	FullPaymentDecisions         int    `json:"full_payment_decisions"`
	OverdueInstallments          int    `json:"overdue_installments"`
	PaymentLocks                 int    `json:"payment_locks"`
	HeldInstallmentDecisions     int    `json:"held_installment_decisions"`
	ReceiptsVerified             bool   `json:"receipts_verified"`
	ReceiptReviewValidated       bool   `json:"receipt_review_validated"`
	HistoricalReceipts           int    `json:"historical_receipts"`
	ProposedReissues             int    `json:"proposed_receipt_reissues"`
	HeldReceipts                 int    `json:"held_receipts"`
	TargetCompared               bool   `json:"target_compared"`
	FinanciallyReconciled        bool   `json:"financially_reconciled"`
	TargetWritten                bool   `json:"target_written"`
	FullMigrationComplete        bool   `json:"full_migration_complete"`
}

func ValidateFinancialPlanReview(ctx context.Context, v VerifiedFinancialPlanReview, sourceURL, targetURL string) (FinancialPlanReport, error) {
	r := FinancialPlanReport{Status: "blocked"}
	if v.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	c := v.config
	r.RunID = c.RunID
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if _, e := ValidateFinancialEvidenceReview(ctx, v.payments, sourceURL, targetURL); e != nil {
		return r, e
	}
	var tr FinancialTuitionReport
	var e error
	if v.payments.evidence.Version >= 3 {
		tr, e = ValidateFinancialTuitionReviewWithReferenceReview(ctx, v.tuition, v.payments.referenceReview, sourceURL, targetURL)
	} else {
		tr, e = ValidateFinancialTuitionReview(ctx, v.tuition, sourceURL, targetURL)
	}
	if e != nil {
		return r, e
	}
	var source billing.LegacyFinancialSource
	s, e := inspectFinancialSource(ctx, sourceURL, c.CutoverAt, func(input billing.LegacyFinancialSource) { source = input })
	if e != nil {
		return r, e
	}
	if !s.Snapshot.matchesPin(c) || s.Snapshot.Database != c.SourceDatabase || s.Snapshot.Rows != c.SourceRows || s.Snapshot.SHA256 != c.SourceSHA256 {
		return r, ErrSource
	}
	excluded, reviewed, e := financialReferenceSelection(source, v.payments.referenceReview, v.payments.evidence.Version >= 3)
	if e != nil {
		return r, e
	}
	groups, e := financialReferenceGroups(source)
	if e != nil {
		return r, ErrSource
	}
	r.DuplicateReferenceGroups = len(groups)
	decisions := map[string]FinancialReferenceGroupDecision{}
	if v.payments.evidence.Version >= 3 {
		for _, decision := range v.payments.referenceReview.config.Groups {
			decisions[decision.ReferenceSHA256] = decision
		}
	}
	for hash, members := range groups {
		decision, ok := decisions[hash]
		if !ok {
			r.HeldDuplicateGroups++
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
	counts, e := billing.ValidateLegacyFinancialPlanWithReferenceReview(source, v.payments.evidence.Rows, v.tuition.config.Students, c.Obligations, c.Allocations, c.CutoverAt, excluded, reviewed)
	if e != nil {
		return r, e
	}
	var installmentCounts billing.LegacyInstallmentCounts
	if c.Version >= 2 {
		var err error
		installmentCounts, err = billing.ValidateLegacyInstallmentsWithReferenceReview(source, v.payments.evidence.Rows, v.tuition.config.Students, c.Obligations, c.Allocations, c.InstallmentDecisions, c.CutoverAt, excluded, reviewed)
		if err != nil {
			return r, err
		}
	}
	var receiptCounts billing.LegacyReceiptCounts
	if c.Version >= 3 {
		receiptCounts, e = billing.ValidateLegacyReceipts(c.SourceDatabase, v.payments.evidence.Rows, c.Allocations, c.ReceiptDecisions, c.CutoverAt, c.ReviewedAt)
		if e != nil {
			return r, e
		}
		db, err := database.Open(ctx, targetURL)
		if err != nil {
			return r, ErrUnavailable
		}
		defer db.Close()
		err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
			if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY; SET LOCAL statement_timeout='10s'`); err != nil {
				return ErrUnavailable
			}
			for _, permission := range []string{identity.PermissionImportLegacyPrincipals, billing.PermissionRecordManualPayment} {
				if err := checkTargetPermission(ctx, tx, c.Config, permission); err != nil {
					return err
				}
			}
			return billing.InspectLegacyReceiptNumbers(ctx, tx, c.ReceiptDecisions)
		})
		if err != nil {
			return r, safeError(ctx, err)
		}
	}
	if v.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	if c.Version >= 2 {
		ic := installmentCounts
		r.InstallmentPlans, r.PendingInstallmentPlans, r.ActiveInstallmentPlans, r.PaidInstallmentPlans = ic.Plans, ic.Pending, ic.Active, ic.Paid
		r.FullPaymentDecisions, r.OverdueInstallments, r.PaymentLocks, r.HeldInstallmentDecisions = ic.FullPayment, ic.Overdue, ic.Locks, ic.Held
		r.InstallmentReviewValidated = true
		r.InstallmentsVerified = ic.Held == 0 && tr.Held == 0 && counts.HeldPayments == 0 && len(c.Obligations) > 0
	}
	if c.Version >= 3 {
		r.ReceiptReviewValidated = true
		r.HistoricalReceipts = receiptCounts.Historical
		r.ProposedReissues = receiptCounts.Reissues
		r.HeldReceipts = receiptCounts.Held
		r.ReceiptsVerified = receiptCounts.Held == 0 && r.InstallmentsVerified
	}
	r.Status = "financial_plan_validated_read_only"
	r.Obligations = counts.Obligations
	r.AllocatedPayments = counts.AllocatedPayments
	r.HeldPayments = counts.HeldPayments
	r.Pending = counts.Pending
	r.Partial = counts.Partial
	r.Paid = counts.Paid
	r.HeldStudents = tr.Held
	r.InstallmentEvidenceRequired = s.Reasons["installment_lock_evidence_required"]
	r.PlanValidated = true
	return r, nil
}
