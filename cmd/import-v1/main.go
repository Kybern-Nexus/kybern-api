// import-v1 runs explicitly scoped, reviewed V1 migration rehearsals.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/v1import"
)

const usage = `Usage:
  import-v1 validate-assignment-media-binding BINDING.json BINDING.sig MEDIA.json MEDIA.sig
  import-v1 bind-assignment-media BINDING.json BINDING.sig MEDIA.json MEDIA.sig
  import-v1 reconcile-assignment-media-binding BINDING.json BINDING.sig MEDIA.json MEDIA.sig
  import-v1 validate-assignment-media-copy REVIEW.json SIGNATURE.base64
  import-v1 copy-assignment-media REVIEW.json SIGNATURE.base64
  import-v1 verify-assignment-media-copy REVIEW.json SIGNATURE.base64
  import-v1 validate-assignment-history-import REVIEW.json SIGNATURE.base64
  import-v1 apply-assignment-history-import REVIEW.json SIGNATURE.base64
  import-v1 reconcile-assignment-history-import REVIEW.json SIGNATURE.base64
  import-v1 inspect
  import-v1 validate CONFIG.json SIGNATURE.base64
  import-v1 apply CONFIG.json SIGNATURE.base64
  import-v1 inspect-identity
  import-v1 inspect-learning-sessions
  import-v1 validate-learning-sessions REVIEW.json SIGNATURE.base64
  import-v1 apply-learning-sessions REVIEW.json SIGNATURE.base64
  import-v1 reconcile-learning-sessions REVIEW.json SIGNATURE.base64
  import-v1 inspect-capstone-history
  import-v1 validate-capstone-history REVIEW.json SIGNATURE.base64
  import-v1 apply-capstone-history REVIEW.json SIGNATURE.base64
  import-v1 reconcile-capstone-history REVIEW.json SIGNATURE.base64
  import-v1 inspect-pending-applications
  import-v1 validate-pending-applications REVIEW.json SIGNATURE.base64
  import-v1 apply-pending-applications REVIEW.json SIGNATURE.base64
  import-v1 reconcile-pending-applications REVIEW.json SIGNATURE.base64
  import-v1 validate-applicant-identities REVIEW.json SIGNATURE.base64
  import-v1 apply-applicant-identities REVIEW.json SIGNATURE.base64
  import-v1 inspect-academy-cohorts CUTOVER_RFC3339
  import-v1 inspect-academy-curriculum CUTOVER_RFC3339
  import-v1 inspect-academy-assignments CUTOVER_RFC3339
  import-v1 inspect-academy-enrollments CUTOVER_RFC3339
  import-v1 reconcile-financial-source CUTOVER_RFC3339
  import-v1 validate-financial-reference-review REVIEW.json SIGNATURE.base64
  import-v1 validate-financial-evidence REVIEW.json SIGNATURE.base64 EVIDENCE.json
  import-v1 verify-financial-artifacts REVIEW.json SIGNATURE.base64 EVIDENCE.json ARTIFACT_DIR
  import-v1 validate-financial-tuition REVIEW.json SIGNATURE.base64
  import-v1 validate-financial-plan PLAN.json SIGNATURE.base64 PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json TUITION_REVIEW.json TUITION_SIGNATURE.base64
  import-v1 validate-financial-write-intent INTENT.json INTENT_SIGNATURE.base64 ENROLLMENT.json ENROLLMENT_SIGNATURE.base64 PLAN.json PLAN_SIGNATURE.base64 PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json TUITION_REVIEW.json TUITION_SIGNATURE.base64
  import-v1 preview-financial-projection INTENT.json INTENT_SIGNATURE.base64 ENROLLMENT.json ENROLLMENT_SIGNATURE.base64 PLAN.json PLAN_SIGNATURE.base64 PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json TUITION_REVIEW.json TUITION_SIGNATURE.base64
  import-v1 reconcile-financial-target APPROVAL.json APPROVAL_SIGNATURE.base64 INTENT.json INTENT_SIGNATURE.base64 ENROLLMENT.json ENROLLMENT_SIGNATURE.base64 PLAN.json PLAN_SIGNATURE.base64 PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json TUITION_REVIEW.json TUITION_SIGNATURE.base64
  import-v1 preview-academy-projection INTENT.json INTENT_SIGNATURE.base64 ENROLLMENT.json ENROLLMENT_SIGNATURE.base64 PLAN.json PLAN_SIGNATURE.base64 PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json TUITION_REVIEW.json TUITION_SIGNATURE.base64
  import-v1 validate-academy-apply-approval APPROVAL.json APPROVAL_SIGNATURE.base64 INTENT.json INTENT_SIGNATURE.base64 ENROLLMENT.json ENROLLMENT_SIGNATURE.base64 PLAN.json PLAN_SIGNATURE.base64 PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json TUITION_REVIEW.json TUITION_SIGNATURE.base64
  import-v1 apply-academy-enrollments APPROVAL.json APPROVAL_SIGNATURE.base64 INTENT.json INTENT_SIGNATURE.base64 ENROLLMENT.json ENROLLMENT_SIGNATURE.base64 PLAN.json PLAN_SIGNATURE.base64 PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json TUITION_REVIEW.json TUITION_SIGNATURE.base64
  import-v1 apply-student-access ACCESS.json ACCESS_SIGNATURE.base64 APPROVAL.json APPROVAL_SIGNATURE.base64 INTENT.json INTENT_SIGNATURE.base64 ENROLLMENT.json ENROLLMENT_SIGNATURE.base64 PLAN.json PLAN_SIGNATURE.base64 PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json TUITION_REVIEW.json TUITION_SIGNATURE.base64
  import-v1 validate-academy-enrollments REVIEW.json SIGNATURE.base64
  import-v1 validate-academy-assignment-history REVIEW.json SIGNATURE.base64
  import-v1 validate-academy-catalogue REVIEW.json SIGNATURE.base64
  import-v1 validate-academy-curriculum REVIEW.json SIGNATURE.base64
  import-v1 record-academy-approval REVIEW.json SIGNATURE.base64
  import-v1 apply-academy-catalogue REVIEW.json SIGNATURE.base64
  import-v1 archive-academy REVIEW.json SIGNATURE.base64
  import-v1 verify-academy-archive RUN_ID
  import-v1 purge-academy-archive RUN_ID
  import-v1 validate-identity REVIEW.json SIGNATURE.base64
  import-v1 apply-identity REVIEW.json SIGNATURE.base64
  import-v1 audit-identity-readiness REVIEW.json SIGNATURE.base64
  import-v1 validate-identity-roles REVIEW.json SIGNATURE.base64
  import-v1 apply-identity-roles REVIEW.json SIGNATURE.base64
  import-v1 validate-workforce-roster ROSTER.json SIGNATURE.base64
  import-v1 apply-workforce-roster ROSTER.json SIGNATURE.base64

Implemented scopes: consulting_contacts, identity_principals, identity_roles,
workforce_roster (rehearsal only).
inspect reads V1 and prints a count/checksum for review.
validate verifies the signed snapshot and actor without target writes.
apply imports or replays contacts using the signed transaction mode:
  version 1: whole-stage rollback; version 2: bounded batches with resume.
Identity version 1 is review-only. Signed version 2 enables bounded principal
and credential imports with resume. A separate signed identity_roles review
authorizes historical administrator/instructor assignments. Workforce requires
its own signed roster; no CMP access or tokens are imported or messages sent.
audit-identity-readiness reads current account-state counts for a completed,
signed version-2 principal run. It does not test email delivery or sign-in.
validate-workforce-roster checks an explicit signed staff roster against imported
Identity subjects and Workforce conflicts, read-only. Signed roster version 2
explicitly permits apply-workforce-roster: atomic historical staff import with
immutable receipts and safe replay, without messages or product grants.
inspect-academy-cohorts reports bounded aggregate V1 cohort readiness and a
snapshot checksum; it creates no cohorts/courses and does not archive routing data.
validate-academy-catalogue binds that snapshot to reviewed schedules, pricing and
owner references, read-only. It does not approve curricula or instructor access.
record-academy-approval stores signed version-2 migration-time approval evidence.
inspect-academy-assignments inventories definition/submission review needs without
writing assignments, checking enrollment or approving grades and files.
apply-academy-catalogue requires a separate version-3, version-4 or version-5 signature and matching
recorded approval. It atomically imports the catalogue and instructor access;
version-4 requires exact signed archive proof and archive key/directory settings;
version-3 archive obligations and version-3/4 session/assignment obligations block apply.
Version-5 explicitly defers native history import only after exact version-2 archive
proof preserves pending week recordings, assignment instructions and due dates.
It does not import those fields into operational sessions or assignments.
archive-academy version-1 exports only reviewed routing values and transcripts into an
encrypted owner-only local archive with an explicit 180-day signed retention.
Separately signed archive version-2 with preserve_pending_academy_history also
preserves pending week recording links, assignment instructions and due dates.
verify-academy-archive checks integrity without printing source content.
purge-academy-archive removes only an authenticated archive whose deadline passed.

Environment:
  KYBERN_V1_DATABASE_URL       Read-only V1 snapshot connection
  KYBERN_IMPORT_DATABASE_URL   Migrated rehearsal target connection
  KYBERN_IMPORT_REVIEW_KEY     Trusted Ed25519 public key (base64)
  KYBERN_IMPORT_ARCHIVE_KEY    Separate random 32-byte encryption key (base64)
  KYBERN_IMPORT_ARCHIVE_DIR    Existing private directory (mode 0700)

This command does not perform a full V1 migration or production cutover.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, env func(string) string, out, diagnostics io.Writer) int {
	if len(args) > 0 && (args[0] == "validate-assignment-media-binding" || args[0] == "bind-assignment-media" || args[0] == "reconcile-assignment-media-binding") {
		return runAssignmentMediaBinding(ctx, args, env, out, diagnostics)
	}
	if len(args) > 0 && (args[0] == "validate-assignment-media-copy" || args[0] == "copy-assignment-media" || args[0] == "verify-assignment-media-copy") {
		return runAssignmentMedia(ctx, args, env, out, diagnostics)
	}
	if len(args) > 0 && (args[0] == "validate-assignment-history-import" || args[0] == "apply-assignment-history-import" || args[0] == "reconcile-assignment-history-import") {
		return runAssignmentHistoryImport(ctx, args, env, out, diagnostics)
	}
	if len(args) > 0 && (args[0] == "inspect-learning-sessions" || args[0] == "validate-learning-sessions" || args[0] == "apply-learning-sessions" || args[0] == "reconcile-learning-sessions") {
		return runLearningSessions(ctx, args, env, out, diagnostics)
	}
	if len(args) > 0 && (args[0] == "inspect-capstone-history" || args[0] == "validate-capstone-history" || args[0] == "apply-capstone-history" || args[0] == "reconcile-capstone-history") {
		return runCapstoneHistory(ctx, args, env, out, diagnostics)
	}
	if len(args) > 0 && (args[0] == "validate-applicant-identities" || args[0] == "apply-applicant-identities") {
		return runApplicantIdentities(ctx, args, env, out, diagnostics)
	}
	if len(args) > 0 && (args[0] == "inspect-pending-applications" || args[0] == "validate-pending-applications" || args[0] == "apply-pending-applications" || args[0] == "reconcile-pending-applications") {
		return runPendingApplications(ctx, args, env, out, diagnostics)
	}
	if len(args) > 0 && args[0] == "validate-financial-plan" {
		return runFinancialPlan(ctx, args, env, out, diagnostics)
	}
	if len(args) > 0 && (args[0] == "validate-financial-write-intent" || args[0] == "validate-academy-apply-approval" || args[0] == "apply-academy-enrollments" || args[0] == "apply-student-access" || args[0] == "reconcile-financial-target") {
		return runFinancialWriteIntent(ctx, args, env, out, diagnostics)
	}
	if len(args) > 0 && (args[0] == "preview-financial-projection" || args[0] == "preview-academy-projection") {
		return runFinancialWriteIntentMode(ctx, args, env, out, diagnostics, true)
	}
	if len(args) > 0 && args[0] == "validate-financial-tuition" {
		return runFinancialTuition(ctx, args, env, out, diagnostics)
	}
	if len(args) > 0 && (args[0] == "validate-financial-evidence" || args[0] == "verify-financial-artifacts") {
		return runFinancialEvidence(ctx, args, env, out, diagnostics)
	}
	if len(args) > 0 && args[0] == "validate-financial-reference-review" {
		return runFinancialReferenceReview(ctx, args, env, out, diagnostics)
	}
	if len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h") {
		fmt.Fprint(out, usage)
		return 0
	}
	if len(args) == 1 && args[0] == "inspect" {
		snapshot, err := v1import.Inspect(ctx, env("KYBERN_V1_DATABASE_URL"))
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		if json.NewEncoder(out).Encode(snapshot) != nil {
			return 1
		}
		return 0
	}
	if len(args) == 1 && args[0] == "inspect-identity" {
		inspection, err := v1import.InspectIdentity(ctx, env("KYBERN_V1_DATABASE_URL"))
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		if json.NewEncoder(out).Encode(inspection) != nil {
			return 1
		}
		return 0
	}
	rolesMode := len(args) > 0 && (args[0] == "validate-identity-roles" || args[0] == "apply-identity-roles")
	if len(args) == 2 && (args[0] == "verify-academy-archive" || args[0] == "purge-academy-archive") {
		key, e := base64.StdEncoding.DecodeString(env("KYBERN_IMPORT_ARCHIVE_KEY"))
		trusted, e2 := base64.StdEncoding.DecodeString(env("KYBERN_IMPORT_REVIEW_KEY"))
		if e != nil || e2 != nil || len(key) != 32 || len(trusted) != ed25519.PublicKeySize {
			fmt.Fprintln(diagnostics, "invalid archive key configuration")
			return 2
		}
		defer clear(key)
		r, e := v1import.MaintainAcademyArchive(env("KYBERN_IMPORT_ARCHIVE_DIR"), args[1], key, trusted, args[0] == "purge-academy-archive")
		if json.NewEncoder(out).Encode(r) != nil {
			return 1
		}
		if e != nil {
			fmt.Fprintln(diagnostics, e)
			return 1
		}
		return 0
	}
	if len(args) == 2 && (args[0] == "inspect-academy-curriculum" || args[0] == "inspect-academy-assignments" || args[0] == "inspect-academy-enrollments" || args[0] == "reconcile-financial-source") {
		cutover, err := time.Parse(time.RFC3339Nano, args[1])
		if err != nil || cutover.IsZero() || cutover.After(time.Now()) {
			fmt.Fprintln(diagnostics, "invalid cutover timestamp")
			return 2
		}
		var report any
		if args[0] == "reconcile-financial-source" {
			report, err = v1import.ReconcileFinancialSource(ctx, env("KYBERN_V1_DATABASE_URL"), cutover)
		} else if args[0] == "inspect-academy-assignments" {
			report, err = v1import.InspectAcademyAssignments(ctx, env("KYBERN_V1_DATABASE_URL"), cutover)
		} else if args[0] == "inspect-academy-enrollments" {
			report, err = v1import.InspectAcademyEnrollments(ctx, env("KYBERN_V1_DATABASE_URL"), cutover)
		} else {
			report, err = v1import.InspectAcademyCurriculum(ctx, env("KYBERN_V1_DATABASE_URL"), cutover)
		}
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		if json.NewEncoder(out).Encode(report) != nil {
			return 1
		}
		return 0
	}
	if len(args) == 2 && args[0] == "inspect-academy-cohorts" {
		cutover, err := time.Parse(time.RFC3339Nano, args[1])
		if err != nil || cutover.IsZero() || cutover.After(time.Now()) {
			fmt.Fprintln(diagnostics, "invalid cutover timestamp")
			return 2
		}
		report, err := v1import.InspectAcademyCohorts(ctx, env("KYBERN_V1_DATABASE_URL"), cutover)
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		if json.NewEncoder(out).Encode(report) != nil {
			return 1
		}
		return 0
	}
	readinessMode := len(args) > 0 && args[0] == "audit-identity-readiness"
	rosterMode := len(args) > 0 && (args[0] == "validate-workforce-roster" || args[0] == "apply-workforce-roster")
	catalogueMode := len(args) > 0 && args[0] == "validate-academy-catalogue"
	archiveMode := len(args) > 0 && args[0] == "archive-academy"
	assignmentHistoryMode := len(args) > 0 && args[0] == "validate-academy-assignment-history"
	enrollmentReviewMode := len(args) > 0 && args[0] == "validate-academy-enrollments"
	curriculumMode := len(args) > 0 && (args[0] == "validate-academy-curriculum" || args[0] == "record-academy-approval" || args[0] == "apply-academy-catalogue")
	if len(args) != 3 || (args[0] != "validate" && args[0] != "apply" && args[0] != "validate-identity" && args[0] != "apply-identity" && !rolesMode && !readinessMode && !rosterMode && !catalogueMode && !curriculumMode && !archiveMode && !assignmentHistoryMode && !enrollmentReviewMode) {
		fmt.Fprint(diagnostics, usage)
		return 2
	}
	limit := v1import.MaxConfigBytes
	if args[0] == "validate-identity" || args[0] == "apply-identity" || rolesMode || readinessMode || rosterMode || catalogueMode || curriculumMode || assignmentHistoryMode || enrollmentReviewMode {
		limit = v1import.MaxIdentityReviewBytes
	}
	raw, err := readBounded(args[1], limit)
	if err != nil {
		fmt.Fprintln(diagnostics, "cannot read bounded configuration")
		return 2
	}
	signed, err := readBounded(args[2], 256)
	if err != nil {
		fmt.Fprintln(diagnostics, "cannot read bounded signature")
		return 2
	}
	signature, err := base64.StdEncoding.DecodeString(string(signed))
	if err != nil {
		fmt.Fprintln(diagnostics, "invalid signature encoding")
		return 2
	}
	key, err := base64.StdEncoding.DecodeString(env("KYBERN_IMPORT_REVIEW_KEY"))
	if err != nil {
		fmt.Fprintln(diagnostics, "invalid review key encoding")
		return 2
	}
	if enrollmentReviewMode {
		v, e := v1import.VerifyAcademyEnrollmentReview(raw, signature, ed25519.PublicKey(key), time.Now())
		if e != nil {
			fmt.Fprintln(diagnostics, e)
			return 2
		}
		r, e := v1import.ValidateAcademyEnrollmentReview(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
		if json.NewEncoder(out).Encode(r) != nil {
			return 1
		}
		if e != nil {
			fmt.Fprintln(diagnostics, e)
			return 1
		}
		return 0
	}
	if assignmentHistoryMode {
		v, e := v1import.VerifyAcademyAssignmentHistory(raw, signature, ed25519.PublicKey(key), time.Now())
		if e != nil {
			fmt.Fprintln(diagnostics, e)
			return 2
		}
		r, e := v1import.ValidateAcademyAssignmentHistory(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
		if json.NewEncoder(out).Encode(r) != nil {
			return 1
		}
		if e != nil {
			fmt.Fprintln(diagnostics, e)
			return 1
		}
		return 0
	}
	if archiveMode {
		v, e := v1import.VerifyAcademyArchiveReview(raw, signature, ed25519.PublicKey(key), time.Now())
		if e != nil {
			fmt.Fprintln(diagnostics, e)
			return 2
		}
		encryptionKey, e := base64.StdEncoding.DecodeString(env("KYBERN_IMPORT_ARCHIVE_KEY"))
		if e != nil || len(encryptionKey) != 32 {
			fmt.Fprintln(diagnostics, "invalid archive key configuration")
			return 2
		}
		defer clear(encryptionKey)
		r, e := v1import.ArchiveAcademy(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"), env("KYBERN_IMPORT_ARCHIVE_DIR"), encryptionKey)
		if json.NewEncoder(out).Encode(r) != nil {
			return 1
		}
		if e != nil {
			fmt.Fprintln(diagnostics, e)
			return 1
		}
		return 0
	}
	if curriculumMode {
		config, err := v1import.VerifyAcademyCurriculumReview(raw, signature, ed25519.PublicKey(key), time.Now())
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 2
		}
		var report v1import.AcademyCurriculumReviewReport
		if args[0] == "apply-academy-catalogue" {
			encryptionKey, decodeErr := base64.StdEncoding.DecodeString(env("KYBERN_IMPORT_ARCHIVE_KEY"))
			if decodeErr != nil {
				clear(encryptionKey)
				encryptionKey = nil
			}
			defer clear(encryptionKey)
			report, err = v1import.ApplyAcademyCatalogueWithArchive(ctx, config, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"), env("KYBERN_IMPORT_ARCHIVE_DIR"), encryptionKey)
		} else if args[0] == "record-academy-approval" {
			report, err = v1import.RecordAcademyApproval(ctx, config, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
		} else {
			report, err = v1import.ValidateAcademyCurriculumReview(ctx, config, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
		}
		if json.NewEncoder(out).Encode(report) != nil {
			return 1
		}
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		return 0
	}
	if catalogueMode {
		config, err := v1import.VerifyAcademyCatalogue(raw, signature, ed25519.PublicKey(key), time.Now())
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 2
		}
		report, err := v1import.ValidateAcademyCatalogue(ctx, config, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
		if json.NewEncoder(out).Encode(report) != nil {
			return 1
		}
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		return 0
	}
	if rosterMode {
		config, err := v1import.VerifyWorkforceRoster(raw, signature, ed25519.PublicKey(key), time.Now())
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 2
		}
		operation := v1import.ValidateWorkforceRoster
		if args[0] == "apply-workforce-roster" {
			operation = v1import.ApplyWorkforceRoster
		}
		report, err := operation(ctx, config, env("KYBERN_IMPORT_DATABASE_URL"))
		if json.NewEncoder(out).Encode(report) != nil {
			return 1
		}
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		return 0
	}
	if rolesMode {
		config, err := v1import.VerifyIdentityRoles(raw, signature, ed25519.PublicKey(key), time.Now())
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 2
		}
		report, err := v1import.RunIdentityRoles(ctx, config, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"), args[0] == "apply-identity-roles")
		if json.NewEncoder(out).Encode(report) != nil {
			return 1
		}
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		return 0
	}
	if args[0] == "validate-identity" || args[0] == "apply-identity" || readinessMode {
		config, err := v1import.VerifyIdentityReview(raw, signature, ed25519.PublicKey(key), time.Now())
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 2
		}
		if readinessMode {
			report, err := v1import.AuditIdentityReadiness(ctx, config, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
			if json.NewEncoder(out).Encode(report) != nil {
				return 1
			}
			if err != nil {
				fmt.Fprintln(diagnostics, err)
				return 1
			}
			return 0
		}
		operation := v1import.ValidateIdentity
		if args[0] == "apply-identity" {
			operation = v1import.ApplyIdentity
		}
		report, err := operation(ctx, config, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
		if json.NewEncoder(out).Encode(report) != nil {
			return 1
		}
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		return 0
	}
	config, err := v1import.VerifyConfig(raw, signature, ed25519.PublicKey(key), time.Now())
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 2
	}
	report, err := v1import.Run(ctx, config, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"), args[0] == "apply")
	if json.NewEncoder(out).Encode(report) != nil {
		return 1
	}
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 1
	}
	return 0
}

func runFinancialEvidence(ctx context.Context, args []string, env func(string) string, out, diagnostics io.Writer) int {
	artifacts := len(args) > 0 && args[0] == "verify-financial-artifacts"
	expected := 4
	if artifacts {
		expected = 5
	}
	if len(args) != expected {
		fmt.Fprint(diagnostics, usage)
		return 2
	}
	raw, e := readBounded(args[1], v1import.MaxIdentityReviewBytes)
	signed, e2 := readBounded(args[2], 256)
	evidence, e3 := readBounded(args[3], v1import.MaxFinancialEvidenceBytes)
	if e != nil || e2 != nil || e3 != nil {
		fmt.Fprintln(diagnostics, "cannot read bounded financial review artifacts")
		return 2
	}
	signature, e := base64.StdEncoding.DecodeString(string(signed))
	key, e2 := base64.StdEncoding.DecodeString(env("KYBERN_IMPORT_REVIEW_KEY"))
	if e != nil || e2 != nil {
		fmt.Fprintln(diagnostics, "invalid financial review signature configuration")
		return 2
	}
	v, e := v1import.VerifyFinancialEvidenceReview(raw, signature, ed25519.PublicKey(key), evidence, time.Now())
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 2
	}
	var r any
	if artifacts {
		r, e = v1import.VerifyFinancialArtifacts(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"), args[4])
	} else {
		r, e = v1import.ValidateFinancialEvidenceReview(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
	}
	if json.NewEncoder(out).Encode(r) != nil {
		return 1
	}
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	return 0
}

func runFinancialReferenceReview(ctx context.Context, args []string, env func(string) string, out, diagnostics io.Writer) int {
	if len(args) != 3 {
		fmt.Fprint(diagnostics, usage)
		return 2
	}
	raw, e := readBounded(args[1], v1import.MaxIdentityReviewBytes)
	signed, e2 := readBounded(args[2], 256)
	if e != nil || e2 != nil {
		fmt.Fprintln(diagnostics, "cannot read bounded financial reference review artifacts")
		return 2
	}
	signature, e := base64.StdEncoding.DecodeString(string(signed))
	key, e2 := base64.StdEncoding.DecodeString(env("KYBERN_IMPORT_REVIEW_KEY"))
	if e != nil || e2 != nil {
		fmt.Fprintln(diagnostics, "invalid financial reference review signature configuration")
		return 2
	}
	v, e := v1import.VerifyFinancialReferenceReview(raw, signature, ed25519.PublicKey(key), time.Now())
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 2
	}
	r, e := v1import.ValidateFinancialReferenceReview(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
	if json.NewEncoder(out).Encode(r) != nil {
		return 1
	}
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	return 0
}

func runFinancialTuition(ctx context.Context, args []string, env func(string) string, out, diagnostics io.Writer) int {
	if len(args) != 3 {
		fmt.Fprint(diagnostics, usage)
		return 2
	}
	raw, e := readBounded(args[1], v1import.MaxIdentityReviewBytes)
	signed, e2 := readBounded(args[2], 256)
	if e != nil || e2 != nil {
		fmt.Fprintln(diagnostics, "cannot read bounded tuition review artifacts")
		return 2
	}
	signature, e := base64.StdEncoding.DecodeString(string(signed))
	key, e2 := base64.StdEncoding.DecodeString(env("KYBERN_IMPORT_REVIEW_KEY"))
	if e != nil || e2 != nil {
		fmt.Fprintln(diagnostics, "invalid tuition review signature configuration")
		return 2
	}
	v, e := v1import.VerifyFinancialTuitionReview(raw, signature, ed25519.PublicKey(key), time.Now())
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 2
	}
	r, e := v1import.ValidateFinancialTuitionReview(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
	if json.NewEncoder(out).Encode(r) != nil {
		return 1
	}
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	return 0
}

func runFinancialPlan(ctx context.Context, args []string, env func(string) string, out, diagnostics io.Writer) int {
	if len(args) != 8 {
		fmt.Fprint(diagnostics, usage)
		return 2
	}
	limits := []int{v1import.MaxIdentityReviewBytes, 256, v1import.MaxIdentityReviewBytes, 256, v1import.MaxFinancialEvidenceBytes, v1import.MaxIdentityReviewBytes, 256}
	files := make([][]byte, len(limits))
	for i, limit := range limits {
		data, e := readBounded(args[i+1], limit)
		if e != nil {
			fmt.Fprintln(diagnostics, "cannot read bounded financial plan artifacts")
			return 2
		}
		files[i] = data
	}
	key, e := base64.StdEncoding.DecodeString(env("KYBERN_IMPORT_REVIEW_KEY"))
	if e != nil {
		fmt.Fprintln(diagnostics, "invalid financial plan key configuration")
		return 2
	}
	signatures := map[int][]byte{}
	for _, i := range []int{1, 3, 6} {
		sig, e := base64.StdEncoding.DecodeString(string(files[i]))
		if e != nil {
			fmt.Fprintln(diagnostics, "invalid financial plan signature encoding")
			return 2
		}
		signatures[i] = sig
	}
	p, e := v1import.VerifyFinancialEvidenceReview(files[2], signatures[3], ed25519.PublicKey(key), files[4], time.Now())
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 2
	}
	t, e := v1import.VerifyFinancialTuitionReview(files[5], signatures[6], ed25519.PublicKey(key), time.Now())
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 2
	}
	v, e := v1import.VerifyFinancialPlanReview(files[0], signatures[1], ed25519.PublicKey(key), p, t, time.Now())
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 2
	}
	r, e := v1import.ValidateFinancialPlanReview(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
	if json.NewEncoder(out).Encode(r) != nil {
		return 1
	}
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	return 0
}

func readBounded(path string, limit int) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit+1)))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, io.ErrShortBuffer
	}
	return data, nil
}
