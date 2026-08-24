package installmentbilling

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/google/uuid"
)

const InstallmentOverdueEventType = "billing.installment.overdue.v1"

type Runtime struct {
	db       Database
	logger   *slog.Logger
	interval time.Duration
	batch    int
}

func NewRuntime(db Database, logger *slog.Logger) (*Runtime, error) {
	if db == nil || logger == nil {
		return nil, errors.New("installment overdue runtime requires database and logger")
	}
	return &Runtime{db: db, logger: logger, interval: time.Hour, batch: 100}, nil
}

func (runtime *Runtime) Run(ctx context.Context) error {
	if _, err := runtime.RunPass(ctx, time.Now().UTC()); err != nil {
		runtime.logger.Error("installment overdue pass failed", "error", err)
	}
	ticker := time.NewTicker(runtime.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-ticker.C:
			count, err := runtime.RunPass(ctx, now.UTC())
			if err != nil {
				runtime.logger.Error("installment overdue pass failed", "error", err)
				continue
			}
			if count > 0 {
				runtime.logger.Warn("installment overdue state advanced", "installments", count)
			}
		}
	}
}

func (runtime *Runtime) RunPass(ctx context.Context, at time.Time) (int, error) {
	count := 0
	err := runtime.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		rows, err := tx.Query(ctx, `SELECT installment.id::text,payment.subject_id::text FROM billing.installments installment JOIN billing.installment_plans plan ON plan.id=installment.plan_id JOIN billing.payments payment ON payment.id=plan.payment_id WHERE installment.status='due' AND installment.due_at + make_interval(days => plan.grace_days) < $1 AND payment.allocated_amount_minor < installment.cumulative_due_minor ORDER BY installment.due_at,installment.id FOR UPDATE OF installment SKIP LOCKED LIMIT $2`, at, runtime.batch)
		if err != nil {
			return err
		}
		defer rows.Close()
		type candidate struct{ installment, application string }
		var candidates []candidate
		for rows.Next() {
			var value candidate
			if err := rows.Scan(&value.installment, &value.application); err != nil {
				return err
			}
			candidates = append(candidates, value)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, value := range candidates {
			var enrollment string
			var currentLock *string
			if err := tx.QueryRow(ctx, `SELECT id::text,payment_lock_id::text FROM academy.enrollments WHERE application_id=$1::uuid FOR UPDATE`, value.application).Scan(&enrollment, &currentLock); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE billing.installments SET status='overdue',overdue_at=$2,updated_at=$2 WHERE id=$1::uuid AND status='due'`, value.installment, at); err != nil {
				return err
			}
			if currentLock == nil {
				lockID := uuid.NewString()
				if _, err := tx.Exec(ctx, `INSERT INTO academy.enrollment_payment_locks(id,enrollment_id,installment_id,locked_at,created_at,updated_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4,$4,$4)`, lockID, enrollment, value.installment, at); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `UPDATE academy.enrollments SET payment_lock_id=$2::uuid WHERE id=$1::uuid AND payment_lock_id IS NULL`, enrollment, lockID); err != nil {
					return err
				}
			}
			payload, _ := json.Marshal(map[string]any{"installmentId": value.installment, "applicationId": value.application, "enrollmentId": enrollment, "lockedAt": at})
			if _, err := outbox.NewRepository(tx).Enqueue(ctx, outbox.Event{Type: InstallmentOverdueEventType, Version: 1, Source: "kybern-api/billing", Subject: value.installment, Payload: payload, OccurredAt: at}); err != nil {
				return err
			}
			count++
		}
		return nil
	})
	return count, err
}
