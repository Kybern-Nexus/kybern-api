package academy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

// Domain assertion from atomic orchestration, not signed write authority.
type LegacyInstallmentEnrollmentProof struct {
	PaymentID     string
	PlanID        string
	PayerUserID   UserID
	ActivatedAt   time.Time
	SnapshotAt    time.Time
	InitialDigest [32]byte
}

// Exact content comparison only, never authority to adopt rows or replay an import.
func InspectLegacyInstallmentEnrollment(ctx context.Context, tx database.Transaction, g LegacyInstallmentEnrollmentGraph, p LegacyInstallmentEnrollmentProof) (present, matches bool, err error) {
	if tx == nil || p.Validate(g) != nil {
		return false, false, ErrLegacyEnrollmentGraph
	}
	app := g.Enrollment.Application
	a, e := scanApplication(tx.QueryRow(ctx, `SELECT `+applicationProjection+` FROM academy.applications WHERE id=$1::uuid OR (applicant_user_id=$2::uuid AND course_id=$3::uuid) ORDER BY id LIMIT 1`, app.ID, app.ApplicantUserID, app.CourseID))
	if errors.Is(e, pgx.ErrNoRows) {
		return false, false, nil
	}
	if e != nil {
		return false, false, legacyEnrollmentError(ctx, e)
	}
	if !legacyEnrollmentModelsEqual(a, app) {
		return true, false, nil
	}
	profile, e := scanApplicationProfile(tx.QueryRow(ctx, `SELECT `+applicationProfileProjection+` FROM academy.application_profiles WHERE application_id=$1::uuid`, app.ID))
	if errors.Is(e, pgx.ErrNoRows) {
		return true, false, nil
	}
	if e != nil {
		return true, false, legacyEnrollmentError(ctx, e)
	}
	enrollment, e := scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentProjection+` FROM academy.enrollments WHERE application_id=$1::uuid`, app.ID))
	if errors.Is(e, pgx.ErrNoRows) {
		return true, false, nil
	}
	if e != nil {
		return true, false, legacyEnrollmentError(ctx, e)
	}
	if !legacyEnrollmentModelsEqual(profile, g.Enrollment.Profile) || !legacyEnrollmentModelsEqual(enrollment, g.Enrollment.Enrollment) {
		return true, false, nil
	}
	var lockID, installmentID *string
	var lockedAt *time.Time
	if l := g.Lock; l != nil {
		id := string(l.ID)
		lockID = &id
		installmentID = &l.InstallmentID
		lockedAt = &l.LockedAt
	}
	var proofMatches bool
	e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.legacy_installment_enrollment_receipts WHERE application_id=$1::uuid AND enrollment_id=$2::uuid AND payment_id=$3::uuid AND plan_id=$4::uuid AND payer_user_id=$5::uuid AND activated_at=$6 AND snapshot_at=$7 AND initial_lock_id IS NOT DISTINCT FROM $8::uuid AND initial_installment_id IS NOT DISTINCT FROM $9::uuid AND initial_locked_at IS NOT DISTINCT FROM $10::timestamptz AND initial_digest=$11)`, app.ID, enrollment.ID, p.PaymentID, p.PlanID, p.PayerUserID, p.ActivatedAt, p.SnapshotAt, lockID, installmentID, lockedAt, p.InitialDigest[:]).Scan(&proofMatches)
	if e != nil {
		return true, false, legacyEnrollmentError(ctx, e)
	}
	if g.Lock != nil {
		var exact bool
		e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.enrollment_payment_locks WHERE id=$1::uuid AND enrollment_id=$2::uuid AND installment_id=$3::uuid AND locked_at=$4 AND created_at=$4 AND updated_at=$4 AND released_at IS NULL AND released_by_event_id IS NULL)`, g.Lock.ID, enrollment.ID, g.Lock.InstallmentID, g.Lock.LockedAt).Scan(&exact)
		if e != nil {
			return true, false, legacyEnrollmentError(ctx, e)
		}
		proofMatches = proofMatches && exact
	}
	return true, proofMatches, nil
}

func (LegacyInstallmentEnrollmentProof) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEGACY INSTALLMENT ENROLLMENT PROOF]")
}

func (p LegacyInstallmentEnrollmentProof) Validate(g LegacyInstallmentEnrollmentGraph) error {
	if g.Validate() != nil || validateUserID("payment_id", UserID(p.PaymentID)) != nil || validateUserID("plan_id", UserID(p.PlanID)) != nil ||
		p.PayerUserID != g.Enrollment.Application.ApplicantUserID || p.InitialDigest == [32]byte{} || !legacyEnrollmentDate(p.ActivatedAt) || !legacyEnrollmentDate(p.SnapshotAt) ||
		!p.ActivatedAt.Equal(*g.Enrollment.Application.PaymentConfirmedAt) || p.ActivatedAt.After(p.SnapshotAt) ||
		g.Enrollment.Application.UpdatedAt.After(p.SnapshotAt) || g.Enrollment.Profile.UpdatedAt.After(p.SnapshotAt) || g.Enrollment.Enrollment.UpdatedAt.After(p.SnapshotAt) {
		return ErrLegacyEnrollmentGraph
	}
	return nil
}

func LockLegacyInstallmentEnrollments(ctx context.Context, tx database.Transaction) error {
	if err := LockLegacyEnrollments(ctx, tx); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `LOCK TABLE academy.enrollment_payment_locks,academy.legacy_installment_enrollment_receipts IN SHARE ROW EXCLUSIVE MODE`)
	return legacyEnrollmentError(ctx, err)
}

// Inserts only; caller must compose Billing, Identity, mappings and journal in
// this transaction, return every failure and own COMMIT. Never emits events.
func ImportLegacyInstallmentEnrollment(ctx context.Context, tx database.Transaction, g LegacyInstallmentEnrollmentGraph, p LegacyInstallmentEnrollmentProof, at time.Time) error {
	if tx == nil || p.Validate(g) != nil || !legacyEnrollmentDate(at) || at.Before(p.SnapshotAt) {
		return ErrLegacyEnrollmentGraph
	}
	if err := insertLegacyEnrollmentRows(ctx, tx, g.Enrollment, at); err != nil {
		return err
	}
	var lockID, installmentID *string
	var lockedAt *time.Time
	if l := g.Lock; l != nil {
		id := string(l.ID)
		lockID = &id
		installmentID = &l.InstallmentID
		lockedAt = &l.LockedAt
		_, err := tx.Exec(ctx, `INSERT INTO academy.enrollment_payment_locks(id,enrollment_id,installment_id,locked_at,created_at,updated_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4,$4,$4)`, l.ID, l.EnrollmentID, l.InstallmentID, l.LockedAt)
		if err != nil {
			return legacyEnrollmentError(ctx, err)
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO academy.legacy_installment_enrollment_receipts(application_id,enrollment_id,payment_id,plan_id,payer_user_id,activated_at,snapshot_at,initial_lock_id,initial_installment_id,initial_locked_at,initial_digest) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6,$7,$8::uuid,$9::uuid,$10,$11)`, g.Enrollment.Application.ID, g.Enrollment.Enrollment.ID, p.PaymentID, p.PlanID, p.PayerUserID, p.ActivatedAt, p.SnapshotAt, lockID, installmentID, lockedAt, p.InitialDigest[:])
	return legacyEnrollmentError(ctx, err)
}
