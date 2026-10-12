package v1import

import (
	"context"
	"crypto/sha256"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

// FinancialTargetReconciliationReport compares the signed financial proposal
// with the immutable Billing graphs written by its completed import run. Counts
// are aggregate-only; this scoped report is not full financial reconciliation.
type FinancialTargetReconciliationReport struct {
	RunID                       string `json:"run_id"`
	Status                      string `json:"status"`
	ImportRunVerified           bool   `json:"import_run_verified"`
	TargetPermissionsVerified   bool   `json:"target_permissions_verified"`
	TargetPermissionsChecked    int    `json:"target_permissions_checked"`
	ImportRunFound              bool   `json:"import_run_found"`
	ImportScopeMatches          bool   `json:"import_scope_matches"`
	ImportDigestMatches         bool   `json:"import_digest_matches"`
	ImportRowsMatch             bool   `json:"import_rows_match"`
	ImportBatchSizeMatches      bool   `json:"import_batch_size_matches"`
	ImportCompleted             bool   `json:"import_completed"`
	SourceSnapshotVerified      bool   `json:"source_snapshot_verified"`
	FinancialSourceVerified     bool   `json:"financial_source_verified"`
	EnrollmentSourceVerified    bool   `json:"enrollment_source_verified"`
	FinancialDatabaseMatches    bool   `json:"financial_database_matches"`
	FinancialRowCountMatches    bool   `json:"financial_row_count_matches"`
	FinancialDigestMatches      bool   `json:"financial_digest_matches"`
	FinancialSourceSHA256       string `json:"financial_source_sha256,omitempty"`
	EnrollmentSourceSHA256      string `json:"enrollment_source_sha256,omitempty"`
	ProposedPayments            int    `json:"proposed_payments"`
	HeldStudents                int    `json:"held_students"`
	SourcePaymentRows           int    `json:"source_payment_rows"`
	EvidenceReviewedRows        int    `json:"evidence_reviewed_rows"`
	SamePaymentAliasRows        int    `json:"same_payment_alias_rows"`
	DuplicateRowsHeld           int    `json:"duplicate_rows_held"`
	PlanAllocationHeldRows      int    `json:"plan_allocation_held_rows"`
	StudentWriteHeldRows        int    `json:"student_write_held_rows"`
	RowsProposedForImport       int    `json:"rows_proposed_for_import"`
	RowsComparedWithTarget      int    `json:"rows_compared_with_target"`
	RowsNotComparedWithTarget   int    `json:"rows_not_compared_with_target"`
	PaymentSourceCoverageValid  bool   `json:"payment_source_coverage_valid"`
	MatchingPaymentGraphs       int    `json:"matching_payment_graphs"`
	MissingPaymentGraphs        int    `json:"missing_payment_graphs"`
	ConflictingPaymentGraphs    int    `json:"conflicting_payment_graphs"`
	PaymentsCompared            int    `json:"payments_compared"`
	MatchingPayments            int    `json:"matching_payments"`
	MissingPayments             int    `json:"missing_payments"`
	ConflictingPayments         int    `json:"conflicting_payments"`
	TransactionsCompared        int    `json:"transactions_compared"`
	MatchingTransactions        int    `json:"matching_transactions"`
	MissingTransactions         int    `json:"missing_transactions"`
	ConflictingTransactions     int    `json:"conflicting_transactions"`
	AllocationsCompared         int    `json:"allocations_compared"`
	MatchingAllocations         int    `json:"matching_allocations"`
	MissingAllocations          int    `json:"missing_allocations"`
	ConflictingAllocations      int    `json:"conflicting_allocations"`
	ReceiptsCompared            int    `json:"receipts_compared"`
	MatchingReceipts            int    `json:"matching_receipts"`
	MissingReceipts             int    `json:"missing_receipts"`
	ConflictingReceipts         int    `json:"conflicting_receipts"`
	InstallmentPlansCompared    int    `json:"installment_plans_compared"`
	MatchingInstallmentPlans    int    `json:"matching_installment_plans"`
	MissingInstallmentPlans     int    `json:"missing_installment_plans"`
	ConflictingInstallmentPlans int    `json:"conflicting_installment_plans"`
	InstallmentsCompared        int    `json:"installments_compared"`
	MatchingInstallments        int    `json:"matching_installments"`
	MissingInstallments         int    `json:"missing_installments"`
	ConflictingInstallmentsRows int    `json:"conflicting_installment_rows"`
	TargetCompared              bool   `json:"target_compared"`
	FinanciallyReconciled       bool   `json:"financially_reconciled"`
	TargetWritten               bool   `json:"target_written"`
	FullMigrationComplete       bool   `json:"full_migration_complete"`
}

type financialPaymentCoverage struct {
	total, evidenceReviewed, samePaymentAliases, duplicateHeld int
	planHeld, writeHeld, proposed                              int
}

// summarizeFinancialPaymentCoverage accounts for every V1 payment-ledger row
// without exposing row identifiers. A row is either a reviewed same-payment
// alias, held by duplicate review, held by the financial plan, held by the
// student write decision, or proposed for import. This is coverage accounting,
// not proof of external evidence authenticity or overall financial balance.
func summarizeFinancialPaymentCoverage(source billing.LegacyFinancialSource, intent VerifiedFinancialWriteIntent, excluded map[string]bool) (financialPaymentCoverage, error) {
	c := financialPaymentCoverage{total: len(source.Payments) + len(source.WaitlistPayments), evidenceReviewed: len(intent.plan.payments.evidence.Rows)}
	aliases := map[string]bool{}
	for _, group := range intent.plan.payments.referenceReview.config.Groups {
		if group.Disposition != "same_payment" || group.Canonical == nil {
			continue
		}
		canonical := group.Canonical.SourceTable + ":" + group.Canonical.SourceID
		for _, member := range group.Members {
			key := member.SourceTable + ":" + member.SourceID
			if key != canonical && excluded[key] {
				aliases[key] = true
			}
		}
	}
	for key := range excluded {
		if aliases[key] {
			c.samePaymentAliases++
		} else {
			c.duplicateHeld++
		}
	}
	writeDisposition := make(map[string]string, len(intent.config.Students))
	for _, decision := range intent.config.Students {
		writeDisposition[decision.SourceStudentID] = decision.Disposition
	}
	seen := map[string]bool{}
	for _, allocation := range intent.plan.config.Allocations {
		key := allocation.SourceTable + ":" + allocation.SourceID
		if seen[key] || excluded[key] {
			return financialPaymentCoverage{}, ErrSource
		}
		seen[key] = true
		switch allocation.Disposition {
		case "hold":
			c.planHeld++
		case "allocate":
			if writeDisposition[allocation.SourceStudentID] == "propose_write" {
				c.proposed++
			} else if writeDisposition[allocation.SourceStudentID] == "hold" {
				c.writeHeld++
			} else {
				return financialPaymentCoverage{}, ErrSource
			}
		default:
			return financialPaymentCoverage{}, ErrSource
		}
	}
	for _, row := range source.Payments {
		if key := "payment_history:" + row.ID; !excluded[key] && !seen[key] {
			return financialPaymentCoverage{}, ErrSource
		}
	}
	for _, row := range source.WaitlistPayments {
		if key := "waitlist_transactions:" + row.ID; !excluded[key] && !seen[key] {
			return financialPaymentCoverage{}, ErrSource
		}
	}
	if c.evidenceReviewed != len(seen) || c.total != c.samePaymentAliases+c.duplicateHeld+len(seen) {
		return financialPaymentCoverage{}, ErrSource
	}
	return c, nil
}

// ReconcileFinancialTarget revalidates signed source decisions and compares
// them to an already completed, same-run Billing import. Both databases are
// read only. No missing or divergent records are repaired or adopted.
func ReconcileFinancialTarget(ctx context.Context, v VerifiedAcademyApplyApproval, sourceURL, targetURL string) (FinancialTargetReconciliationReport, error) {
	r := FinancialTargetReconciliationReport{RunID: v.config.RunID, Status: "blocked"}
	if v.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	intent := v.intent
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	c := v.config.Config
	var source billing.LegacyFinancialSource
	fs, err := inspectFinancialSource(ctx, sourceURL, c.CutoverAt, func(s billing.LegacyFinancialSource) { source = s })
	r.FinancialDatabaseMatches = err == nil && fs.Snapshot.Database == c.SourceDatabase
	r.FinancialRowCountMatches = err == nil && fs.Snapshot.Rows == c.SourceRows
	r.FinancialDigestMatches = err == nil && fs.Snapshot.SHA256 == c.SourceSHA256
	if err != nil || !r.FinancialDatabaseMatches || !r.FinancialRowCountMatches || !r.FinancialDigestMatches {
		return r, ErrSource
	}
	r.FinancialSourceSHA256 = fs.Snapshot.SHA256
	r.FinancialSourceVerified = true
	excluded, reviewed, err := financialReferenceSelection(source, intent.plan.payments.referenceReview, intent.plan.payments.evidence.Version >= 3)
	if err != nil {
		return r, ErrSource
	}
	coverage, err := summarizeFinancialPaymentCoverage(source, intent, excluded)
	if err != nil {
		return r, ErrSource
	}
	r.SourcePaymentRows = coverage.total
	r.EvidenceReviewedRows = coverage.evidenceReviewed
	r.SamePaymentAliasRows = coverage.samePaymentAliases
	r.DuplicateRowsHeld = coverage.duplicateHeld
	r.PlanAllocationHeldRows = coverage.planHeld
	r.StudentWriteHeldRows = coverage.writeHeld
	r.RowsProposedForImport = coverage.proposed
	r.PaymentSourceCoverageValid = coverage.total == coverage.samePaymentAliases+coverage.duplicateHeld+coverage.planHeld+coverage.writeHeld+coverage.proposed && coverage.evidenceReviewed == coverage.planHeld+coverage.writeHeld+coverage.proposed
	if _, err = billing.ValidateLegacyPaymentEvidenceWithReferenceReview(source, intent.plan.payments.evidence.Rows, c.CutoverAt, excluded, reviewed); err != nil {
		return r, ErrSource
	}
	if _, err = billing.ValidateLegacyTuitionWithReferenceReview(source, intent.plan.tuition.config.Students, c.CutoverAt, excluded, reviewed); err != nil {
		return r, ErrSource
	}
	if _, err = billing.ValidateLegacyFinancialPlanWithReferenceReview(source, intent.plan.payments.evidence.Rows, intent.plan.tuition.config.Students, intent.plan.config.Obligations, intent.plan.config.Allocations, c.CutoverAt, excluded, reviewed); err != nil {
		return r, ErrSource
	}
	if _, err = billing.ValidateLegacyInstallmentsWithReferenceReview(source, intent.plan.payments.evidence.Rows, intent.plan.tuition.config.Students, intent.plan.config.Obligations, intent.plan.config.Allocations, intent.plan.config.InstallmentDecisions, c.CutoverAt, excluded, reviewed); err != nil {
		return r, ErrSource
	}
	if _, err = billing.ValidateLegacyReceipts(c.SourceDatabase, intent.plan.payments.evidence.Rows, intent.plan.config.Allocations, intent.plan.config.ReceiptDecisions, c.CutoverAt, intent.plan.config.ReviewedAt); err != nil {
		return r, ErrSource
	}
	students := make(map[string]enrollmentSourceStudent)
	conn, sourceTx, sourceName, err := openSource(ctx, sourceURL)
	if err != nil {
		return r, err
	}
	defer conn.Close(context.Background())
	defer sourceTx.Rollback(context.Background())
	es, err := readAcademyEnrollmentRows(ctx, sourceTx, sourceName, c.CutoverAt, func(s enrollmentSourceStudent) { students[stringValue(s.ID)] = s })
	if err != nil || es.Snapshot.Rows != intent.enrollment.config.SourceRows || es.Snapshot.SHA256 != intent.enrollment.config.SourceSHA256 {
		return r, ErrSource
	}
	r.EnrollmentSourceSHA256 = es.Snapshot.SHA256
	r.EnrollmentSourceVerified = true
	graphs, err := MaterializeAcademyEnrollments(intent, source, time.Now().UTC().Truncate(time.Microsecond))
	if err != nil {
		return r, ErrConfig
	}
	enrollmentDecisions := make(map[string]AcademyEnrollmentDecision, len(intent.enrollment.config.Students))
	for _, decision := range intent.enrollment.config.Students {
		enrollmentDecisions[decision.SourceID] = decision
	}
	r.SourceSnapshotVerified = true
	for _, d := range intent.config.Students {
		if d.Disposition == "hold" {
			r.HeldStudents++
		} else {
			r.ProposedPayments++
		}
	}
	if len(graphs) != r.ProposedPayments || len(graphs) == 0 {
		return r, ErrConfig
	}
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return r, ErrUnavailable
	}
	defer db.Close()
	err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, e := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY; SET LOCAL statement_timeout='10s'`); e != nil {
			return ErrUnavailable
		}
		for _, permission := range []string{PermissionApplyAcademyImport, identity.PermissionImportLegacyPrincipals, academy.PermissionEnrollmentAdminister, academy.PermissionCohortAdminister, academy.PermissionCourseAdminister, billing.PermissionRecordManualPayment} {
			if err := checkTargetPermission(ctx, tx, c, permission); err != nil {
				return err
			}
			r.TargetPermissionsChecked++
		}
		r.TargetPermissionsVerified = true
		var scope string
		var digest []byte
		var sourceRows int64
		var batchSize int
		var issuedAt time.Time
		var completed bool
		wantDigest := sha256.Sum256([]byte("kybern/academy-enrollment/apply/v1\x00" + v.reviewSHA256))
		e := tx.QueryRow(ctx, `SELECT r.scope,r.intent_digest,r.source_rows,r.batch_size,r.created_at,EXISTS(SELECT 1 FROM shared.import_completions c WHERE c.run_id=r.id) FROM shared.import_runs r WHERE r.id=$1::uuid`, c.RunID).Scan(&scope, &digest, &sourceRows, &batchSize, &issuedAt, &completed)
		r.ImportRunFound = e == nil
		r.ImportScopeMatches = e == nil && scope == "academy_enrollment_apply"
		r.ImportDigestMatches = e == nil && string(digest) == string(wantDigest[:])
		r.ImportRowsMatch = e == nil && sourceRows == int64(len(graphs))
		r.ImportBatchSizeMatches = e == nil && batchSize == len(graphs)
		r.ImportCompleted = e == nil && completed
		if e != nil || !r.ImportScopeMatches || !r.ImportDigestMatches || !r.ImportRowsMatch || !r.ImportBatchSizeMatches || !r.ImportCompleted {
			return ErrTarget
		}
		r.ImportRunVerified = true
		registry := migration.NewLegacyIDRepository(tx)
		collectionSources := academyCollectionSources(c, intent.plan)
		financial, err := MaterializeFinancialPayments(intent, source, issuedAt.UTC())
		if err != nil {
			return ErrConfig
		}
		financialBySource := make(map[string]FinancialPaymentProjection, len(financial))
		for _, projection := range financial {
			financialBySource[projection.SourceStudentID] = projection
		}
		for _, g := range graphs {
			sourceStudent, ok := students[g.SourceStudentID]
			decision, hasDecision := enrollmentDecisions[g.SourceStudentID]
			if !ok || !hasDecision || decision.Disposition != "candidate" || !enrollmentCandidateMatchesSource(sourceStudent, decision, c.CutoverAt) {
				return ErrSource
			}
			if err := checkFinancialTargetDestination(ctx, tx, registry, intent, sourceStudent, decision, g); err != nil {
				return err
			}
			for _, mapping := range academyApplyMappings(c, collectionSources, g) {
				stored, err := registry.Lookup(ctx, mapping.Key)
				if err != nil || stored.LegacyIDMappingRequest != mapping {
					return ErrTarget
				}
			}
			// Reissue timestamps are established by the immutable import journal.
			projected, ok := financialBySource[g.SourceStudentID]
			if !ok {
				return ErrConfig
			}
			g.Financial = projected
			var present, matches bool
			if g.Financial.Installments == nil {
				present, matches, err = billing.InspectLegacyPaymentGraph(ctx, tx, g.Financial.Payment)
			} else {
				present, matches, err = billing.InspectLegacyInstallments(ctx, tx, *g.Financial.Installments)
			}
			if err != nil {
				return ErrUnavailable
			}
			r.PaymentsCompared++
			r.TransactionsCompared += len(g.Financial.Payment.Collections)
			r.AllocationsCompared += len(g.Financial.Payment.Collections)
			r.ReceiptsCompared += len(g.Financial.Payment.Collections)
			if g.Financial.Installments != nil {
				r.InstallmentPlansCompared++
				r.InstallmentsCompared += len(g.Financial.Installments.Installments)
			}
			r.RowsComparedWithTarget += len(g.Financial.Payment.Collections)
			if !present {
				r.MissingPaymentGraphs++
				r.MissingPayments++
				r.MissingTransactions += len(g.Financial.Payment.Collections)
				r.MissingAllocations += len(g.Financial.Payment.Collections)
				r.MissingReceipts += len(g.Financial.Payment.Collections)
				if g.Financial.Installments != nil {
					r.MissingInstallmentPlans++
					r.MissingInstallments += len(g.Financial.Installments.Installments)
				}
			} else if !matches {
				r.ConflictingPaymentGraphs++
				r.ConflictingPayments++
				r.ConflictingTransactions += len(g.Financial.Payment.Collections)
				r.ConflictingAllocations += len(g.Financial.Payment.Collections)
				r.ConflictingReceipts += len(g.Financial.Payment.Collections)
				if g.Financial.Installments != nil {
					r.ConflictingInstallmentPlans++
					r.ConflictingInstallmentsRows += len(g.Financial.Installments.Installments)
				}
			} else {
				r.MatchingPaymentGraphs++
				r.MatchingPayments++
				r.MatchingTransactions += len(g.Financial.Payment.Collections)
				r.MatchingAllocations += len(g.Financial.Payment.Collections)
				r.MatchingReceipts += len(g.Financial.Payment.Collections)
				if g.Financial.Installments != nil {
					r.MatchingInstallmentPlans++
					r.MatchingInstallments += len(g.Financial.Installments.Installments)
				}
			}
		}
		return nil
	})
	if err != nil {
		return r, err
	}
	r.PaymentSourceCoverageValid = r.PaymentSourceCoverageValid && r.RowsComparedWithTarget == r.RowsProposedForImport
	if r.MatchingPaymentGraphs == r.ProposedPayments && r.MissingPaymentGraphs == 0 && r.ConflictingPaymentGraphs == 0 {
		r.Status = "billing_target_graphs_match"
		r.TargetCompared = true
	} else {
		r.Status = "billing_target_discrepancies"
	}
	r.RowsNotComparedWithTarget = r.SourcePaymentRows - r.RowsComparedWithTarget
	// This report covers only signed, proposed Academy/Billing graphs. External
	// provider authenticity and all other source entities remain unverified.
	return r, nil
}

func checkFinancialTargetDestination(ctx context.Context, tx database.Transaction, registry *migration.LegacyIDRepository, v VerifiedFinancialWriteIntent, s enrollmentSourceStudent, d AcademyEnrollmentDecision, g AcademyEnrollmentProjection) error {
	lookup := func(entity, source, target string, want string) (migration.LegacyIDMapping, error) {
		m, err := registry.Lookup(ctx, migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: entity, SourceID: source, TargetEntity: target})
		if err != nil || m.TargetID != want {
			return m, ErrTarget
		}
		return m, nil
	}
	if _, err := lookup("students", g.SourceStudentID, "auth.users", string(g.Enrollment.Application.ApplicantUserID)); err != nil {
		return err
	}
	cohort, err := lookup("cohorts", stringValue(s.CohortID), "academy.cohorts", string(g.Enrollment.Application.CohortID))
	if err != nil {
		return err
	}
	course, err := lookup("cohorts", stringValue(s.CohortID), "academy.courses", d.CourseID)
	if err != nil || cohort.CreatedByRunID != course.CreatedByRunID {
		return ErrTarget
	}
	imported, _, err := identity.InspectLegacySubject(ctx, tx, identity.UserID(d.UserID))
	if err != nil || !imported {
		return ErrTarget
	}
	amount, err := academy.InspectLegacyCourseTuition(ctx, tx, academy.CohortID(cohort.TargetID), academy.CourseID(course.TargetID))
	if err != nil {
		return ErrTarget
	}
	for _, tuition := range v.plan.tuition.config.Students {
		if tuition.SourceID == g.SourceStudentID {
			if tuition.UserID != d.UserID || tuition.CourseID != d.CourseID || tuition.CatalogueAmountMinor == nil || amount != *tuition.CatalogueAmountMinor {
				return ErrTarget
			}
			return nil
		}
	}
	return ErrTarget
}
