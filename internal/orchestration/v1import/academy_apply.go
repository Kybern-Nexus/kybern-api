package v1import

import (
	"context"
	"crypto/sha256"
	"errors"
	"strconv"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/legacyenrollment"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

type AcademyApplyReport struct {
	FinancialWriteIntentReport
	Imported             int  `json:"imported_enrollments"`
	Replayed             int  `json:"replayed_enrollments"`
	StudentRolesAssigned bool `json:"student_roles_assigned"`
	BillingReconciled    bool `json:"billing_reconciled"`
}

// ApplyAcademyEnrollments is an all-or-nothing, bounded rehearsal writer. It
// never grants roles, emits onboarding messages or adopts unrelated target rows.
// Replay is deliberately strict: later live edits cause a conflict, not a reset.
func ApplyAcademyEnrollments(ctx context.Context, v VerifiedAcademyApplyApproval, sourceURL, targetURL string) (AcademyApplyReport, error) {
	return applyAcademyEnrollments(ctx, v, sourceURL, targetURL, nil)
}

// access is reachable only through the separately signed student-access command.
// That mode requires an already completed graph import; it cannot import graphs.
func applyAcademyEnrollments(ctx context.Context, v VerifiedAcademyApplyApproval, sourceURL, targetURL string, access *studentAccessOperation) (AcademyApplyReport, error) {
	r := AcademyApplyReport{FinancialWriteIntentReport: FinancialWriteIntentReport{Status: "blocked"}}
	if v.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	c := v.config.Config
	r.RunID = c.RunID
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	conn, sourceTX, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return r, err
	}
	defer conn.Close(context.Background())
	defer sourceTX.Rollback(context.Background())
	var source billing.LegacyFinancialSource
	fs, err := readFinancialSource(ctx, sourceTX, name, c.CutoverAt, func(s billing.LegacyFinancialSource) { source = s })
	if err != nil {
		return r, err
	}
	if name != c.SourceDatabase || !fs.Snapshot.matchesPin(c) || fs.Snapshot.Rows != c.SourceRows || fs.Snapshot.SHA256 != c.SourceSHA256 {
		return r, ErrSource
	}
	students := map[string]enrollmentSourceStudent{}
	es, err := readAcademyEnrollmentRows(ctx, sourceTX, name, c.CutoverAt, func(s enrollmentSourceStudent) { students[stringValue(s.ID)] = s })
	if err != nil {
		return r, err
	}
	enrollment := v.intent.enrollment.config
	if !es.Snapshot.matchesPin(enrollment) || es.Snapshot.Rows != enrollment.SourceRows || es.Snapshot.SHA256 != enrollment.SourceSHA256 {
		return r, ErrSource
	}
	for _, d := range enrollment.Students {
		s, ok := students[d.SourceID]
		if !ok || d.Disposition == "candidate" && !enrollmentCandidateMatchesSource(s, d, c.CutoverAt) {
			return r, ErrSource
		}
	}
	plan := v.intent.plan
	collectionSources := academyCollectionSources(c, plan)
	excluded, reviewed, selectionErr := financialReferenceSelection(source, plan.payments.referenceReview, plan.payments.evidence.Version >= 3)
	if selectionErr != nil {
		return r, selectionErr
	}
	if _, err = billing.ValidateLegacyTuitionWithReferenceReview(source, plan.tuition.config.Students, c.CutoverAt, excluded, reviewed); err != nil {
		return r, ErrSource
	}
	if _, err = billing.ValidateLegacyFinancialPlanWithReferenceReview(source, plan.payments.evidence.Rows, plan.tuition.config.Students, plan.config.Obligations, plan.config.Allocations, c.CutoverAt, excluded, reviewed); err != nil {
		return r, ErrSource
	}
	for _, d := range v.intent.config.Students {
		if d.Disposition == "propose_write" {
			r.ProposedWrites++
		} else {
			r.Held++
		}
	}
	// No checkpoint splitting yet: every selected graph commits or rolls back.
	if r.ProposedWrites == 0 || r.ProposedWrites > 1000 {
		return r, ErrConfig
	}
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return r, ErrUnavailable
	}
	defer db.Close()
	replayed := false
	err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, e := tx.Exec(ctx, `SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='20s'`); e != nil {
			return ErrUnavailable
		}
		if access != nil {
			// Serialize role writers before acquiring shared authorization locks;
			// avoids concurrent SHARE-to-write lock upgrades and preserves replay.
			if _, e := tx.Exec(ctx, `LOCK TABLE auth.role_assignments IN SHARE ROW EXCLUSIVE MODE`); e != nil {
				return ErrUnavailable
			}
		}
		if e := identity.LockMigrationAuthorization(ctx, tx); e != nil {
			return ErrUnavailable
		}
		check := func() error {
			if v.validate(time.Now()) != nil {
				return ErrConfig
			}
			for _, p := range []string{PermissionApplyAcademyImport, identity.PermissionImportLegacyPrincipals, academy.PermissionEnrollmentAdminister, academy.PermissionCohortAdminister, academy.PermissionCourseAdminister, billing.PermissionRecordManualPayment} {
				if e := checkTargetPermission(ctx, tx, c, p); e != nil {
					return e
				}
			}
			if access != nil {
				if access.approval.validate(time.Now()) != nil {
					return ErrConfig
				}
				if e := checkTargetPermission(ctx, tx, c, PermissionApplyStudentAccess); e != nil {
					return e
				}
			}
			return nil
		}
		if e := check(); e != nil {
			return e
		}
		if e := billing.LockLegacyInstallments(ctx, tx); e != nil {
			return ErrUnavailable
		}
		if e := academy.LockLegacyInstallmentEnrollments(ctx, tx); e != nil {
			return ErrUnavailable
		}
		if _, e := tx.Exec(ctx, `LOCK TABLE shared.legacy_id_mappings IN SHARE ROW EXCLUSIVE MODE`); e != nil {
			return ErrUnavailable
		}
		journal := migration.NewImportJournal(tx)
		digest := sha256.Sum256([]byte("kybern/academy-enrollment/apply/v1\x00" + v.reviewSHA256))
		progress, e := journal.Start(ctx, migration.ImportIntent{RunID: c.RunID, Scope: "academy_enrollment_apply", Digest: digest, SourceRows: int64(r.ProposedWrites), BatchSize: r.ProposedWrites})
		if e != nil {
			return journalError(e)
		}
		if progress.Processed != 0 && (!progress.Completed || progress.Processed != int64(r.ProposedWrites)) {
			return ErrConflict
		}
		replayed = progress.Completed
		if access != nil && !replayed {
			return ErrConflict
		}
		// Immutable journal creation time is the actual initial reissue time.
		// Replay rebuilds that same initial graph, never issuing new receipts.
		var issuedAt time.Time
		if e := tx.QueryRow(ctx, `SELECT created_at FROM shared.import_runs WHERE id=$1::uuid`, c.RunID).Scan(&issuedAt); e != nil {
			return ErrUnavailable
		}
		graphs, e := MaterializeAcademyEnrollments(v.intent, source, issuedAt)
		if e != nil {
			return ErrConfig
		}
		registry := migration.NewLegacyIDRepository(tx)
		for _, g := range graphs {
			if e := checkAcademyApplyDestination(ctx, tx, registry, v, students[g.SourceStudentID], g); e != nil {
				return e
			}
			mappings := academyApplyMappings(c, collectionSources, g)
			for _, m := range mappings {
				stored, e := registry.Lookup(ctx, m.Key)
				if replayed {
					if e != nil || stored.LegacyIDMappingRequest != m {
						return ErrConflict
					}
				} else if e == nil {
					return ErrConflict
				} else if !errors.Is(e, migration.ErrLegacyIDMappingNotFound) {
					return ErrUnavailable
				}
			}
			if replayed {
				if e := inspectAppliedAcademyGraph(ctx, tx, g); e != nil {
					return e
				}
				continue
			}
			if g.Installments == nil {
				proof, e := legacyenrollment.Settlement(g.Enrollment, g.Financial.Payment)
				if e != nil {
					return ErrConfig
				}
				if e := billing.ImportLegacyPayment(ctx, tx, g.Financial.Payment); e != nil {
					return ErrConflict
				}
				if e := academy.ImportLegacyEnrollment(ctx, tx, g.Enrollment, proof, issuedAt); e != nil {
					return ErrConflict
				}
			} else {
				proof, e := legacyenrollment.InstallmentProof(*g.Installments, *g.Financial.Installments)
				if e != nil {
					return ErrConfig
				}
				if e := billing.ImportLegacyInstallments(ctx, tx, *g.Financial.Installments); e != nil {
					return ErrConflict
				}
				if e := academy.ImportLegacyInstallmentEnrollment(ctx, tx, *g.Installments, proof, issuedAt); e != nil {
					return ErrConflict
				}
			}
			for _, m := range mappings {
				resolution, e := registry.Resolve(ctx, m)
				if e != nil || resolution.Replayed {
					return ErrConflict
				}
			}
			if e := inspectAppliedAcademyGraph(ctx, tx, g); e != nil {
				return e
			}
		}
		if !replayed {
			if _, e := journal.Advance(ctx, c.RunID, progress, int64(len(graphs)), 0); e != nil {
				return journalError(e)
			}
			if e := journal.Complete(ctx, c.RunID); e != nil {
				return journalError(e)
			}
		}
		if access != nil {
			if e := access.apply(ctx, tx, graphs); e != nil {
				return e
			}
		}
		return check()
	})
	if err != nil {
		return r, safeError(ctx, err)
	}
	r.Status = "academy_enrollments_imported"
	r.Imported = r.ProposedWrites
	if replayed {
		r.Status = "academy_enrollments_replayed"
		r.Imported = 0
		r.Replayed = r.ProposedWrites
	}
	r.TargetWritten, r.ApplyEnabled = !replayed, true
	r.SignatureBindingsValidated, r.PrerequisitesRechecked = true, true
	return r, nil
}

