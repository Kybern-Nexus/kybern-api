package academy

import (
	"fmt"
	"io"
	"time"
)

// LegacyCurrentPaymentLock describes only the explicitly evidenced current
// restriction. Released historical locks need separate release provenance; this
// type cannot fabricate a live event or stand in for a manual suspension.
type LegacyCurrentPaymentLock struct {
	ID            EnrollmentPaymentLockID
	EnrollmentID  EnrollmentID
	InstallmentID string
	LockedAt      time.Time
}

type LegacyInstallmentEnrollmentGraph struct {
	Enrollment LegacyEnrollmentGraph
	Lock       *LegacyCurrentPaymentLock
}

func (LegacyInstallmentEnrollmentGraph) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEGACY INSTALLMENT ENROLLMENT]")
}

func (LegacyCurrentPaymentLock) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEGACY CURRENT PAYMENT LOCK]")
}

// Validate validates Academy-owned relationships only. Billing schedule and
// overdue compatibility belong to the orchestration boundary, not Academy SQL.
// Validation is not authority to persist or grant access.
func (g LegacyInstallmentEnrollmentGraph) Validate() error {
	if g.Enrollment.validateRelationship(PaymentPlanInstallments, true) != nil {
		return ErrLegacyEnrollmentGraph
	}
	e := g.Enrollment.Enrollment
	if g.Lock == nil {
		if e.PaymentLockID != nil {
			return ErrLegacyEnrollmentGraph
		}
		return nil
	}
	l := g.Lock
	if e.PaymentLockID == nil || *e.PaymentLockID != l.ID || l.EnrollmentID != e.ID ||
		validateEnrollmentPaymentLockID(l.ID) != nil || validateUserID("installment_id", UserID(l.InstallmentID)) != nil ||
		!legacyEnrollmentDate(l.LockedAt) || l.LockedAt.Before(e.CreatedAt) || l.LockedAt.After(e.UpdatedAt) {
		return ErrLegacyEnrollmentGraph
	}
	return nil
}
