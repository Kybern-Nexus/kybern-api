package billing

import "time"

type PaymentPurpose string

const PaymentPurposeAcademyEnrollment PaymentPurpose = "academy_enrollment"

func (purpose PaymentPurpose) String() string { return string(purpose) }

func (purpose PaymentPurpose) valid() bool {
	return purpose == PaymentPurposeAcademyEnrollment
}

type PaymentStatus string

const (
	PaymentStatusPending       PaymentStatus = "pending"
	PaymentStatusPartiallyPaid PaymentStatus = "partially_paid"
	PaymentStatusPaid          PaymentStatus = "paid"
	PaymentStatusCancelled     PaymentStatus = "cancelled"
)

func (status PaymentStatus) String() string { return string(status) }

func (status PaymentStatus) valid() bool {
	switch status {
	case PaymentStatusPending,
		PaymentStatusPartiallyPaid,
		PaymentStatusPaid,
		PaymentStatusCancelled:
		return true
	default:
		return false
	}
}

// Payment is a provider-neutral financial obligation. Transactions are
// collection attempts against it; allocations are the authoritative record of
// how much successfully collected money has settled the obligation.
type Payment struct {
	ID                 PaymentID
	PayerUserID        UserID
	Purpose            PaymentPurpose
	SubjectID          SubjectID
	AmountDue          Money
	AllocatedAmount    Money
	Status             PaymentStatus
	StatusChangedAt    time.Time
	PaidAt             *time.Time
	CancelledAt        *time.Time
	CancellationReason string
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

func NewPayment(
	id PaymentID,
	payerUserID UserID,
	purpose PaymentPurpose,
	subjectID SubjectID,
	amountDue Money,
	createdAt time.Time,
) (Payment, error) {
	payment := Payment{
		ID:              id,
		PayerUserID:     payerUserID,
		Purpose:         purpose,
		SubjectID:       subjectID,
		AmountDue:       amountDue,
		AllocatedAmount: Money{Currency: amountDue.Currency},
		Status:          PaymentStatusPending,
		StatusChangedAt: createdAt,
		CreatedAt:       createdAt,
		UpdatedAt:       createdAt,
	}
	if err := payment.Validate(); err != nil {
		return Payment{}, err
	}
	return payment, nil
}

func (payment Payment) Validate() error {
	if err := validatePaymentID(payment.ID); err != nil {
		return err
	}
	if err := validateUserID(payment.PayerUserID); err != nil {
		return err
	}
	if !payment.Purpose.valid() {
		return invalidField("payment_purpose", "is unsupported")
	}
	if err := validateSubjectID(payment.SubjectID); err != nil {
		return err
	}
	if err := validatePositiveMoney("amount_due", payment.AmountDue); err != nil {
		return err
	}
	if err := payment.AllocatedAmount.Validate(); err != nil {
		return err
	}
	if err := validateSameCurrency("allocated_amount", payment.AmountDue, payment.AllocatedAmount); err != nil {
		return err
	}
	if payment.AllocatedAmount.MinorUnits > payment.AmountDue.MinorUnits {
		return invalidField("allocated_amount", "must not exceed amount_due")
	}
	if !payment.Status.valid() {
		return invalidField("payment_status", "is unsupported")
	}
	if err := validateTimeline(payment.CreatedAt, payment.UpdatedAt); err != nil {
		return err
	}
	if err := validateWithinTimeline("status_changed_at", payment.StatusChangedAt, payment.CreatedAt, payment.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("paid_at", payment.PaidAt, payment.CreatedAt, payment.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("cancelled_at", payment.CancelledAt, payment.CreatedAt, payment.UpdatedAt); err != nil {
		return err
	}

	switch payment.Status {
	case PaymentStatusPending:
		if !payment.AllocatedAmount.IsZero() || payment.PaidAt != nil || payment.CancelledAt != nil || payment.CancellationReason != "" {
			return invalidField("payment_status", "conflicts with pending fields")
		}
	case PaymentStatusPartiallyPaid:
		if payment.AllocatedAmount.IsZero() || payment.AllocatedAmount.MinorUnits >= payment.AmountDue.MinorUnits ||
			payment.PaidAt != nil || payment.CancelledAt != nil || payment.CancellationReason != "" {
			return invalidField("payment_status", "conflicts with partial-payment fields")
		}
	case PaymentStatusPaid:
		if !payment.AllocatedAmount.Equal(payment.AmountDue) || payment.PaidAt == nil ||
			payment.CancelledAt != nil || payment.CancellationReason != "" {
			return invalidField("payment_status", "conflicts with paid fields")
		}
	case PaymentStatusCancelled:
		if !payment.AllocatedAmount.IsZero() || payment.PaidAt != nil || payment.CancelledAt == nil {
			return invalidField("payment_status", "conflicts with cancellation fields")
		}
		if err := validateText("cancellation_reason", payment.CancellationReason, true, maxReasonLength); err != nil {
			return err
		}
	}
	return nil
}

func (payment Payment) RemainingAmount() (Money, error) {
	if err := payment.Validate(); err != nil {
		return Money{}, err
	}
	return Money{
		MinorUnits: payment.AmountDue.MinorUnits - payment.AllocatedAmount.MinorUnits,
		Currency:   payment.AmountDue.Currency,
	}, nil
}

func (payment *Payment) Cancel(reason string, at time.Time) error {
	if payment == nil {
		return invalidField("payment", "is required")
	}
	if err := payment.Validate(); err != nil {
		return err
	}
	if payment.Status != PaymentStatusPending {
		return invalidTransition("payment", payment.Status, PaymentStatusCancelled)
	}
	if err := validateText("cancellation_reason", reason, true, maxReasonLength); err != nil {
		return err
	}
	if err := validateMutationTime(at, payment.UpdatedAt); err != nil {
		return err
	}
	candidate := *payment
	candidate.Status = PaymentStatusCancelled
	candidate.StatusChangedAt = at
	candidate.CancelledAt = &at
	candidate.CancellationReason = reason
	candidate.UpdatedAt = at
	if err := candidate.Validate(); err != nil {
		return err
	}
	*payment = candidate
	return nil
}

// AllocateTransaction creates an immutable allocation and advances the
// payment snapshot. A repository must persist both in one transaction and
// enforce aggregate uniqueness/sum constraints across concurrent allocations.
func (payment *Payment) AllocateTransaction(
	id AllocationID,
	transaction Transaction,
	amount Money,
	allocatedAt time.Time,
) (Allocation, error) {
	if payment == nil {
		return Allocation{}, invalidField("payment", "is required")
	}
	if err := payment.Validate(); err != nil {
		return Allocation{}, err
	}
	if err := transaction.Validate(); err != nil {
		return Allocation{}, err
	}
	if payment.Status != PaymentStatusPending && payment.Status != PaymentStatusPartiallyPaid {
		return Allocation{}, invalidTransition("payment", payment.Status, PaymentStatusPartiallyPaid)
	}
	if transaction.Status != TransactionStatusSucceeded {
		return Allocation{}, invalidField("transaction_status", "must be succeeded before allocation")
	}
	if transaction.PaymentID != payment.ID {
		return Allocation{}, invalidField("transaction_payment_id", "must match payment_id")
	}
	if err := validatePositiveMoney("allocation_amount", amount); err != nil {
		return Allocation{}, err
	}
	if err := validateSameCurrency("allocation_amount", payment.AmountDue, amount); err != nil {
		return Allocation{}, err
	}
	if amount.MinorUnits > transaction.Amount.MinorUnits {
		return Allocation{}, invalidField("allocation_amount", "must not exceed transaction amount")
	}
	remaining, err := payment.RemainingAmount()
	if err != nil {
		return Allocation{}, err
	}
	if amount.MinorUnits > remaining.MinorUnits {
		return Allocation{}, invalidField("allocation_amount", "must not exceed payment remainder")
	}
	if err := validateMutationTime(allocatedAt, payment.UpdatedAt); err != nil {
		return Allocation{}, err
	}
	if allocatedAt.Before(transaction.UpdatedAt) {
		return Allocation{}, invalidField("allocated_at", "must not precede transaction settlement")
	}

	allocation := Allocation{
		ID:            id,
		PaymentID:     payment.ID,
		TransactionID: transaction.ID,
		Amount:        amount,
		AllocatedAt:   allocatedAt,
		CreatedAt:     allocatedAt,
	}
	if err := allocation.Validate(); err != nil {
		return Allocation{}, err
	}

	candidate := *payment
	candidate.AllocatedAmount.MinorUnits += amount.MinorUnits
	candidate.UpdatedAt = allocatedAt
	if candidate.AllocatedAmount.Equal(candidate.AmountDue) {
		candidate.Status = PaymentStatusPaid
		candidate.StatusChangedAt = allocatedAt
		candidate.PaidAt = &allocatedAt
	} else if candidate.Status == PaymentStatusPending {
		candidate.Status = PaymentStatusPartiallyPaid
		candidate.StatusChangedAt = allocatedAt
	}
	if err := candidate.Validate(); err != nil {
		return Allocation{}, err
	}
	*payment = candidate
	return allocation, nil
}
