package legacyenrollment

import (
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
)

var ErrInstallmentRelationship = errors.New("invalid legacy installment enrollment relationship")

// ValidateInstallmentEnrollment binds materialized domain candidates. It neither
// reads nor authenticates a V1 source, inserts rows, adopts existing records,
// approves replay, or grants student access. The later atomic writer must call
// this under bounded locks with signed source evidence and provenance.
func ValidateInstallmentEnrollment(a academy.LegacyInstallmentEnrollmentGraph, b billing.LegacyInstallmentGraph) error {
	if a.Validate() != nil || b.Validate() != nil || b.Plan.ActivatedAt == nil ||
		b.Plan.Status == billing.InstallmentPlanStatusPending {
		return ErrInstallmentRelationship
	}
	g, pay := a.Enrollment, b.Payment.Payment
	if string(pay.SubjectID) != string(g.Application.ID) ||
		string(pay.PayerUserID) != string(g.Application.ApplicantUserID) ||
		!g.Application.PaymentConfirmedAt.Equal(*b.Plan.ActivatedAt) ||
		pay.CreatedAt.Before(g.Application.CreatedAt) {
		return ErrInstallmentRelationship
	}
	// A snapshot is a cutoff, not permission to invent future lifecycle data.
	for _, at := range []time.Time{g.Application.UpdatedAt, g.Profile.UpdatedAt, g.Enrollment.UpdatedAt} {
		if at.After(b.SnapshotAt) {
			return ErrInstallmentRelationship
		}
	}
	for _, c := range b.Payment.Collections {
		if c.Transaction.SucceededAt.Before(*g.Application.SubmittedAt) {
			return ErrInstallmentRelationship
		}
	}
	unpaidOverdue := false
	matchedLock := false
	for _, r := range b.Installments {
		if r.Status != billing.InstallmentStatusOverdue {
			continue
		}
		unpaidOverdue = true
		if a.Lock != nil && a.Lock.InstallmentID == string(r.ID) &&
			!a.Lock.LockedAt.Before(*r.OverdueAt) && !a.Lock.LockedAt.After(b.SnapshotAt) {
			matchedLock = true
		}
	}
	if unpaidOverdue && !matchedLock || !unpaidOverdue && a.Lock != nil {
		return ErrInstallmentRelationship
	}
	return nil
}
