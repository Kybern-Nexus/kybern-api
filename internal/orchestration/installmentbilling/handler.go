package installmentbilling

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/jackc/pgx/v5"
)

type Database interface {
	database.DBTX
	WithinTransaction(context.Context, func(database.Transaction) error) error
}

type Handler struct{ db Database }

func NewHandler(db Database) (*Handler, error) {
	if db == nil {
		return nil, errors.New("installment reconciliation database is required")
	}
	return &Handler{db: db}, nil
}

func (handler *Handler) Handle(ctx context.Context, event outbox.StoredEvent) error {
	payload, err := decode(event)
	if err != nil {
		return err
	}
	return handler.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var planID, status string
		var cohortStarts time.Time
		var intervalDays int
		err := tx.QueryRow(ctx, `SELECT id::text,status,cohort_starts_at,interval_days FROM billing.installment_plans WHERE payment_id=$1::uuid FOR UPDATE`, payload.PaymentID).Scan(&planID, &status, &cohortStarts, &intervalDays)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		received := payload.ReceivedAt.UTC().Truncate(time.Microsecond)
		if status == "pending" {
			var initial int64
			if err := tx.QueryRow(ctx, `SELECT initial_amount_minor FROM billing.installment_plans WHERE id=$1::uuid`, planID).Scan(&initial); err != nil {
				return err
			}
			if payload.AllocatedMinor < initial {
				// Partial off-platform contributions are valid. Leave the plan pending
				// until a later cumulative allocation reaches the initial threshold.
				return nil
			}
			anchor := cohortStarts.UTC()
			if received.After(anchor) {
				anchor = received
			}
			if _, err := tx.Exec(ctx, `UPDATE billing.installment_plans SET status=CASE WHEN $3::bigint=$4::bigint THEN 'paid' ELSE 'active' END,activation_event_id=$2::uuid,activated_at=$5::timestamptz,completed_at=CASE WHEN $3::bigint=$4::bigint THEN $5::timestamptz END,updated_at=$5::timestamptz WHERE id=$1::uuid`, planID, event.ID, payload.AllocatedMinor, payload.AmountDueMinor, received); err != nil {
				return fmt.Errorf("activate installment plan: %w", err)
			}
			if _, err := tx.Exec(ctx, `UPDATE billing.installments SET due_at=CASE WHEN sequence=1 THEN $2::timestamptz ELSE $3::timestamptz + make_interval(days => $4::int * (sequence-1)) END,status=CASE WHEN cumulative_due_minor<=$5::bigint THEN 'paid' ELSE 'due' END,paid_at=CASE WHEN cumulative_due_minor<=$5::bigint THEN $2::timestamptz END,updated_at=$2::timestamptz WHERE plan_id=$1::uuid`, planID, received, anchor, intervalDays, payload.AllocatedMinor); err != nil {
				return fmt.Errorf("schedule installments: %w", err)
			}
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE billing.installments SET status='paid',paid_at=$2,updated_at=$2 WHERE plan_id=$1::uuid AND status IN ('due','overdue') AND cumulative_due_minor<=$3`, planID, received, payload.AllocatedMinor); err != nil {
			return err
		}
		if payload.PaymentStatus == billing.PaymentStatusPaid {
			if _, err := tx.Exec(ctx, `UPDATE billing.installment_plans SET status='paid',completed_at=$2,updated_at=$2 WHERE id=$1::uuid AND status<>'paid'`, planID, received); err != nil {
				return err
			}
		}
		var hasUncovered bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM billing.installments WHERE plan_id=$1::uuid AND status='overdue' AND cumulative_due_minor>$2)`, planID, payload.AllocatedMinor).Scan(&hasUncovered); err != nil {
			return err
		}
		if !hasUncovered {
			if _, err := tx.Exec(ctx, `WITH released AS (UPDATE academy.enrollment_payment_locks payment_lock SET released_at=$2,released_by_event_id=$3::uuid,updated_at=$2 FROM academy.enrollments enrollment JOIN academy.applications application ON application.id=enrollment.application_id WHERE application.id=$1::uuid AND enrollment.payment_lock_id=payment_lock.id AND payment_lock.released_at IS NULL RETURNING enrollment.id) UPDATE academy.enrollments SET payment_lock_id=NULL WHERE id IN (SELECT id FROM released)`, payload.SubjectID, received, event.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (handler *Handler) ShouldActivate(ctx context.Context, eventID string, paymentID billing.PaymentID, status billing.PaymentStatus) (bool, error) {
	var activation *string
	err := handler.db.QueryRow(ctx, `SELECT activation_event_id::text FROM billing.installment_plans WHERE payment_id=$1::uuid`, paymentID).Scan(&activation)
	if errors.Is(err, pgx.ErrNoRows) {
		return status == billing.PaymentStatusPaid, nil
	}
	if err != nil {
		return false, err
	}
	return activation != nil && *activation == eventID, nil
}

func decode(event outbox.StoredEvent) (billing.PaymentReceivedEventPayload, error) {
	if event.Type != billing.PaymentReceivedEventType || event.Version != 1 {
		return billing.PaymentReceivedEventPayload{}, errors.New("invalid payment event")
	}
	decoder := json.NewDecoder(bytes.NewReader(event.Payload))
	decoder.DisallowUnknownFields()
	var payload billing.PaymentReceivedEventPayload
	if err := decoder.Decode(&payload); err != nil {
		return payload, err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return payload, errors.New("trailing payment event content")
	}
	return payload, nil
}
