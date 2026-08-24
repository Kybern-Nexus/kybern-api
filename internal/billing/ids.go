package billing

type PaymentID string
type TransactionID string
type ReceiptID string
type AllocationID string
type InstallmentPlanID string
type InstallmentID string
type UserID string
type SubjectID string

func validatePaymentID(value PaymentID) error {
	return validateUUID("payment_id", string(value))
}

func validateTransactionID(value TransactionID) error {
	return validateUUID("transaction_id", string(value))
}

func validateReceiptID(value ReceiptID) error {
	return validateUUID("receipt_id", string(value))
}

func validateAllocationID(value AllocationID) error {
	return validateUUID("allocation_id", string(value))
}

func validateInstallmentPlanID(value InstallmentPlanID) error {
	return validateUUID("installment_plan_id", string(value))
}

func validateInstallmentID(value InstallmentID) error {
	return validateUUID("installment_id", string(value))
}

func validateUserID(value UserID) error {
	return validateUUID("payer_user_id", string(value))
}

func validateSubjectID(value SubjectID) error {
	return validateUUID("subject_id", string(value))
}