func checkAcademyApplyDestination(ctx context.Context, tx database.Transaction, registry *migration.LegacyIDRepository, v VerifiedAcademyApplyApproval, s enrollmentSourceStudent, g AcademyEnrollmentProjection) error {
	a := g.Enrollment.Application
	lookup := func(entity, source, target, id string) (migration.LegacyIDMapping, error) {
		m, e := registry.Lookup(ctx, migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: entity, SourceID: source, TargetEntity: target})
		if e != nil || m.TargetID != id {
			return m, ErrTarget
		}
		return m, nil
	}
	if _, e := lookup("students", g.SourceStudentID, "auth.users", string(a.ApplicantUserID)); e != nil {
		return e
	}
	cohort, e := lookup("cohorts", stringValue(s.CohortID), "academy.cohorts", string(a.CohortID))
	if e != nil {
		return e
	}
	course, e := lookup("cohorts", stringValue(s.CohortID), "academy.courses", string(a.CourseID))
	if e != nil || cohort.CreatedByRunID != course.CreatedByRunID {
		return ErrTarget
	}
	imported, _, e := identity.LockLegacySubject(ctx, tx, identity.UserID(a.ApplicantUserID))
	if e != nil {
		return ErrUnavailable
	}
	if !imported {
		return ErrTarget
	}
	amount, e := academy.InspectLegacyCourseTuition(ctx, tx, a.CohortID, a.CourseID)
	if e != nil {
		return ErrTarget
	}
	for _, d := range v.intent.plan.tuition.config.Students {
		if d.SourceID == g.SourceStudentID {
			if d.CatalogueAmountMinor == nil || amount != *d.CatalogueAmountMinor || d.UserID != string(a.ApplicantUserID) || d.CourseID != string(a.CourseID) {
				return ErrTarget
			}
			return nil
		}
	}
	return ErrConfig
}

