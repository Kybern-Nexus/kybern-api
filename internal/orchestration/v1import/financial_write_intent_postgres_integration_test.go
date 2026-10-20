package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/legacyenrollment"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

// Called from the actual Identity/catalogue/financial CLI journey. All
// destination provenance comes from real imports, never hand-written mappings.
func testFinancialWriteIntentCLI(t *testing.T, c FinancialTuitionReview, p FinancialPlanReview, binary string, env, planPaths []string, priv ed25519.PrivateKey, sp, tp *database.Pool, apply ...string) {
	t.Helper()
	ctx := t.Context()
	var previouslyGranted bool
	if err := tp.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.role_permissions rp JOIN auth.roles r ON r.id=rp.role_id JOIN auth.permissions p ON p.id=rp.permission_id WHERE r.role_key='migration.reviewer' AND p.permission_key='academy.enrollment.administer')`).Scan(&previouslyGranted); err != nil {
		t.Fatal(err)
	}
	grant := func() {
		t.Helper()
		if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='academy.enrollment.administer' ON CONFLICT DO NOTHING`); err != nil {
			t.Fatal(err)
		}
	}
	revoke := func() {
		t.Helper()
		if _, err := tp.Exec(ctx, `DELETE FROM auth.role_permissions rp USING auth.roles r,auth.permissions p WHERE rp.role_id=r.id AND rp.permission_id=p.id AND r.role_key='migration.reviewer' AND p.permission_key='academy.enrollment.administer'`); err != nil {
			t.Fatal(err)
		}
	}
	grant()
	defer func() {
		if !previouslyGranted {
			revoke()
		}
	}()
	e := AcademyEnrollmentReview{Config: p.Config, ReviewedAt: p.ReviewedAt, Students: []AcademyEnrollmentDecision{{SourceID: c.Students[0].SourceID, UserID: c.Students[0].UserID, CourseID: c.Students[0].CourseID, Status: academy.EnrollmentStatusActive, Disposition: "candidate", EvidenceRef: "migration/private-enrollment"}}}
	e.Scope = AcademyEnrollmentReviewScope
	e.Version = 1
	e.SourceRows = c.EnrollmentSourceRows
	e.SourceSHA256 = c.EnrollmentSourceSHA256
	for _, held := range c.Students[1:] {
		e.Students = append(e.Students, AcademyEnrollmentDecision{SourceID: held.SourceID, Disposition: "hold", HoldReason: "source_state_unresolved", EvidenceRef: "migration/held-enrollment"})
	}
	// Renewed fee bundles also exercise the explicitly reviewed Academy lifecycle
	// through the actual signed intent/native Billing preview compatibility path.
	feeBytes, err := os.ReadFile(planPaths[4])
	if err != nil {
		t.Fatal(err)
	}
	var feeDocument FinancialEvidenceDocument
	if json.Unmarshal(feeBytes, &feeDocument) != nil {
		t.Fatal("invalid fee fixture")
	}
	if feeDocument.Version >= 2 {
		e.Version = 2
		if err := tp.QueryRow(ctx, `SELECT cohort_id::text FROM academy.courses WHERE id=$1::uuid`, e.Students[0].CourseID).Scan(&e.Students[0].CohortID); err != nil {
			t.Fatal(err)
		}
		e.Students[0].Lifecycle = reviewedLifecycle(feeDocument.Rows[0].SettledAt)
	}
	eraw, _ := json.Marshal(e)
	rawPlan, err := os.ReadFile(planPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	sha := func(raw []byte) string { d := sha256.Sum256(raw); return hex.EncodeToString(d[:]) }
	intent := FinancialWriteIntent{Config: p.Config, ReviewedAt: time.Now().Add(-time.Microsecond), EnrollmentReviewSHA256: sha(eraw), FinancialPlanSHA256: sha(rawPlan)}
	intent.Version = 1
	intent.Scope = FinancialWriteIntentScope
	digest, err := FinancialWriteProposalDigest(intent.EnrollmentReviewSHA256, intent.FinancialPlanSHA256, c.Students[0].SourceID)
	if err != nil {
		t.Fatal(err)
	}
	intent.Students = []FinancialWriteDecision{{SourceStudentID: c.Students[0].SourceID, Disposition: "propose_write", ProposalSHA256: digest, EvidenceRef: "approval/private-write-proposal"}}
	for _, held := range c.Students[1:] {
		intent.Students = append(intent.Students, FinancialWriteDecision{SourceStudentID: held.SourceID, Disposition: "hold", HoldReason: "prerequisite_held", EvidenceRef: "approval/held-enrollment"})
	}
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "intent.json"), filepath.Join(dir, "intent.sig"), filepath.Join(dir, "enrollment.json"), filepath.Join(dir, "enrollment.sig")}
	write := func() {
		t.Helper()
		raw, _ := json.Marshal(intent)
		for i, data := range [][]byte{raw, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))), eraw, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, eraw)))} {
			if err := os.WriteFile(paths[i], data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	write()
	projectionMode := false
	academyMode := false
	applyMode := false
	applyPaths := []string{filepath.Join(dir, "apply.json"), filepath.Join(dir, "apply.sig")}
	// Verify signed fixture stages independently before exercising the binary.
	read := func(i int) []byte {
		t.Helper()
		raw, err := os.ReadFile(planPaths[i])
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	signature := func(i int) []byte {
		t.Helper()
		sig, err := base64.StdEncoding.DecodeString(string(read(i)))
		if err != nil {
			t.Fatal(err)
		}
		return sig
	}
	key := priv.Public().(ed25519.PublicKey)
	verifiedPayment, err := VerifyFinancialEvidenceReview(read(2), signature(3), key, read(4), time.Now())
	if err != nil {
		t.Fatal("payment fixture verification", err)
	}
	verifiedTuition, err := VerifyFinancialTuitionReview(read(5), signature(6), key, time.Now())
	if err != nil {
		t.Fatal("tuition fixture verification", err)
	}
	verifiedPlan, err := VerifyFinancialPlanReview(read(0), signature(1), key, verifiedPayment, verifiedTuition, time.Now())
	if err != nil {
		t.Fatal("plan fixture verification", err)
	}
	verifiedEnrollment, err := VerifyAcademyEnrollmentReview(eraw, ed25519.Sign(priv, eraw), key, time.Now())
	if err != nil {
		t.Fatal("enrollment fixture verification", err)
	}
	intentRaw, _ := json.Marshal(intent)
	originalIntent := intent
	originalIntent.Students = append([]FinancialWriteDecision(nil), intent.Students...)
	verifiedIntent, err := VerifyFinancialWriteIntent(intentRaw, ed25519.Sign(priv, intentRaw), key, verifiedEnrollment, verifiedPlan, time.Now())
	if err != nil {
		t.Fatal("intent fixture verification", err)
	}
	fingerprint := func() string {
		t.Helper()
		var a, b string
		if err := sp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(s)::text v FROM students s UNION ALL SELECT row_to_json(b)::text FROM student_billing b UNION ALL SELECT row_to_json(p)::text FROM payment_history p UNION ALL SELECT row_to_json(w)::text FROM waitlist w UNION ALL SELECT row_to_json(t)::text FROM waitlist_transactions t) s`).Scan(&a); err != nil {
			t.Fatal(err)
		}
		if err := tp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (
			SELECT row_to_json(e)::text v FROM academy.applications e
			UNION ALL SELECT row_to_json(p)::text FROM academy.application_profiles p
			UNION ALL SELECT row_to_json(e)::text FROM academy.enrollments e
			UNION ALL SELECT row_to_json(r)::text FROM academy.seat_reservations r
			UNION ALL SELECT row_to_json(l)::text FROM academy.enrollment_payment_locks l
			UNION ALL SELECT row_to_json(r)::text FROM academy.legacy_enrollment_receipts r
			UNION ALL SELECT row_to_json(r)::text FROM academy.legacy_installment_enrollment_receipts r
			UNION ALL SELECT row_to_json(p)::text FROM billing.payments p
			UNION ALL SELECT row_to_json(t)::text FROM billing.transactions t
			UNION ALL SELECT row_to_json(r)::text FROM billing.receipts r
			UNION ALL SELECT row_to_json(a)::text FROM billing.allocations a
			UNION ALL SELECT row_to_json(p)::text FROM billing.installment_plans p
			UNION ALL SELECT row_to_json(i)::text FROM billing.installments i
			UNION ALL SELECT row_to_json(r)::text FROM billing.legacy_installment_receipts r
			UNION ALL SELECT row_to_json(r)::text FROM auth.role_assignments r
			UNION ALL SELECT row_to_json(r)::text FROM auth.role_permissions r
			UNION ALL SELECT row_to_json(r)::text FROM shared.legacy_id_mappings r
			UNION ALL SELECT row_to_json(o)::text FROM shared.outbox_events o) s`).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return a + b
	}
	run := func(success bool) FinancialWriteIntentReport {
		t.Helper()
		before := fingerprint()
		args := append([]string{"validate-financial-write-intent"}, paths...)
		if projectionMode {
			args[0] = "preview-financial-projection"
		}
		if academyMode {
			args[0] = "preview-academy-projection"
		}
		if applyMode {
			args = append([]string{"validate-academy-apply-approval"}, applyPaths...)
			args = append(args, paths...)
		}
		args = append(args, planPaths...)
		command := exec.CommandContext(ctx, binary, args...)
		command.Env = env
		var out, diagnostics bytes.Buffer
		command.Stdout = &out
		command.Stderr = &diagnostics
		err := command.Run()
		if success != (err == nil) {
			t.Fatalf("write intent CLI success=%t failed: %v %s", success, err, diagnostics.String())
		}
		if fingerprint() != before {
			t.Fatal("read-only intent changed source/target")
		}
		for _, private := range []string{c.ActorID, c.Students[0].SourceID, c.Students[0].UserID, c.Students[0].CourseID, digest, "approval/private-write-proposal", "private-payment-ref", paths[0]} {
			if strings.Contains(out.String()+diagnostics.String(), private) {
				t.Fatal("private intent content leaked")
			}
		}
		var r FinancialWriteIntentReport
		if success {
			if json.Unmarshal(out.Bytes(), &r) != nil || !r.SignatureBindingsValidated || !r.PrerequisitesRechecked || r.ApplyEnabled || r.TargetWritten || r.FullMigrationComplete {
				t.Fatal("incorrect read-only report")
			}
			if applyMode {
				var approval AcademyApplyApprovalReport
				if json.Unmarshal(out.Bytes(), &approval) != nil || !approval.ApplyApprovalValidated || !approval.DedicatedPermissionVerified || !approval.AcademyProjectionValidated || approval.EnrollmentGraphs != r.ProposedWrites || approval.Status != "academy_apply_approval_validated_read_only" {
					t.Fatal("incorrect read-only apply approval")
				}
			} else if academyMode {
				var projection AcademyProjectionReport
				full, installments := 0, r.ProposedWrites
				if p.InstallmentDecisions[0].Disposition == "full_payment" {
					full, installments = r.ProposedWrites, 0
				}
				if json.Unmarshal(out.Bytes(), &projection) != nil || !projection.AcademyProjectionValidated || projection.EnrollmentGraphs != r.ProposedWrites || projection.InstallmentEnrollmentGraphs != installments || projection.FullPaymentGraphs != full || projection.CurrentPaymentLocks != 0 {
					t.Fatal("incorrect Academy projection counts")
				}
			} else if projectionMode {
				var projection FinancialProjectionReport
				installments := r.ProposedWrites
				collections := 0
				for _, allocation := range p.Allocations {
					if allocation.Disposition == "allocate" && allocation.SourceStudentID == c.Students[0].SourceID {
						collections++
					}
				}
				if p.InstallmentDecisions[0].Disposition == "full_payment" {
					installments = 0
				}
				if json.Unmarshal(out.Bytes(), &projection) != nil || !projection.ProjectionValidated || projection.PaymentGraphs != r.ProposedWrites || projection.InstallmentGraphs != installments || projection.Collections != collections {
					t.Fatalf("incorrect native projection counts: %+v", projection)
				}
			}
		}
		return r
	}
	if r := run(true); r.ProposedWrites != 1 || r.Held != len(c.Students)-1 {
		t.Fatal("missing write proposal count")
	}
	run(true)
	var evidenceDocument FinancialEvidenceDocument
	if json.Unmarshal(read(4), &evidenceDocument) != nil {
		t.Fatal("invalid evidence fixture")
	}
	projectionMode = true
	if evidenceDocument.Version == 1 {
		run(false) // Unknown fees cannot be materialized, even with write intent.
		academyMode = true
		run(false)
		academyMode = false
		projectionMode = false
	} else {
		run(true)
		academyMode = true
		run(true)
		run(true)
		// Prove projected native records bind to the real persistence adapter in
		// an isolated transaction, then deliberately roll it all back. The CLI
		// never invokes a writer and no application/import journal is invented.
		var sourceURL string
		for _, value := range env {
			if strings.HasPrefix(value, "KYBERN_V1_DATABASE_URL=") {
				sourceURL = strings.TrimPrefix(value, "KYBERN_V1_DATABASE_URL=")
			}
		}
		var financialSource billing.LegacyFinancialSource
		if _, err := inspectFinancialSource(ctx, sourceURL, intent.CutoverAt, func(s billing.LegacyFinancialSource) { financialSource = s }); err != nil {
			t.Fatal(err)
		}
		graphs, err := MaterializeFinancialPayments(verifiedIntent, financialSource, time.Now().UTC().Truncate(time.Microsecond))
		if err != nil || len(graphs) != 1 {
			t.Fatal("native persistence projection", err)
		}
		before := fingerprint()
		rollback := errors.New("projection verification rollback")
		err = tp.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := billing.LockLegacyInstallments(ctx, tx); err != nil {
				return err
			}
			var present, matches bool
			var err error
			if graphs[0].Installments == nil {
				if err := billing.ImportLegacyPayment(ctx, tx, graphs[0].Payment); err != nil {
					return err
				}
				present, matches, err = billing.InspectLegacyPaymentGraph(ctx, tx, graphs[0].Payment)
			} else {
				if err := billing.ImportLegacyInstallments(ctx, tx, *graphs[0].Installments); err != nil {
					return err
				}
				present, matches, err = billing.InspectLegacyInstallments(ctx, tx, *graphs[0].Installments)
			}
			if err != nil {
				return err
			}
			if !present || !matches {
				return errors.New("projected native content mismatch")
			}
			return rollback
		})
		if !errors.Is(err, rollback) || fingerprint() != before {
			t.Fatal("native projection rollback failed", err)
		}
		academyGraphs, err := MaterializeAcademyEnrollments(verifiedIntent, financialSource, time.Now().UTC().Truncate(time.Microsecond))
		if err != nil || len(academyGraphs) != 1 {
			t.Fatal("Academy native projection", err)
		}
		g := academyGraphs[0]
		err = tp.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := billing.LockLegacyInstallments(ctx, tx); err != nil {
				return err
			}
			if err := academy.LockLegacyInstallmentEnrollments(ctx, tx); err != nil {
				return err
			}
			if g.Installments == nil {
				proof, err := legacyenrollment.Settlement(g.Enrollment, g.Financial.Payment)
				if err != nil {
					return err
				}
				if err := billing.ImportLegacyPayment(ctx, tx, g.Financial.Payment); err != nil {
					return err
				}
				if err := academy.ImportLegacyEnrollment(ctx, tx, g.Enrollment, proof, time.Now().UTC().Truncate(time.Microsecond)); err != nil {
					return err
				}
				if err := inspectAppliedAcademyGraph(ctx, tx, g); err != nil {
					return err
				}
				return rollback
			}
			if err := billing.ImportLegacyInstallments(ctx, tx, *g.Financial.Installments); err != nil {
				return err
			}
			proof, err := legacyenrollment.InstallmentProof(*g.Installments, *g.Financial.Installments)
			if err != nil {
				return err
			}
			if err := academy.ImportLegacyInstallmentEnrollment(ctx, tx, *g.Installments, proof, time.Now().UTC().Truncate(time.Microsecond)); err != nil {
				return err
			}
			present, matches, err := academy.InspectLegacyInstallmentEnrollment(ctx, tx, *g.Installments, proof)
			if err != nil {
				return err
			}
			if !present || !matches {
				return errors.New("projected Academy native content mismatch")
			}
			return rollback
		})
		if !errors.Is(err, rollback) || fingerprint() != before {
			t.Fatal("Academy projection rollback failed", err)
		}
		// A fresh, valid signature cannot override Billing's threshold instant.
		originalBytes, originalIntent := eraw, intent
		wrong := e
		wrong.Students = append([]AcademyEnrollmentDecision(nil), e.Students...)
		lifecycle := *e.Students[0].Lifecycle
		lifecycle.PaymentConfirmedAt = lifecycle.PaymentConfirmedAt.Add(time.Second)
		lifecycle.EnrollmentCreatedAt, lifecycle.ActivatedAt = lifecycle.PaymentConfirmedAt, lifecycle.PaymentConfirmedAt
		wrong.Students[0].Lifecycle = &lifecycle
		eraw, _ = json.Marshal(wrong)
		intent.EnrollmentReviewSHA256 = sha(eraw)
		intent.Students = append([]FinancialWriteDecision(nil), originalIntent.Students...)
		intent.Students[0].ProposalSHA256, err = FinancialWriteProposalDigest(intent.EnrollmentReviewSHA256, intent.FinancialPlanSHA256, c.Students[0].SourceID)
		if err != nil {
			t.Fatal(err)
		}
		write()
		run(false)
		eraw, intent = originalBytes, originalIntent
		write()
		approval := academyApplyConfig(verifiedIntent)
		approvalRaw, _ := json.Marshal(approval)
		for i, data := range [][]byte{approvalRaw, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, approvalRaw)))} {
			if err := os.WriteFile(applyPaths[i], data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		var existingGrants int
		if err := tp.QueryRow(ctx, `SELECT count(*) FROM auth.role_permissions rp JOIN auth.permissions p ON p.id=rp.permission_id WHERE p.permission_key=$1`, PermissionApplyAcademyImport).Scan(&existingGrants); err != nil || existingGrants != 0 {
			t.Fatal("apply permission automatically granted", err)
		}
		grantApply := func() {
			t.Helper()
			if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key=$1`, PermissionApplyAcademyImport); err != nil {
				t.Fatal(err)
			}
		}
		revokeApply := func() {
			t.Helper()
			if _, err := tp.Exec(ctx, `DELETE FROM auth.role_permissions rp USING auth.permissions p WHERE rp.permission_id=p.id AND p.permission_key=$1`, PermissionApplyAcademyImport); err != nil {
				t.Fatal(err)
			}
		}
		applyMode = true
		run(false) // General Identity/Academy review authority is insufficient.
		grantApply()
		run(true)
		run(true)
		revokeApply()
		run(false) // Current authorization, never cached signature authority.
		grantApply()
		if err := os.WriteFile(applyPaths[0], append(approvalRaw, ' '), 0600); err != nil {
			t.Fatal(err)
		}
		run(false)
		if err := os.WriteFile(applyPaths[0], approvalRaw, 0600); err != nil {
			t.Fatal(err)
		}
		run(true)
		revokeApply()
		applyMode = false
	}
	intent.Students[0].ProposalSHA256 = strings.Repeat("a", 64)
	write()
	run(false)
	intent.Students[0].ProposalSHA256 = digest
	write()
	revoke()
	run(false)
	grant()
	var originalSourceTime string
	if err := sp.QueryRow(ctx, `SELECT created_at::text FROM public.payment_history WHERE id::text='1'`).Scan(&originalSourceTime); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, `UPDATE public.payment_history SET created_at=$1 WHERE id::text='1'`, p.CutoverAt.Add(-time.Second).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := sp.Exec(ctx, `UPDATE public.payment_history SET created_at=$1 WHERE id::text='1'`, originalSourceTime); err != nil {
		t.Fatal(err)
	}
	// Bind unchanged exact bytes; whitespace after signing is also substitution.
	if err := os.WriteFile(paths[2], append(eraw, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	run(false)
	write()
	intent.Students[0] = FinancialWriteDecision{SourceStudentID: c.Students[0].SourceID, Disposition: "hold", HoldReason: "lifecycle_evidence_pending", EvidenceRef: "approval/hold"}
	write()
	if r := run(true); r.Held != len(c.Students) || r.ProposedWrites != 0 {
		t.Fatal("hold silently promoted")
	}
	if len(apply) > 0 {
		intent = originalIntent
		write()
		writerPaths := append(paths, planPaths...)
		testAcademyWriterCLI(t, verifiedIntent, binary, env, writerPaths, priv, sp, tp, apply[0] == "expiry")
	}
}
