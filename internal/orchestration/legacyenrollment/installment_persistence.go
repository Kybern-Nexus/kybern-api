package legacyenrollment

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

func InstallmentProof(a academy.LegacyInstallmentEnrollmentGraph, b billing.LegacyInstallmentGraph) (academy.LegacyInstallmentEnrollmentProof, error) {
	if ValidateInstallmentEnrollment(a, b) != nil {
		return academy.LegacyInstallmentEnrollmentProof{}, ErrInstallmentRelationship
	}
	digest, err := b.InitialDigest()
	if err != nil {
		return academy.LegacyInstallmentEnrollmentProof{}, err
	}
	g := a.Enrollment
	g.Application.StartedAt = g.Application.StartedAt.UTC()
	g.Application.CreatedAt = g.Application.CreatedAt.UTC()
	g.Application.UpdatedAt = g.Application.UpdatedAt.UTC()
	g.Application.SubmittedAt = utcPointer(g.Application.SubmittedAt)
	g.Application.PaymentConfirmedAt = utcPointer(g.Application.PaymentConfirmedAt)
	g.Profile.CreatedAt = g.Profile.CreatedAt.UTC()
	g.Profile.UpdatedAt = g.Profile.UpdatedAt.UTC()
	g.Enrollment.CreatedAt = g.Enrollment.CreatedAt.UTC()
	g.Enrollment.UpdatedAt = g.Enrollment.UpdatedAt.UTC()
	g.Enrollment.StatusChangedAt = g.Enrollment.StatusChangedAt.UTC()
	g.Enrollment.ActivatedAt = utcPointer(g.Enrollment.ActivatedAt)
	g.Enrollment.SuspendedAt = utcPointer(g.Enrollment.SuspendedAt)
	g.Enrollment.CompletedAt = utcPointer(g.Enrollment.CompletedAt)
	g.Enrollment.CancelledAt = utcPointer(g.Enrollment.CancelledAt)
	g.Enrollment.DisqualifiedAt = utcPointer(g.Enrollment.DisqualifiedAt)
	a.Enrollment = g
	if a.Lock != nil {
		l := *a.Lock
		l.LockedAt = l.LockedAt.UTC()
		a.Lock = &l
	}
	raw, err := json.Marshal(struct {
		Format        string
		Academy       academy.LegacyInstallmentEnrollmentGraph
		BillingDigest [32]byte
	}{"academy-installment-v1", a, digest})
	if err != nil {
		return academy.LegacyInstallmentEnrollmentProof{}, ErrInstallmentRelationship
	}
	return academy.LegacyInstallmentEnrollmentProof{PaymentID: string(b.Payment.Payment.ID), PlanID: string(b.Plan.ID), PayerUserID: g.Application.ApplicantUserID, ActivatedAt: *b.Plan.ActivatedAt, SnapshotAt: b.SnapshotAt, InitialDigest: sha256.Sum256(raw)}, nil
}

// Internal composition only; no signed operator apply, replay or role authority.
func InsertInstallmentEnrollment(ctx context.Context, tx database.Transaction, p identity.LegacyPrincipal, a academy.LegacyInstallmentEnrollmentGraph, b billing.LegacyInstallmentGraph, at time.Time) error {
	if tx == nil || string(p.User.ID) != string(a.Enrollment.Application.ApplicantUserID) {
		return ErrInstallmentRelationship
	}
	proof, err := InstallmentProof(a, b)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='5s'`); err != nil {
		return ErrPersistence
	}
	imported, _, err := identity.LockLegacySubject(ctx, tx, p.User.ID)
	if err != nil {
		return ErrPersistence
	}
	if !imported {
		return ErrIdentityProvenance
	}
	matched, err := identity.CheckLegacyPrincipal(ctx, tx, p)
	if err != nil || !matched {
		return ErrIdentityProvenance
	}
	if err = billing.LockLegacyInstallments(ctx, tx); err != nil {
		return err
	}
	if err = academy.LockLegacyInstallmentEnrollments(ctx, tx); err != nil {
		return err
	}
	if err = billing.ImportLegacyInstallments(ctx, tx, b); err != nil {
		return err
	}
	return academy.ImportLegacyInstallmentEnrollment(ctx, tx, a, proof, at)
}