// Index once per run: avoid hashing every source payment for each collection.
func academyCollectionSources(c Config, p VerifiedFinancialPlanReview) map[billing.TransactionID]billing.LegacyPaymentEvidence {
	index := make(map[billing.TransactionID]billing.LegacyPaymentEvidence, len(p.payments.evidence.Rows))
	for _, e := range p.payments.evidence.Rows {
		index[billing.TransactionID(financialEntityID(c, "transaction", e.SourceTable, e.SourceID))] = e
	}
	return index
}

func academyApplyMappings(c Config, sources map[billing.TransactionID]billing.LegacyPaymentEvidence, g AcademyEnrollmentProjection) []migration.LegacyIDMappingRequest {
	var out []migration.LegacyIDMappingRequest
	add := func(table, source, target, id string) {
		out = append(out, migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: table, SourceID: source, TargetEntity: target}, TargetID: id, Method: migration.LegacyIDMappingSynthetic, CreatedByRunID: c.RunID})
	}
	id := g.SourceStudentID
	add("students", id, "academy.applications", string(g.Enrollment.Application.ID))
	add("students", id, "academy.application_profiles", string(g.Enrollment.Profile.ID))
	add("students", id, "academy.enrollments", string(g.Enrollment.Enrollment.ID))
	add("students", id, "billing.payments", string(g.Financial.Payment.Payment.ID))
	for _, collection := range g.Financial.Payment.Collections {
		evidence := sources[collection.Transaction.ID]
		add(evidence.SourceTable, evidence.SourceID, "billing.transactions", string(collection.Transaction.ID))
		add(evidence.SourceTable, evidence.SourceID, "billing.allocations", string(collection.Allocation.ID))
		add(evidence.SourceTable, evidence.SourceID, "billing.receipts", string(collection.Receipt.ID))
	}
	if g.Installments != nil {
		add("students", id, "billing.installment_plans", string(g.Financial.Installments.Plan.ID))
		for _, row := range g.Financial.Installments.Installments {
			add("students", id+"."+strconv.Itoa(row.Sequence), "billing.installments", string(row.ID))
		}
		if g.Installments.Lock != nil {
			add("students", id, "academy.enrollment_payment_locks", string(g.Installments.Lock.ID))
		}
	}
	return out
}

func inspectAppliedAcademyGraph(ctx context.Context, tx database.Transaction, g AcademyEnrollmentProjection) error {
	var present, matches bool
	var e error
	if g.Installments == nil {
		present, matches, e = billing.InspectLegacyPaymentGraph(ctx, tx, g.Financial.Payment)
		if e != nil || !present || !matches {
			return ErrConflict
		}
		proof, err := legacyenrollment.Settlement(g.Enrollment, g.Financial.Payment)
		if err != nil {
			return ErrConfig
		}
		present, matches, e = academy.InspectLegacyEnrollmentGraph(ctx, tx, g.Enrollment, proof)
	} else {
		present, matches, e = billing.InspectLegacyInstallments(ctx, tx, *g.Financial.Installments)
		if e != nil || !present || !matches {
			return ErrConflict
		}
		proof, err := legacyenrollment.InstallmentProof(*g.Installments, *g.Financial.Installments)
		if err != nil {
			return ErrConfig
		}
		present, matches, e = academy.InspectLegacyInstallmentEnrollment(ctx, tx, *g.Installments, proof)
	}
	if e != nil || !present || !matches {
		return ErrConflict
	}
	return nil
}
