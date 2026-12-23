package v1import

import (
	"context"
	"crypto/sha256"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/legacyenrollment"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

// FinancialTargetReconciliationReport compares the signed financial proposal
// with the Billing graphs and linked Academy graphs written by its completed
// import run. Counts are aggregate-only; this scoped report is not full
// financial reconciliation.
type FinancialTargetReconciliationReport struct {
	ReconciliationBlockers []FinancialReconciliationBlocker `json:"reconciliation_blockers"`

	RunID                               string `json:"run_id"`
	Status                              string `json:"status"`
	ImportRunVerified                   bool   `json:"import_run_verified"`
	TargetPermissionsVerified           bool   `json:"target_permissions_verified"`
	TargetPermissionsChecked            int    `json:"target_permissions_checked"`
	ImportRunFound                      bool   `json:"import_run_found"`
	ImportScopeMatches                  bool   `json:"import_scope_matches"`
	ImportDigestMatches                 bool   `json:"import_digest_matches"`
	ImportRowsMatch                     bool   `json:"import_rows_match"`
	ImportBatchSizeMatches              bool   `json:"import_batch_size_matches"`
	ImportCompleted                     bool   `json:"import_completed"`
	ExpectedRunMappingRows              int    `json:"expected_run_mapping_rows"`
	ActualRunMappingRows                int64  `json:"actual_run_mapping_rows"`
	RunMappingsMatch                    bool   `json:"run_mappings_match"`
	SourceSnapshotVerified              bool   `json:"source_snapshot_verified"`
	FinancialSourceVerified             bool   `json:"financial_source_verified"`
	EnrollmentSourceVerified            bool   `json:"enrollment_source_verified"`
	FinancialDatabaseMatches            bool   `json:"financial_database_matches"`
	FinancialRowCountMatches            bool   `json:"financial_row_count_matches"`
	FinancialDigestMatches              bool   `json:"financial_digest_matches"`
	FinancialSourceSHA256               string `json:"financial_source_sha256,omitempty"`
	EnrollmentSourceSHA256              string `json:"enrollment_source_sha256,omitempty"`
	ProposedPayments                    int    `json:"proposed_payments"`
	HeldStudents                        int    `json:"held_students"`
	SourcePaymentRows                   int    `json:"source_payment_rows"`
	EvidenceReviewedRows                int    `json:"evidence_reviewed_rows"`
	SamePaymentAliasRows                int    `json:"same_payment_alias_rows"`
	DuplicateRowsHeld                   int    `json:"duplicate_rows_held"`
	PlanAllocationHeldRows              int    `json:"plan_allocation_held_rows"`
	StudentWriteHeldRows                int    `json:"student_write_held_rows"`
	RowsProposedForImport               int    `json:"rows_proposed_for_import"`
	RowsComparedWithTarget              int    `json:"rows_compared_with_target"`
	RowsNotComparedWithTarget           int    `json:"rows_not_compared_with_target"`
	PaymentSourceCoverageValid          bool   `json:"payment_source_coverage_valid"`
	SourceBillingRows                   int    `json:"source_billing_rows"`
	TuitionReviewRows                   int    `json:"tuition_review_rows"`
	TuitionHeldRows                     int    `json:"tuition_held_rows"`
	WriteHeldObligationRows             int    `json:"write_held_obligation_rows"`
	ProposedObligationRows              int    `json:"proposed_obligation_rows"`
	SourceObligationAmountMinor         int64  `json:"source_obligation_amount_minor"`
	TuitionHeldAmountMinor              int64  `json:"tuition_held_amount_minor"`
	WriteHeldObligationAmountMinor      int64  `json:"write_held_obligation_amount_minor"`
	ProposedObligationAmountMinor       int64  `json:"proposed_obligation_amount_minor"`
	VerifiedTargetObligationAmountMinor int64  `json:"verified_target_obligation_amount_minor"`
	BillingSourceCoverageValid          bool   `json:"billing_source_coverage_valid"`
	TargetObligationCoverageValid       bool   `json:"target_obligation_coverage_valid"`
	SourceApplicationRows               int    `json:"source_application_rows"`
	PaidApplicationRows                 int    `json:"paid_application_rows"`
	PendingApplicationRows              int    `json:"pending_application_rows"`
	ApplicationFinancialSourceValid     bool   `json:"application_financial_source_valid"`
	SourceWaitlistRows                  int    `json:"source_waitlist_rows"`
	SourceWaitlistPaymentRows           int    `json:"source_waitlist_payment_rows"`
	WaitlistFinancialSourceValid        bool   `json:"waitlist_financial_source_valid"`
	SourceStudentPaymentsMinor          int64  `json:"source_student_payments_minor"`
	SourceWaitlistPaymentsMinor         int64  `json:"source_waitlist_payments_minor"`
	SourcePaymentAmountMinor            int64  `json:"source_payment_amount_minor"`
	SamePaymentAliasAmountMinor         int64  `json:"same_payment_alias_amount_minor"`
	EconomicSourceAmountMinor           int64  `json:"economic_source_amount_minor"`
	DuplicateHeldAmountMinor            int64  `json:"duplicate_held_amount_minor"`
	PlanHeldAmountMinor                 int64  `json:"plan_held_amount_minor"`
	StudentWriteHeldAmountMinor         int64  `json:"student_write_held_amount_minor"`
	ProposedImportAmountMinor           int64  `json:"proposed_import_amount_minor"`
	VerifiedTargetAmountMinor           int64  `json:"verified_target_amount_minor"`
	NonImportedAmountMinor              int64  `json:"non_imported_amount_minor"`
	SourceAmountsAccounted              bool   `json:"source_amounts_accounted"`
	TargetAmountCoverageValid           bool   `json:"target_amount_coverage_valid"`
	EvidenceFeeRowsReviewed             int    `json:"evidence_fee_rows_reviewed"`
	EvidenceFeeRowsUnknown              int    `json:"evidence_fee_rows_unknown"`
	ReviewedFeeGrossAmountMinor         int64  `json:"reviewed_fee_gross_amount_minor"`
	ReviewedFeeAmountMinor              int64  `json:"reviewed_fee_amount_minor"`
	ReviewedNetAmountMinor              int64  `json:"reviewed_net_amount_minor"`
	PlanHeldFeeAmountMinor              int64  `json:"plan_held_fee_amount_minor"`
	PlanHeldNetAmountMinor              int64  `json:"plan_held_net_amount_minor"`
	StudentWriteHeldFeeAmountMinor      int64  `json:"student_write_held_fee_amount_minor"`
	StudentWriteHeldNetAmountMinor      int64  `json:"student_write_held_net_amount_minor"`
	ProposedImportFeeAmountMinor        int64  `json:"proposed_import_fee_amount_minor"`
	ProposedImportNetAmountMinor        int64  `json:"proposed_import_net_amount_minor"`
	VerifiedTargetFeeAmountMinor        int64  `json:"verified_target_fee_amount_minor"`
	VerifiedTargetNetAmountMinor        int64  `json:"verified_target_net_amount_minor"`
	SourceFeeCoverageComplete           bool   `json:"source_fee_coverage_complete"`
	TargetFeeCoverageValid              bool   `json:"target_fee_coverage_valid"`
	MatchingPaymentGraphs               int    `json:"matching_payment_graphs"`
	MissingPaymentGraphs                int    `json:"missing_payment_graphs"`
	ConflictingPaymentGraphs            int    `json:"conflicting_payment_graphs"`
	AcademyGraphsCompared               int    `json:"academy_graphs_compared"`
	MatchingAcademyGraphs               int    `json:"matching_academy_graphs"`
	MissingAcademyGraphs                int    `json:"missing_academy_graphs"`
	ConflictingAcademyGraphs            int    `json:"conflicting_academy_graphs"`
	AcademyTargetCompared               bool   `json:"academy_target_compared"`
	PaymentsCompared                    int    `json:"payments_compared"`
	MatchingPayments                    int    `json:"matching_payments"`
	MissingPayments                     int    `json:"missing_payments"`
	ConflictingPayments                 int    `json:"conflicting_payments"`
	TransactionsCompared                int    `json:"transactions_compared"`
	MatchingTransactions                int    `json:"matching_transactions"`
	MissingTransactions                 int    `json:"missing_transactions"`
	ConflictingTransactions             int    `json:"conflicting_transactions"`
	AllocationsCompared                 int    `json:"allocations_compared"`
	MatchingAllocations                 int    `json:"matching_allocations"`
	MissingAllocations                  int    `json:"missing_allocations"`
	ConflictingAllocations              int    `json:"conflicting_allocations"`
	ReceiptsCompared                    int    `json:"receipts_compared"`
	MatchingReceipts                    int    `json:"matching_receipts"`
	MissingReceipts                     int    `json:"missing_receipts"`
	ConflictingReceipts                 int    `json:"conflicting_receipts"`
	InstallmentPlansCompared            int    `json:"installment_plans_compared"`
	MatchingInstallmentPlans            int    `json:"matching_installment_plans"`
	MissingInstallmentPlans             int    `json:"missing_installment_plans"`
	ConflictingInstallmentPlans         int    `json:"conflicting_installment_plans"`
	InstallmentsCompared                int    `json:"installments_compared"`
	MatchingInstallments                int    `json:"matching_installments"`
	MissingInstallments                 int    `json:"missing_installments"`
	ConflictingInstallmentsRows         int    `json:"conflicting_installment_rows"`
	TargetCompared                      bool   `json:"target_compared"`
	FinanciallyReconciled               bool   `json:"financially_reconciled"`
	TargetWritten                       bool   `json:"target_written"`
	FullMigrationComplete               bool   `json:"full_migration_complete"`
}

type financialPaymentCoverage struct {
	total, evidenceReviewed, samePaymentAliases, duplicateHeld int
	planHeld, writeHeld, proposed                              int
	studentAmount, waitlistAmount, sourceAmount                int64
	aliasAmount, economicAmount, duplicateHeldAmount           int64
	planHeldAmount, writeHeldAmount, proposedAmount            int64
}

type financialObligationCoverage struct {
	totalRows, tuitionRows, tuitionHeldRows, writeHeldRows, proposedRows int
	totalAmount, tuitionHeldAmount, writeHeldAmount, proposedAmount      int64
}

type financialApplicantCoverage struct {
	applicationRows, paidApplications, pendingApplications int
	waitlistRows, waitlistPaymentRows                      int
	applicationsValid, waitlistValid                       bool
}

// summarizeFinancialApplicantCoverage reports source-side financial status for
// application and waitlist rows. It validates payment-reference/email linkage,
// waitlist totals, and deposit flags; it does not claim target application
// mappings, which are written by a separate signed import run.
func summarizeFinancialApplicantCoverage(source billing.LegacyFinancialSource, cutover time.Time, excluded, reviewed map[string]bool) financialApplicantCoverage {
	checks := billing.ReconcileLegacyFinancialSourceWithReviewedReferences(billing.ExcludeLegacyFinancialPaymentRows(source, excluded), cutover, reviewed)
	c := financialApplicantCoverage{
		applicationRows: len(source.Applications), paidApplications: checks.PaidApplications,
		pendingApplications: checks.PendingApplications, waitlistRows: len(source.Waitlist),
		waitlistPaymentRows: len(source.WaitlistPayments),
		applicationsValid:   checks.PaidApplications+checks.PendingApplications == len(source.Applications),
		waitlistValid:       true,
	}
	for reason, count := range checks.Reasons {
		if count == 0 {
			continue
		}
		if strings.HasPrefix(reason, "application_") || strings.HasPrefix(reason, "paid_application_") || strings.HasPrefix(reason, "pending_application_") {
			c.applicationsValid = false
		}
		if strings.HasPrefix(reason, "waitlist_") {
			c.waitlistValid = false
		}
	}
	return c
}

// summarizeFinancialObligationCoverage partitions every student_billing row
// using the signed tuition and student-write decisions. Source total_due is the
// reviewed historical obligation; this does not infer or silently reprice it.
func summarizeFinancialObligationCoverage(source billing.LegacyFinancialSource, tuition []billing.LegacyTuitionDecision, writes []FinancialWriteDecision) (financialObligationCoverage, error) {
	c := financialObligationCoverage{totalRows: len(source.Bills), tuitionRows: len(tuition)}
	bills := make(map[string]billing.LegacyFinancialBill, len(source.Bills))
	for _, bill := range source.Bills {
		if bill.StudentID == "" || bills[bill.StudentID].StudentID != "" {
			return financialObligationCoverage{}, ErrSource
		}
		bills[bill.StudentID] = bill
	}
	writeDisposition := make(map[string]string, len(writes))
	for _, decision := range writes {
		writeDisposition[decision.SourceStudentID] = decision.Disposition
	}
	seen := make(map[string]bool, len(tuition))
	for _, decision := range tuition {
		bill, ok := bills[decision.SourceID]
		if !ok || seen[decision.SourceID] {
			return financialObligationCoverage{}, ErrSource
		}
		seen[decision.SourceID] = true
		amount, err := strconv.ParseInt(bill.TotalDue, 10, 64)
		if err != nil || amount <= 0 || strconv.FormatInt(amount, 10) != bill.TotalDue || !addFinancialCoverageAmount(&c.totalAmount, amount) {
			return financialObligationCoverage{}, ErrSource
		}
		switch decision.Disposition {
		case "hold":
			c.tuitionHeldRows++
			if !addFinancialCoverageAmount(&c.tuitionHeldAmount, amount) {
				return financialObligationCoverage{}, ErrSource
			}
		case "candidate":
			switch writeDisposition[decision.SourceID] {
			case "hold":
				c.writeHeldRows++
				if !addFinancialCoverageAmount(&c.writeHeldAmount, amount) {
					return financialObligationCoverage{}, ErrSource
				}
			case "propose_write":
				c.proposedRows++
				if !addFinancialCoverageAmount(&c.proposedAmount, amount) {
					return financialObligationCoverage{}, ErrSource
				}
			default:
				return financialObligationCoverage{}, ErrSource
			}
		default:
			return financialObligationCoverage{}, ErrSource
		}
	}
	if len(seen) != len(bills) || c.totalRows != c.tuitionRows || c.totalRows != c.tuitionHeldRows+c.writeHeldRows+c.proposedRows {
		return financialObligationCoverage{}, ErrSource
	}
	accounted := int64(0)
	for _, amount := range []int64{c.tuitionHeldAmount, c.writeHeldAmount, c.proposedAmount} {
		if !addFinancialCoverageAmount(&accounted, amount) {
			return financialObligationCoverage{}, ErrSource
		}
	}
	if accounted != c.totalAmount {
		return financialObligationCoverage{}, ErrSource
	}
	return c, nil
}

// summarizeFinancialPaymentCoverage accounts for every V1 payment-ledger row
// without exposing row identifiers. A row is either a reviewed same-payment
// alias, held by duplicate review, held by the financial plan, held by the
// student write decision, or proposed for import. This is coverage accounting,
// not proof of external evidence authenticity or overall financial balance.
func summarizeFinancialPaymentCoverage(source billing.LegacyFinancialSource, intent VerifiedFinancialWriteIntent, excluded map[string]bool) (financialPaymentCoverage, error) {
	c := financialPaymentCoverage{total: len(source.Payments) + len(source.WaitlistPayments), evidenceReviewed: len(intent.plan.payments.evidence.Rows)}
	amounts := map[string]int64{}
	readRows := func(table string, rows []billing.LegacyFinancialPayment, total *int64) error {
		for _, row := range rows {
			amount, err := strconv.ParseInt(row.Amount, 10, 64)
			if err != nil || amount <= 0 || strconv.FormatInt(amount, 10) != row.Amount {
				return ErrSource
			}
			if _, err := billing.NewMoney(amount, billing.CurrencyNGN); err != nil || !addFinancialCoverageAmount(total, amount) {
				return ErrSource
			}
			amounts[table+":"+row.ID] = amount
		}
		return nil
	}
	if readRows("payment_history", source.Payments, &c.studentAmount) != nil || readRows("waitlist_transactions", source.WaitlistPayments, &c.waitlistAmount) != nil || !addFinancialCoverageAmount(&c.sourceAmount, c.studentAmount) || !addFinancialCoverageAmount(&c.sourceAmount, c.waitlistAmount) {
		return financialPaymentCoverage{}, ErrSource
	}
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
		amount, ok := amounts[key]
		if !ok {
			return financialPaymentCoverage{}, ErrSource
		}
		if aliases[key] {
			c.samePaymentAliases++
			if !addFinancialCoverageAmount(&c.aliasAmount, amount) {
				return financialPaymentCoverage{}, ErrSource
			}
		} else {
			c.duplicateHeld++
			if !addFinancialCoverageAmount(&c.duplicateHeldAmount, amount) {
				return financialPaymentCoverage{}, ErrSource
			}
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
			if !addFinancialCoverageAmount(&c.planHeldAmount, amounts[key]) {
				return financialPaymentCoverage{}, ErrSource
			}
		case "allocate":
			if writeDisposition[allocation.SourceStudentID] == "propose_write" {
				c.proposed++
				if !addFinancialCoverageAmount(&c.proposedAmount, amounts[key]) {
					return financialPaymentCoverage{}, ErrSource
				}
			} else if writeDisposition[allocation.SourceStudentID] == "hold" {
				c.writeHeld++
				if !addFinancialCoverageAmount(&c.writeHeldAmount, amounts[key]) {
					return financialPaymentCoverage{}, ErrSource
				}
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
	c.economicAmount = c.sourceAmount - c.aliasAmount
	accounted := int64(0)
	for _, amount := range []int64{c.duplicateHeldAmount, c.planHeldAmount, c.writeHeldAmount, c.proposedAmount} {
		if !addFinancialCoverageAmount(&accounted, amount) {
			return financialPaymentCoverage{}, ErrSource
		}
	}
	if c.economicAmount < 0 || accounted != c.economicAmount {
		return financialPaymentCoverage{}, ErrSource
	}
	return c, nil
}

func addFinancialCoverageAmount(total *int64, amount int64) bool {
	if total == nil || amount < 0 || *total > math.MaxInt64-amount {
		return false
	}
	*total += amount
	return true
}

// ReconcileFinancialTarget revalidates signed source decisions and compares
// them to an already completed, same-run Billing import. Both databases are
// read only. No missing or divergent records are repaired or adopted.
func ReconcileFinancialTarget(ctx context.Context, v VerifiedAcademyApplyApproval, sourceURL, targetURL string) (FinancialTargetReconciliationReport, error) {
	r := FinancialTargetReconciliationReport{RunID: v.config.RunID, Status: "blocked",
		ReconciliationBlockers: []FinancialReconciliationBlocker{{Category: "report", Code: "report_not_completed"}}}
	if financialTargetApprovalCurrent(v, time.Now()) != nil {
		return r, ErrConfig
	}
	intent := v.intent
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	c := v.config.Config
	conn, sourceTx, sourceName, err := openSource(ctx, sourceURL)
	if err != nil {
		return r, err
	}
	defer conn.Close(context.Background())
	defer sourceTx.Rollback(context.Background())
	var source billing.LegacyFinancialSource
	// Financial and enrollment hashes must describe the same source instant,
	// including when an operator changes V1 after this snapshot is established.
	fs, err := readFinancialSource(ctx, sourceTx, sourceName, c.CutoverAt, func(s billing.LegacyFinancialSource) { source = s })
	r.FinancialDatabaseMatches = err == nil && fs.Snapshot.Database == c.SourceDatabase && fs.Snapshot.matchesPin(c)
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
	applicants := summarizeFinancialApplicantCoverage(source, c.CutoverAt, excluded, reviewed)
	r.SourceApplicationRows = applicants.applicationRows
	r.PaidApplicationRows = applicants.paidApplications
	r.PendingApplicationRows = applicants.pendingApplications
	r.ApplicationFinancialSourceValid = applicants.applicationsValid
	r.SourceWaitlistRows = applicants.waitlistRows
	r.SourceWaitlistPaymentRows = applicants.waitlistPaymentRows
	r.WaitlistFinancialSourceValid = applicants.waitlistValid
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
	r.SourceStudentPaymentsMinor = coverage.studentAmount
	r.SourceWaitlistPaymentsMinor = coverage.waitlistAmount
	r.SourcePaymentAmountMinor = coverage.sourceAmount
	r.SamePaymentAliasAmountMinor = coverage.aliasAmount
	r.EconomicSourceAmountMinor = coverage.economicAmount
	r.DuplicateHeldAmountMinor = coverage.duplicateHeldAmount
	r.PlanHeldAmountMinor = coverage.planHeldAmount
	r.StudentWriteHeldAmountMinor = coverage.writeHeldAmount
	r.ProposedImportAmountMinor = coverage.proposedAmount
	r.NonImportedAmountMinor = coverage.duplicateHeldAmount + coverage.planHeldAmount + coverage.writeHeldAmount
	r.SourceAmountsAccounted = coverage.economicAmount == coverage.duplicateHeldAmount+coverage.planHeldAmount+coverage.writeHeldAmount+coverage.proposedAmount
	fees, err := summarizeFinancialFeeCoverage(intent.plan.payments.evidence.Rows, intent.plan.config.Allocations, intent.config.Students)
	if err != nil {
		return r, err
	}
	r.EvidenceFeeRowsReviewed, r.EvidenceFeeRowsUnknown = fees.reviewed, fees.unknown
	r.ReviewedFeeGrossAmountMinor, r.ReviewedFeeAmountMinor, r.ReviewedNetAmountMinor = fees.reviewedGross, fees.reviewedFee, fees.reviewedNet
	r.PlanHeldFeeAmountMinor, r.PlanHeldNetAmountMinor = fees.planHeldFee, fees.planHeldNet
	r.StudentWriteHeldFeeAmountMinor, r.StudentWriteHeldNetAmountMinor = fees.writeHeldFee, fees.writeHeldNet
	r.ProposedImportFeeAmountMinor, r.ProposedImportNetAmountMinor = fees.proposedFee, fees.proposedNet
	r.SourceFeeCoverageComplete = fees.reviewed > 0 && fees.unknown == 0 && coverage.duplicateHeld == 0 && fees.reviewed == coverage.evidenceReviewed && fees.reviewedGross == coverage.economicAmount
	obligations, err := summarizeFinancialObligationCoverage(source, intent.plan.tuition.config.Students, intent.config.Students)
	if err != nil {
		return r, ErrSource
	}
	r.SourceBillingRows = obligations.totalRows
	r.TuitionReviewRows = obligations.tuitionRows
	r.TuitionHeldRows = obligations.tuitionHeldRows
	r.WriteHeldObligationRows = obligations.writeHeldRows
	r.ProposedObligationRows = obligations.proposedRows
	r.SourceObligationAmountMinor = obligations.totalAmount
	r.TuitionHeldAmountMinor = obligations.tuitionHeldAmount
	r.WriteHeldObligationAmountMinor = obligations.writeHeldAmount
	r.ProposedObligationAmountMinor = obligations.proposedAmount
	r.BillingSourceCoverageValid = obligations.totalRows == obligations.tuitionRows && obligations.totalRows == obligations.tuitionHeldRows+obligations.writeHeldRows+obligations.proposedRows && obligations.totalAmount == obligations.tuitionHeldAmount+obligations.writeHeldAmount+obligations.proposedAmount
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
	es, err := readAcademyEnrollmentRows(ctx, sourceTx, sourceName, c.CutoverAt, func(s enrollmentSourceStudent) { students[stringValue(s.ID)] = s })
	if err != nil || !es.Snapshot.matchesPin(intent.enrollment.config.Config) || es.Snapshot.Rows != intent.enrollment.config.SourceRows || es.Snapshot.SHA256 != intent.enrollment.config.SourceSHA256 {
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
		for _, graph := range graphs {
			r.ExpectedRunMappingRows += len(academyApplyMappings(c, collectionSources, graph))
		}
		if tx.QueryRow(ctx, `SELECT count(*) FROM shared.legacy_id_mappings WHERE created_by_run_id=$1::uuid`, c.RunID).Scan(&r.ActualRunMappingRows) != nil {
			return ErrUnavailable
		}
		r.RunMappingsMatch = r.ActualRunMappingRows == int64(r.ExpectedRunMappingRows)
		if !r.RunMappingsMatch {
			return ErrTarget
		}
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
			var academyPresent, academyMatches bool
			if g.Installments == nil {
				proof, proofErr := legacyenrollment.Settlement(g.Enrollment, g.Financial.Payment)
				if proofErr != nil {
					return ErrConfig
				}
				academyPresent, academyMatches, err = academy.InspectLegacyEnrollmentGraph(ctx, tx, g.Enrollment, proof)
			} else {
				proof, proofErr := legacyenrollment.InstallmentProof(*g.Installments, *g.Financial.Installments)
				if proofErr != nil {
					return ErrConfig
				}
				academyPresent, academyMatches, err = academy.InspectLegacyInstallmentEnrollment(ctx, tx, *g.Installments, proof)
			}
			if err != nil {
				return ErrUnavailable
			}
			r.AcademyGraphsCompared++
			if !academyPresent {
				r.MissingAcademyGraphs++
			} else if !academyMatches {
				r.ConflictingAcademyGraphs++
			} else {
				r.MatchingAcademyGraphs++
			}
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
				if !addFinancialCoverageAmount(&r.VerifiedTargetObligationAmountMinor, g.Financial.Payment.Payment.AmountDue.MinorUnits) {
					return ErrSource
				}
				for _, collection := range g.Financial.Payment.Collections {
					if !addFinancialCoverageAmount(&r.VerifiedTargetAmountMinor, collection.Transaction.Amount.MinorUnits) {
						return ErrSource
					}
					net, err := collection.Transaction.NetAmount()
					if err != nil || !addFinancialCoverageAmount(&r.VerifiedTargetFeeAmountMinor, collection.Transaction.Fee.MinorUnits) || !addFinancialCoverageAmount(&r.VerifiedTargetNetAmountMinor, net.MinorUnits) {
						return ErrSource
					}
				}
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
	// Inspection can outlive an initially valid review (for example while
	// waiting on database locks). Revalidate the complete signed chain at
	// publication time, before setting any final target coverage flags.
	if err := ctx.Err(); err != nil {
		return r, safeError(ctx, err)
	}
	if financialTargetApprovalCurrent(v, time.Now()) != nil {
		return r, ErrConfig
	}
	r.PaymentSourceCoverageValid = r.PaymentSourceCoverageValid && r.RowsComparedWithTarget == r.RowsProposedForImport
	r.TargetAmountCoverageValid = r.VerifiedTargetAmountMinor == r.ProposedImportAmountMinor && r.ConflictingPaymentGraphs == 0 && r.MissingPaymentGraphs == 0
	r.TargetFeeCoverageValid = r.TargetAmountCoverageValid && fees.proposedUnknown == 0 && r.VerifiedTargetFeeAmountMinor == r.ProposedImportFeeAmountMinor && r.VerifiedTargetNetAmountMinor == r.ProposedImportNetAmountMinor
	r.TargetObligationCoverageValid = r.BillingSourceCoverageValid && r.VerifiedTargetObligationAmountMinor == r.ProposedObligationAmountMinor && r.ConflictingPaymentGraphs == 0 && r.MissingPaymentGraphs == 0
	r.AcademyTargetCompared = r.AcademyGraphsCompared == r.ProposedPayments && r.MatchingAcademyGraphs == r.ProposedPayments && r.MissingAcademyGraphs == 0 && r.ConflictingAcademyGraphs == 0
	if r.MatchingPaymentGraphs == r.ProposedPayments && r.MissingPaymentGraphs == 0 && r.ConflictingPaymentGraphs == 0 && r.AcademyTargetCompared {
		r.Status = "billing_target_graphs_match"
		r.TargetCompared = true
	} else {
		r.Status = "billing_target_discrepancies"
		if r.MissingPaymentGraphs == 0 && r.ConflictingPaymentGraphs == 0 && !r.AcademyTargetCompared {
			r.Status = "academy_target_discrepancies"
		}
	}
	r.RowsNotComparedWithTarget = r.SourcePaymentRows - r.RowsComparedWithTarget
	r.ReconciliationBlockers = financialReconciliationBlockers(r)
	// This report covers only signed, proposed Academy/Billing graphs. External
	// provider authenticity and all other source entities remain unverified.
	return r, nil
}

func financialTargetApprovalCurrent(v VerifiedAcademyApplyApproval, now time.Time) error {
	if v.validate(now) != nil {
		return ErrConfig
	}
	// The embedded duplicate-reference review has its own expiry. It is
	// validated during source selection but must also remain current here.
	payments := v.intent.plan.payments
	if payments.evidence.Version >= 3 && (!payments.referenceReview.verified || payments.referenceReview.config.validate(now) != nil) {
		return ErrConfig
	}
	return nil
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
