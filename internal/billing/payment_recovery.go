package billing

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type ProviderChargeVerifier interface {
	VerifyCharge(context.Context, string) (string, *PaystackWebhookEvent, error)
}
type PaymentRecoveryService struct {
	store     *PostgreSQLPaymentInitializationStore
	processor *PaystackWebhookService
	provider  ProviderChargeVerifier
}

func NewPaymentRecoveryService(db PaymentInitializationDatabase, provider ProviderChargeVerifier) (*PaymentRecoveryService, error) {
	processor, err := NewPostgreSQLPaystackWebhookService(db)
	if err != nil {
		return nil, err
	}
	return &PaymentRecoveryService{store: NewPostgreSQLPaymentInitializationStore(db), processor: processor, provider: provider}, nil
}
func (s *PaymentRecoveryService) CheckEnrollment(ctx context.Context, actor UserID, application SubjectID) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	if s == nil || s.store == nil || s.provider == nil {
		return "", ErrPaymentProviderUnavailable
	}
	payment, err := s.store.FindPaymentBySubject(ctx, PaymentPurposeAcademyEnrollment, application)
	if errors.Is(err, ErrPaymentNotFound) {
		return "not_started", nil
	}
	if err != nil {
		return "", err
	}
	if payment.PayerUserID != actor {
		return "", ErrPaymentInitializationConflict
	}
	if payment.Status == PaymentStatusPaid {
		return "payment_received", nil
	}
	rows, err := s.store.db.Query(ctx, `SELECT provider_reference FROM billing.transactions WHERE payment_id=$1::uuid AND provider='paystack' AND status='pending' ORDER BY created_at DESC LIMIT 21`, payment.ID)
	if err != nil {
		return "", ErrPaymentInitializationUnavailable
	}
	references := []string{}
	for rows.Next() {
		var reference string
		if err := rows.Scan(&reference); err != nil {
			rows.Close()
			return "", ErrPaymentInitializationUnavailable
		}
		references = append(references, reference)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", ErrPaymentInitializationUnavailable
	}
	if len(references) > 20 {
		return "", ErrPaymentProviderUnavailable
	}
	if len(references) == 0 && payment.AllocatedAmount.MinorUnits > 0 {
		return "payment_received", nil
	}
	processing := false
	for _, reference := range references {
		state, event, err := s.provider.VerifyCharge(ctx, reference)
		if err != nil {
			return "", err
		}
		if state == "payment_processing" {
			processing = true
		}
		if event != nil {
			if _, err := s.processor.Process(ctx, *event); err != nil {
				return "", err
			}
			return "payment_received", nil
		}
	}
	if processing {
		return "payment_processing", nil
	}
	return "not_confirmed", nil
}

func (s *PaymentRecoveryService) EnrollmentSubjectForReference(ctx context.Context, actor UserID, reference string) (SubjectID, error) {
	if s == nil || s.store == nil {
		return "", ErrPaymentInitializationUnavailable
	}
	if err := validateUserID(actor); err != nil {
		return "", err
	}
	if err := validateExternalReference("reference", reference); err != nil {
		return "", err
	}
	var subject SubjectID
	err := s.store.db.QueryRow(ctx, `SELECT p.subject_id::text FROM billing.transactions t JOIN billing.payments p ON p.id=t.payment_id WHERE t.provider='paystack' AND t.provider_reference=$1 AND p.payer_user_id=$2::uuid AND p.purpose='academy_enrollment'`, reference, actor).Scan(&subject)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrPaymentNotFound
	}
	if err != nil {
		return "", ErrPaymentInitializationUnavailable
	}
	return subject, nil
}
