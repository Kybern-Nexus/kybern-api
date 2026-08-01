package billing

import "time"

// Allocation is an immutable ledger entry applying settled transaction funds
// to one payment obligation. Repositories later enforce aggregate limits and
// concurrency constraints across all allocations for a transaction/payment.
type Allocation struct {
	ID            AllocationID
	PaymentID     PaymentID
	TransactionID TransactionID
	Amount        Money
	AllocatedAt   time.Time
	CreatedAt     time.Time
}

func (allocation Allocation) Validate() error {
	if err := validateAllocationID(allocation.ID); err != nil {
		return err
	}
	if err := validatePaymentID(allocation.PaymentID); err != nil {
		return err
	}
	if err := validateTransactionID(allocation.TransactionID); err != nil {
		return err
	}
	if err := validatePositiveMoney("allocation_amount", allocation.Amount); err != nil {
		return err
	}
	if allocation.CreatedAt.IsZero() {
		return invalidField("created_at", "is required")
	}
	if allocation.AllocatedAt.IsZero() {
		return invalidField("allocated_at", "is required")
	}
	if !allocation.AllocatedAt.Equal(allocation.CreatedAt) {
		return invalidField("allocated_at", "must equal created_at")
	}
	return nil
}
