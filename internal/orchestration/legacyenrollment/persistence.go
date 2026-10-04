// Package legacyenrollment composes silent domain writers. It is NOT an
// authorized operator command; signed evidence/mappings/journal are still the
// responsibility of the later V1 import coordinator in the SAME transaction.
package legacyenrollment

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

var ErrRelationship = errors.New("invalid legacy full-payment enrollment relationship")
var ErrIdentityProvenance = errors.New("legacy enrollment requires matching imported Identity provenance")
var ErrPersistence = errors.New("legacy enrollment persistence unavailable")

// Settlement pins the original materialized graphs. This is not signature
// verification, a grant of import authority or an idempotency decision.
func Settlement(a academy.LegacyEnrollmentGraph, b billing.LegacyPaymentGraph) (academy.LegacyEnrollmentSettlement, error) {
	if ValidateFullPayment(a, b) != nil {
		return academy.LegacyEnrollmentSettlement{}, ErrRelationship
	}
	// Hash equivalent instants and collection order identically. Copy slices and
	// pointed timestamps; never mutate caller-owned reviewed candidates.
	a.Application.StartedAt = a.Application.StartedAt.UTC()
	a.Application.CreatedAt = a.Application.CreatedAt.UTC()
	a.Application.UpdatedAt = a.Application.UpdatedAt.UTC()
	a.Application.SubmittedAt = utcPointer(a.Application.SubmittedAt)
	a.Application.PaymentConfirmedAt = utcPointer(a.Application.PaymentConfirmedAt)
	a.Profile.CreatedAt = a.Profile.CreatedAt.UTC()
	a.Profile.UpdatedAt = a.Profile.UpdatedAt.UTC()
	a.Enrollment.CreatedAt = a.Enrollment.CreatedAt.UTC()
	a.Enrollment.UpdatedAt = a.Enrollment.UpdatedAt.UTC()
	a.Enrollment.StatusChangedAt = a.Enrollment.StatusChangedAt.UTC()
	a.Enrollment.ActivatedAt = utcPointer(a.Enrollment.ActivatedAt)
	a.Enrollment.SuspendedAt = utcPointer(a.Enrollment.SuspendedAt)
	a.Enrollment.CompletedAt = utcPointer(a.Enrollment.CompletedAt)
	a.Enrollment.CancelledAt = utcPointer(a.Enrollment.CancelledAt)
	a.Enrollment.DisqualifiedAt = utcPointer(a.Enrollment.DisqualifiedAt)
	b.Payment.CreatedAt = b.Payment.CreatedAt.UTC()
	b.Payment.UpdatedAt = b.Payment.UpdatedAt.UTC()
	b.Payment.StatusChangedAt = b.Payment.StatusChangedAt.UTC()
	b.Payment.PaidAt = utcPointer(b.Payment.PaidAt)
	b.Collections = append([]billing.LegacyPaymentCollection(nil), b.Collections...)
	for i := range b.Collections {
		c := &b.Collections[i]
		c.Transaction.CreatedAt = c.Transaction.CreatedAt.UTC()
		c.Transaction.UpdatedAt = c.Transaction.UpdatedAt.UTC()
		c.Transaction.StatusChangedAt = c.Transaction.StatusChangedAt.UTC()
		c.Transaction.SucceededAt = utcPointer(c.Transaction.SucceededAt)
		c.Allocation.CreatedAt = c.Allocation.CreatedAt.UTC()
		c.Allocation.AllocatedAt = c.Allocation.AllocatedAt.UTC()
		c.Receipt.CreatedAt = c.Receipt.CreatedAt.UTC()
		c.Receipt.IssuedAt = c.Receipt.IssuedAt.UTC()
	}
	sort.Slice(b.Collections, func(i, j int) bool {
		x, y := b.Collections[i], b.Collections[j]
		if x.Allocation.AllocatedAt.Equal(y.Allocation.AllocatedAt) {
			return x.Transaction.ID < y.Transaction.ID
		}
		return x.Allocation.AllocatedAt.Before(y.Allocation.AllocatedAt)
	})
	raw, err := json.Marshal(struct {
		Format  string
		Academy academy.LegacyEnrollmentGraph
		Billing billing.LegacyPaymentGraph
	}{"academy-full-payment-v1", a, b})
	if err != nil {
		return academy.LegacyEnrollmentSettlement{}, ErrRelationship
	}
	return academy.LegacyEnrollmentSettlement{PaymentID: string(b.Payment.ID), PayerUserID: a.Application.ApplicantUserID, AmountMinor: b.Payment.AmountDue.MinorUnits, Currency: string(b.Payment.AmountDue.Currency), PaidAt: *b.Payment.PaidAt, InitialDigest: sha256.Sum256(raw)}, nil
}

func utcPointer(at *time.Time) *time.Time {
	if at == nil {
		return nil
	}
	utc := at.UTC()
	return &utc
}

// ValidateFullPayment binds native graphs, without certifying original evidence.
// Partial/initial installments are deliberately unsupported until activation
// provenance and historical plan/lock persistence have explicit contracts.
func ValidateFullPayment(a academy.LegacyEnrollmentGraph, b billing.LegacyPaymentGraph) error {
	if a.Validate() != nil || b.Validate() != nil || b.Payment.Status != billing.PaymentStatusPaid ||
		b.Payment.Purpose != billing.PaymentPurposeAcademyEnrollment || string(b.Payment.SubjectID) != string(a.Application.ID) ||
		string(b.Payment.PayerUserID) != string(a.Application.ApplicantUserID) ||
		!b.Payment.PaidAt.Equal(*a.Application.PaymentConfirmedAt) || b.Payment.CreatedAt.Before(a.Application.CreatedAt) {
		return ErrRelationship
	}
	for _, collection := range b.Collections {
		if collection.Transaction.SucceededAt.Before(*a.Application.SubmittedAt) {
			return ErrRelationship
		}
	}
	return nil
}

// InsertFullPayment owns neither transaction completion nor replay approval.
// Return ANY failure to WithinTransaction; never commit Billing on Academy failure.
// No student-role grants, onboarding messages or fabricated payment events occur.
func InsertFullPayment(ctx context.Context, tx database.Transaction, principal identity.LegacyPrincipal, a academy.LegacyEnrollmentGraph, b billing.LegacyPaymentGraph, at time.Time) error {
	if tx == nil || ValidateFullPayment(a, b) != nil || string(principal.User.ID) != string(a.Application.ApplicantUserID) {
		return ErrRelationship
	}
	proof, err := Settlement(a, b)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='5s'`); err != nil {
		return ErrPersistence
	}
	imported, _, err := identity.LockLegacySubject(ctx, tx, principal.User.ID)
	if err != nil {
		return ErrPersistence
	}
	if !imported {
		return ErrIdentityProvenance
	}
	matched, err := identity.CheckLegacyPrincipal(ctx, tx, principal)
	if err != nil || !matched {
		return ErrIdentityProvenance
	}
	if err = billing.LockLegacyPayments(ctx, tx); err != nil {
		return err
	}
	if err = academy.LockLegacyEnrollments(ctx, tx); err != nil {
		return err
	}
	if err = billing.ImportLegacyPayment(ctx, tx, b); err != nil {
		return err
	}
	return academy.ImportLegacyEnrollment(ctx, tx, a, proof, at)
}
