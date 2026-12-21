package v1import

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/google/uuid"
)

func testAcademyWriterCLI(t *testing.T, v VerifiedFinancialWriteIntent, binary string, env, paths []string, key ed25519.PrivateKey, source, target *database.Pool, mode string) {
	t.Helper()
	ctx := t.Context()
	// Only the isolated destination is writable; the V1 connection remains
	// PostgreSQL-enforced read-only throughout the compiled CLI journey.
	env = append([]string(nil), env...)
	for i, value := range env {
		if strings.HasPrefix(value, "KYBERN_IMPORT_DATABASE_URL=") {
			env[i] = strings.ReplaceAll(value, "&default_transaction_read_only=on", "")
		}
	}
	a := academyApplyConfig(v)
	raw, _ := json.Marshal(a)
	dir := t.TempDir()
	approval := []string{filepath.Join(dir, "approval.json"), filepath.Join(dir, "approval.sig")}
	for i, content := range [][]byte{raw, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, raw)))} {
		if err := os.WriteFile(approval[i], content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	sourceFingerprint := func() string {
		t.Helper()
		var value string
		if err := source.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(r)::text v FROM public.students r UNION ALL SELECT row_to_json(r)::text FROM public.student_billing r UNION ALL SELECT row_to_json(r)::text FROM public.payment_history r UNION ALL SELECT row_to_json(r)::text FROM public.waitlist r UNION ALL SELECT row_to_json(r)::text FROM public.waitlist_transactions r UNION ALL SELECT row_to_json(r)::text FROM public.cohort_applications r) s`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	silentFingerprint := func() string {
		t.Helper()
		var value string
		if err := target.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(r)::text v FROM auth.role_assignments r UNION ALL SELECT row_to_json(r)::text FROM shared.outbox_events r) s`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	fingerprint := func() string {
		t.Helper()
		var result string
		if err := target.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (
		SELECT row_to_json(r)::text v FROM shared.import_runs r
		UNION ALL SELECT row_to_json(r)::text FROM shared.import_checkpoints r
		UNION ALL SELECT row_to_json(r)::text FROM shared.import_completions r
		UNION ALL SELECT row_to_json(r)::text FROM shared.legacy_id_mappings r
		UNION ALL SELECT row_to_json(r)::text FROM academy.applications r
		UNION ALL SELECT row_to_json(r)::text FROM academy.application_profiles r
		UNION ALL SELECT row_to_json(r)::text FROM academy.enrollments r
		UNION ALL SELECT row_to_json(r)::text FROM academy.seat_reservations r
		UNION ALL SELECT row_to_json(r)::text FROM academy.enrollment_payment_locks r
		UNION ALL SELECT row_to_json(r)::text FROM academy.legacy_enrollment_receipts r
		UNION ALL SELECT row_to_json(r)::text FROM academy.legacy_installment_enrollment_receipts r
		UNION ALL SELECT row_to_json(r)::text FROM billing.payments r
		UNION ALL SELECT row_to_json(r)::text FROM billing.transactions r
		UNION ALL SELECT row_to_json(r)::text FROM billing.allocations r
		UNION ALL SELECT row_to_json(r)::text FROM billing.receipts r
		UNION ALL SELECT row_to_json(r)::text FROM billing.installment_plans r
		UNION ALL SELECT row_to_json(r)::text FROM billing.installments r
		UNION ALL SELECT row_to_json(r)::text FROM billing.legacy_installment_receipts r
		UNION ALL SELECT row_to_json(r)::text FROM auth.role_assignments r
		UNION ALL SELECT row_to_json(r)::text FROM shared.outbox_events r) s`).Scan(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	run := func(success, writes bool) AcademyApplyReport {
		t.Helper()
		before := fingerprint()
		sourceBefore, silentBefore := sourceFingerprint(), silentFingerprint()
		args := append([]string{"apply-academy-enrollments"}, approval...)
		args = append(args, paths...)
		command := exec.CommandContext(ctx, binary, args...)
		command.Env = env
		var out, diagnostics bytes.Buffer
		command.Stdout, command.Stderr = &out, &diagnostics
		err := command.Run()
		if (err == nil) != success {
			t.Fatalf("apply success=%t: %v %s", success, err, diagnostics.String())
		}
		if !writes && before != fingerprint() {
			t.Fatal("failed/replayed writer changed data")
		}
		if sourceBefore != sourceFingerprint() || silentBefore != silentFingerprint() {
			t.Fatal("writer changed source, access or outbox")
		}
		for _, private := range []string{v.config.ActorID, v.config.Students[0].SourceStudentID, "private-payment-ref", "private-student@example.test"} {
			if strings.Contains(out.String()+diagnostics.String(), private) {
				t.Fatal("private writer output")
			}
		}
		var report AcademyApplyReport
		if success && (json.Unmarshal(out.Bytes(), &report) != nil || !report.ApplyEnabled || report.TargetWritten != writes || report.StudentRolesAssigned || report.BillingReconciled || report.FullMigrationComplete) {
			t.Fatal("incorrect writer report", out.String())
		}
		return report
	}
	execSQL := func(q string, args ...any) {
		t.Helper()
		if _, err := target.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	grant := func() {
		execSQL(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key=$1 ON CONFLICT DO NOTHING`, PermissionApplyAcademyImport)
	}
	revoke := func() {
		execSQL(`DELETE FROM auth.role_permissions rp USING auth.permissions p WHERE rp.permission_id=p.id AND p.permission_key=$1`, PermissionApplyAcademyImport)
	}
	run(false, false) // Review alone cannot authorize writes.
	grant()
	testStudentAccessCLI(t, v, binary, env, approval, paths, key, source, target, true)
	// Capacity failure happens after Billing insertion: every row/journal rolls back.
	var capacity int
	if err := target.QueryRow(ctx, `SELECT capacity FROM academy.cohorts WHERE id=$1::uuid`, v.enrollment.config.Students[0].CohortID).Scan(&capacity); err != nil {
		t.Fatal(err)
	}
	execSQL(`UPDATE academy.cohorts SET capacity=1 WHERE id=$1::uuid`, v.enrollment.config.Students[0].CohortID)
	// A real current held reservation occupies the one available seat.
	competingApp, reservation := uuid.NewString(), uuid.NewString()
	var heldUser string
	if err := target.QueryRow(ctx, `SELECT target_id::text FROM shared.legacy_id_mappings WHERE source_entity_type='students' AND source_id=$1 AND target_entity_type='auth.users'`, v.config.Students[1].SourceStudentID).Scan(&heldUser); err != nil {
		t.Fatal(err)
	}
	if err := target.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `INSERT INTO academy.applications(id,cohort_id,course_id,applicant_user_id,payment_plan,status,started_at,submitted_at,created_at,updated_at) VALUES($1,$2,$3,$4,'full','payment_pending',now()-interval '1 hour',now()-interval '1 hour',now()-interval '1 hour',now()-interval '1 hour')`, competingApp, v.enrollment.config.Students[0].CohortID, v.enrollment.config.Students[0].CourseID, heldUser); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO academy.seat_reservations(id,application_id,cohort_id,course_id,user_id,status,reserved_at,expires_at,created_at,updated_at) SELECT $1::uuid,a.id,a.cohort_id,a.course_id,a.applicant_user_id,'held',a.created_at,now()+interval '1 hour',a.created_at,a.created_at FROM academy.applications a WHERE id=$2::uuid`, reservation, competingApp)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	run(false, false)
	execSQL(`UPDATE academy.seat_reservations SET expires_at=reserved_at+interval '1 second',updated_at=now() WHERE id=$1::uuid`, reservation)
	// Use tuition drift as another late bounded target failure without synthetic applications.
	var tuition int64
	if err := target.QueryRow(ctx, `SELECT tuition_amount_minor FROM academy.courses WHERE id=$1::uuid`, v.enrollment.config.Students[0].CourseID).Scan(&tuition); err != nil {
		t.Fatal(err)
	}
	execSQL(`UPDATE academy.courses SET tuition_amount_minor=tuition_amount_minor+1 WHERE id=$1::uuid`, v.enrollment.config.Students[0].CourseID)
	run(false, false)
	execSQL(`UPDATE academy.courses SET tuition_amount_minor=$2 WHERE id=$1::uuid`, v.enrollment.config.Students[0].CourseID, tuition)
	execSQL(`UPDATE academy.cohorts SET capacity=$2 WHERE id=$1::uuid`, v.enrollment.config.Students[0].CohortID, capacity)
	expiryMode := mode == "expiry"
	if expiryMode {
		// Sign a genuinely short-lived approval before the first committed
		// import. Its exact digest, not a modified verified struct, is journaled.
		a.ExpiresAt = time.Now().UTC().Add(8 * time.Second)
		raw, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		for i, content := range [][]byte{raw, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, raw)))} {
			if err := os.WriteFile(approval[i], content, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	started := time.Now()
	// Two independent operator processes compete for the same run. Table/run
	// locks permit one commit and one verified replay, never duplicate receipts.
	type result struct {
		report      AcademyApplyReport
		err         error
		diagnostics string
	}
	results := make(chan result, 2)
	beforeSource, beforeSilent := sourceFingerprint(), silentFingerprint()
	for range 2 {
		go func() {
			args := append([]string{"apply-academy-enrollments"}, approval...)
			args = append(args, paths...)
			command := exec.CommandContext(ctx, binary, args...)
			command.Env = env
			var out, diagnostics bytes.Buffer
			command.Stdout, command.Stderr = &out, &diagnostics
			err := command.Run()
			var report AcademyApplyReport
			if err == nil {
				err = json.Unmarshal(out.Bytes(), &report)
			}
			results <- result{report, err, diagnostics.String()}
		}()
	}
	imported, replayed := 0, 0
	for range 2 {
		result := <-results
		if result.err != nil {
			t.Fatal("concurrent CLI apply", result.err, result.diagnostics)
		}
		if result.report.Held != len(v.config.Students)-1 || result.report.StudentRolesAssigned || result.report.BillingReconciled || result.report.FullMigrationComplete {
			t.Fatal("concurrent report overclaimed")
		}
		imported += result.report.Imported
		replayed += result.report.Replayed
	}
	if imported != 1 || replayed != 1 || beforeSource != sourceFingerprint() || beforeSilent != silentFingerprint() {
		t.Fatal("concurrent import duplicated or changed source/access/events")
	}
	r := run(true, false)
	if r.Replayed != 1 || r.Imported != 0 {
		t.Fatal("repeat run duplicated import")
	}
	var issued time.Time
	if err := target.QueryRow(ctx, `SELECT created_at FROM shared.import_runs WHERE id=$1::uuid`, v.config.RunID).Scan(&issued); err != nil || issued.Before(started) {
		t.Fatal("run issuance time", err)
	}
	var receiptTime time.Time
	if err := target.QueryRow(ctx, `SELECT issued_at FROM billing.receipts WHERE number=$1`, v.plan.config.ReceiptDecisions[0].Number).Scan(&receiptTime); err != nil {
		t.Fatal(err)
	}
	if d := v.plan.config.ReceiptDecisions[0]; d.Disposition == "reissue" {
		if !receiptTime.Equal(issued) {
			t.Fatal("reissue did not retain actual issuance time")
		}
	} else if !receiptTime.Equal(*v.plan.config.ReceiptDecisions[0].IssuedAt) {
		t.Fatal("historical receipt date changed")
	}
	if _, err := target.Exec(ctx, `UPDATE shared.import_runs SET created_at=now() WHERE id=$1::uuid`, v.config.RunID); err == nil {
		t.Fatal("journal initial issuance is mutable")
	}
	// Compare the completed financial target before later pending-application
	// tests deliberately add source applications and invalidate the signed hash.
	before, sourceBefore := fingerprint(), sourceFingerprint()
	args := append([]string{"reconcile-financial-target"}, approval...)
	args = append(args, paths...)
	if expiryMode {
		testFinancialReconciliationExpiryCLI(t, binary, args, env, a.ExpiresAt, target, sourceFingerprint, fingerprint)
		return
	}
	command := exec.CommandContext(ctx, binary, args...)
	command.Env = env
	var out, diagnostics bytes.Buffer
	command.Stdout, command.Stderr = &out, &diagnostics
	if err := command.Run(); err != nil {
		t.Fatalf("financial target reconciliation CLI: %v stdout=%s stderr=%s", err, out.String(), diagnostics.String())
	}
	if fingerprint() != before || sourceFingerprint() != sourceBefore {
		t.Fatal("financial target reconciliation changed source or target state")
	}
	for _, private := range []string{v.config.ActorID, v.config.Students[0].SourceStudentID, "private-payment-ref", paths[0]} {
		if strings.Contains(out.String()+diagnostics.String(), private) {
			t.Fatal("financial target reconciliation leaked private data")
		}
	}
	var reconciliation FinancialTargetReconciliationReport
	installments := v.plan.config.InstallmentDecisions[0].Disposition == "installments"
	expectedPlans, expectedInstallments := 0, 0
	if installments {
		expectedPlans, expectedInstallments = 1, len(v.plan.config.InstallmentDecisions[0].Plan.Installments)
	}
	if json.Unmarshal(out.Bytes(), &reconciliation) != nil || reconciliation.Status != "billing_target_graphs_match" || !reconciliation.ImportRunVerified || !reconciliation.SourceSnapshotVerified || !reconciliation.FinancialSourceVerified || !reconciliation.EnrollmentSourceVerified || !reconciliation.TargetPermissionsVerified || reconciliation.TargetPermissionsChecked != 6 || !reconciliation.ImportRunFound || !reconciliation.ImportScopeMatches || !reconciliation.ImportDigestMatches || !reconciliation.ImportRowsMatch || !reconciliation.ImportBatchSizeMatches || !reconciliation.ImportCompleted || !reconciliation.RunMappingsMatch || reconciliation.ExpectedRunMappingRows == 0 || reconciliation.ActualRunMappingRows != int64(reconciliation.ExpectedRunMappingRows) || !reconciliation.TargetCompared || reconciliation.FinanciallyReconciled || reconciliation.TargetWritten || reconciliation.FullMigrationComplete || reconciliation.ProposedPayments != 1 || reconciliation.HeldStudents != len(v.config.Students)-1 || !reconciliation.PaymentSourceCoverageValid || reconciliation.RowsComparedWithTarget != reconciliation.TransactionsCompared || reconciliation.RowsNotComparedWithTarget != reconciliation.SourcePaymentRows-reconciliation.RowsComparedWithTarget || reconciliation.SourcePaymentRows != reconciliation.SamePaymentAliasRows+reconciliation.DuplicateRowsHeld+reconciliation.PlanAllocationHeldRows+reconciliation.StudentWriteHeldRows+reconciliation.RowsProposedForImport || reconciliation.EvidenceReviewedRows != reconciliation.PlanAllocationHeldRows+reconciliation.StudentWriteHeldRows+reconciliation.RowsProposedForImport || !reconciliation.SourceAmountsAccounted || reconciliation.SourcePaymentAmountMinor != reconciliation.SourceStudentPaymentsMinor+reconciliation.SourceWaitlistPaymentsMinor || reconciliation.EconomicSourceAmountMinor != reconciliation.SourcePaymentAmountMinor-reconciliation.SamePaymentAliasAmountMinor || reconciliation.NonImportedAmountMinor != reconciliation.DuplicateHeldAmountMinor+reconciliation.PlanHeldAmountMinor+reconciliation.StudentWriteHeldAmountMinor || reconciliation.EconomicSourceAmountMinor != reconciliation.NonImportedAmountMinor+reconciliation.ProposedImportAmountMinor || !reconciliation.TargetAmountCoverageValid || reconciliation.VerifiedTargetAmountMinor != reconciliation.ProposedImportAmountMinor || !reconciliation.BillingSourceCoverageValid || !reconciliation.TargetObligationCoverageValid || reconciliation.SourceBillingRows != reconciliation.TuitionReviewRows || reconciliation.SourceBillingRows != reconciliation.TuitionHeldRows+reconciliation.WriteHeldObligationRows+reconciliation.ProposedObligationRows || reconciliation.SourceObligationAmountMinor != reconciliation.TuitionHeldAmountMinor+reconciliation.WriteHeldObligationAmountMinor+reconciliation.ProposedObligationAmountMinor || reconciliation.VerifiedTargetObligationAmountMinor != reconciliation.ProposedObligationAmountMinor || reconciliation.MatchingPaymentGraphs != 1 || reconciliation.MissingPaymentGraphs != 0 || reconciliation.ConflictingPaymentGraphs != 0 || reconciliation.PaymentsCompared != 1 || reconciliation.MatchingPayments != 1 || reconciliation.TransactionsCompared != 1 || reconciliation.MatchingTransactions != 1 || reconciliation.AllocationsCompared != 1 || reconciliation.MatchingAllocations != 1 || reconciliation.ReceiptsCompared != 1 || reconciliation.MatchingReceipts != 1 || reconciliation.InstallmentPlansCompared != expectedPlans || reconciliation.MatchingInstallmentPlans != expectedPlans || reconciliation.InstallmentsCompared != expectedInstallments || reconciliation.MatchingInstallments != expectedInstallments {
		t.Fatalf("incorrect financial target report: %s", out.String())
	}
	if reconciliation.SourceApplicationRows != reconciliation.PaidApplicationRows+reconciliation.PendingApplicationRows || !reconciliation.ApplicationFinancialSourceValid || !reconciliation.WaitlistFinancialSourceValid {
		t.Fatalf("application or waitlist source financial checks were not reported: %+v", reconciliation)
	}
	if reconciliation.AcademyGraphsCompared != 1 || reconciliation.MatchingAcademyGraphs != 1 || reconciliation.MissingAcademyGraphs != 0 || reconciliation.ConflictingAcademyGraphs != 0 || !reconciliation.AcademyTargetCompared {
		t.Fatalf("paid Academy graph was not compared: %+v", reconciliation)
	}
	assertFinancialBlocker(t, reconciliation, "scope", "external_authenticity_not_established_by_report", true)
	assertFinancialBlocker(t, reconciliation, "scope", "artifact_integrity_not_checked_by_target_report", true)
	assertFinancialBlocker(t, reconciliation, "held", "tuition_rows_held", true)
	assertFinancialBlocker(t, reconciliation, "target", "target_graphs_do_not_match", false)
	assertFinancialBlocker(t, reconciliation, "target", "target_fee_net_coverage_incomplete", false)
	assertFinancialBlocker(t, reconciliation, "report", "report_not_completed", false)
	fees, feeErr := summarizeFinancialFeeCoverage(v.plan.payments.evidence.Rows, v.plan.config.Allocations, v.config.Students)
	if feeErr != nil || !reconciliation.TargetFeeCoverageValid || reconciliation.EvidenceFeeRowsReviewed != fees.reviewed || reconciliation.EvidenceFeeRowsUnknown != fees.unknown || reconciliation.ReviewedFeeGrossAmountMinor != fees.reviewedGross || reconciliation.ReviewedFeeAmountMinor != fees.reviewedFee || reconciliation.ReviewedNetAmountMinor != fees.reviewedNet || reconciliation.PlanHeldFeeAmountMinor != fees.planHeldFee || reconciliation.PlanHeldNetAmountMinor != fees.planHeldNet || reconciliation.StudentWriteHeldFeeAmountMinor != fees.writeHeldFee || reconciliation.StudentWriteHeldNetAmountMinor != fees.writeHeldNet || reconciliation.ProposedImportFeeAmountMinor != fees.proposedFee || reconciliation.ProposedImportNetAmountMinor != fees.proposedNet || reconciliation.VerifiedTargetFeeAmountMinor != 150 || reconciliation.VerifiedTargetNetAmountMinor != reconciliation.VerifiedTargetAmountMinor-150 || reconciliation.VerifiedTargetFeeAmountMinor != reconciliation.ProposedImportFeeAmountMinor || reconciliation.VerifiedTargetNetAmountMinor != reconciliation.ProposedImportNetAmountMinor || reconciliation.ReviewedFeeGrossAmountMinor != reconciliation.ReviewedFeeAmountMinor+reconciliation.ReviewedNetAmountMinor {
		t.Fatalf("fee and net reconciliation is incomplete: %+v, %v", reconciliation, feeErr)
	}
	if reconciliation.SourceFeeCoverageComplete != (fees.unknown == 0 && reconciliation.DuplicateRowsHeld == 0 && fees.reviewedGross == reconciliation.EconomicSourceAmountMinor) {
		t.Fatalf("fee coverage concealed unreviewed source rows: %+v", reconciliation)
	}
	testFinancialReconciliationSharedSnapshotCLI(t, binary, args, env, v.config.Students[0].SourceStudentID, source, sourceFingerprint, fingerprint)
	// Billing can still match when the linked learner profile has changed.
	// The combined target flag must expose that Academy discrepancy without
	// modifying the edited profile or certifying overall reconciliation.
	applicationID := financialEntityID(v.config.Config, "application", "students", v.config.Students[0].SourceStudentID)
	var originalGoal *string
	if err := target.QueryRow(ctx, `SELECT learning_goal FROM academy.application_profiles WHERE application_id=$1::uuid`, applicationID).Scan(&originalGoal); err != nil {
		t.Fatal(err)
	}
	if _, err := target.Exec(ctx, `UPDATE academy.application_profiles SET learning_goal=CASE WHEN learning_goal='Reconciliation drift fixture' THEN 'Different reconciliation drift' ELSE 'Reconciliation drift fixture' END WHERE application_id=$1::uuid`, applicationID); err != nil {
		t.Fatal(err)
	}
	academyDriftFingerprint := fingerprint()
	command = exec.CommandContext(ctx, binary, args...)
	command.Env = env
	out.Reset()
	diagnostics.Reset()
	command.Stdout, command.Stderr = &out, &diagnostics
	if err := command.Run(); err != nil || json.Unmarshal(out.Bytes(), &reconciliation) != nil || fingerprint() != academyDriftFingerprint || sourceFingerprint() != sourceBefore || reconciliation.Status != "academy_target_discrepancies" || reconciliation.TargetCompared || reconciliation.AcademyTargetCompared || reconciliation.AcademyGraphsCompared != 1 || reconciliation.ConflictingAcademyGraphs != 1 || reconciliation.MatchingAcademyGraphs != 0 || reconciliation.MatchingPaymentGraphs != 1 || !reconciliation.TargetAmountCoverageValid || reconciliation.TargetWritten || reconciliation.FinanciallyReconciled {
		t.Fatalf("paid Academy drift was not reported read-only: err=%v output=%s diagnostics=%s", err, out.String(), diagnostics.String())
	}
	assertFinancialBlocker(t, reconciliation, "target", "target_graphs_do_not_match", true)
	assertFinancialBlocker(t, reconciliation, "target", "target_payment_amount_coverage_incomplete", false)
	if _, err := target.Exec(ctx, `UPDATE academy.application_profiles SET learning_goal=$2 WHERE application_id=$1::uuid`, applicationID, originalGoal); err != nil {
		t.Fatal(err)
	}
	// Exact inspection must surface an extra target transaction without
	// repairing it or exposing any external reference.
	paymentID := financialEntityID(v.config.Config, "payment", "students", v.config.Students[0].SourceStudentID)
	driftTransaction := uuid.NewString()
	if _, err := target.Exec(ctx, `INSERT INTO billing.transactions(id,payment_id,provider,provider_reference,amount_minor,fee_minor,currency,status,status_changed_at,created_at,updated_at) VALUES($1::uuid,$2::uuid,'manual',$3,1,0,'NGN','pending',now(),now(),now())`, driftTransaction, paymentID, "reconcile-test-"+driftTransaction); err != nil {
		t.Fatal(err)
	}
	corruptedFingerprint := fingerprint()
	command = exec.CommandContext(ctx, binary, args...)
	command.Env = env
	out.Reset()
	diagnostics.Reset()
	command.Stdout, command.Stderr = &out, &diagnostics
	if err := command.Run(); err != nil {
		t.Fatalf("financial target drift report should be produced: %v %s", err, diagnostics.String())
	}
	if fingerprint() != corruptedFingerprint || json.Unmarshal(out.Bytes(), &reconciliation) != nil || reconciliation.Status != "billing_target_discrepancies" || reconciliation.TargetCompared || reconciliation.TargetAmountCoverageValid || reconciliation.VerifiedTargetAmountMinor != 0 || reconciliation.TargetObligationCoverageValid || reconciliation.VerifiedTargetObligationAmountMinor != 0 || reconciliation.ConflictingPaymentGraphs != 1 || reconciliation.ConflictingPayments != 1 || reconciliation.ConflictingTransactions != 1 || reconciliation.ConflictingAllocations != 1 || reconciliation.ConflictingReceipts != 1 || reconciliation.FinanciallyReconciled || reconciliation.TargetWritten {
		t.Fatalf("target drift was not reported read-only: %s", out.String())
	}
	for _, code := range []string{"target_graphs_do_not_match", "target_payment_amount_coverage_incomplete", "target_fee_net_coverage_incomplete", "target_obligation_amount_coverage_incomplete"} {
		assertFinancialBlocker(t, reconciliation, "target", code, true)
	}
	if reconciliation.TargetFeeCoverageValid || reconciliation.VerifiedTargetFeeAmountMinor != 0 || reconciliation.VerifiedTargetNetAmountMinor != 0 || reconciliation.ProposedImportFeeAmountMinor != 150 {
		t.Fatalf("conflicting target graph incorrectly contributed verified fee/net amounts: %+v", reconciliation)
	}
	if _, err := target.Exec(ctx, `DELETE FROM billing.transactions WHERE id=$1::uuid`, driftTransaction); err != nil {
		t.Fatal(err)
	}
	// Exact graph matching alone is insufficient if the same import run wrote
	// additional mappings outside the reviewed projections.
	extraTargetID := uuid.NewString()
	if _, err := target.Exec(ctx, `INSERT INTO shared.legacy_id_mappings(source_system,source_entity_type,source_id,target_entity_type,target_id,mapping_method,created_by_run_id) VALUES('kybern_v1','students','unreviewed-extra','billing.payments',$1::uuid,'synthetic',$2::uuid)`, extraTargetID, v.config.RunID); err != nil {
		t.Fatal("insert extra mapping fixture", err)
	}
	corruptedFingerprint, sourceBeforeExtra := fingerprint(), sourceFingerprint()
	command = exec.CommandContext(ctx, binary, args...)
	command.Env = env
	out.Reset()
	diagnostics.Reset()
	command.Stdout, command.Stderr = &out, &diagnostics
	if err := command.Run(); err == nil || fingerprint() != corruptedFingerprint || sourceFingerprint() != sourceBeforeExtra || json.Unmarshal(out.Bytes(), &reconciliation) != nil || reconciliation.RunMappingsMatch || reconciliation.ActualRunMappingRows != int64(reconciliation.ExpectedRunMappingRows+1) {
		t.Fatalf("extra same-run mapping was not rejected read-only: err=%v output=%s diagnostics=%s", err, out.String(), diagnostics.String())
	}
	assertFinancialBlocker(t, reconciliation, "report", "report_not_completed", true)
	if len(reconciliation.ReconciliationBlockers) != 1 {
		t.Fatal("incomplete report claimed a complete blocker assessment")
	}
	testStudentAccessCLI(t, v, binary, env, approval, paths, key, source, target, false)
	revoke()
	run(false, false) // Replay still requires current authority.
	grant()
	execSQL(`UPDATE academy.application_profiles SET learning_goal='Changed after import' WHERE application_id=$1::uuid`, financialEntityID(v.config.Config, "application", "students", v.config.Students[0].SourceStudentID))
	run(false, false) // Never reset later user edits.
	testPendingApplicationCLI(t, v, binary, env, key, source, target, mode == "pending-expiry")
	if mode == "full" {
		testCapstoneHistoryCLI(t, v, binary, env, key, source, target)
		testLearningSessionsCLI(t, v, binary, env, key, source, target)
		testAssignmentHistoryImportCLI(t, v, binary, env, key, source, target)
	}
}
