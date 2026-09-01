package consulting

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/jackc/pgx/v5"
)

type Database interface {
	database.DBTX
	WithinTransaction(context.Context, func(database.Transaction) error) error
}

type PostgreSQLLeadStore struct{ db Database }

func NewPostgreSQLLeadStore(db Database) *PostgreSQLLeadStore { return &PostgreSQLLeadStore{db: db} }

const leadProjection = `id::text,first_name,last_name,email,normalized_email,company,role,message,status,assigned_to_user_id::text,assigned_at,closed_at,submission_digest,payload_digest,version,submitted_at,updated_at`

func (store *PostgreSQLLeadStore) CaptureLead(ctx context.Context, value Lead) (SubmitLeadResult, error) {
	if store == nil || store.db == nil {
		return SubmitLeadResult{}, ErrUnavailable
	}
	var result SubmitLeadResult
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		stored, err := scanLead(tx.QueryRow(ctx, `INSERT INTO consulting.leads (
            id,first_name,last_name,email,normalized_email,company,role,message,status,
            submission_digest,payload_digest,version,submitted_at,updated_at
        ) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
        ON CONFLICT (submission_digest) DO NOTHING RETURNING `+leadProjection,
			value.ID, value.FirstName, value.LastName, value.Email, value.NormalizedEmail, value.Company,
			value.Role, value.Message, value.Status, value.Submission[:], value.Payload[:], value.Version,
			value.SubmittedAt, value.UpdatedAt))
		if errors.Is(err, pgx.ErrNoRows) {
			stored, err = scanLead(tx.QueryRow(ctx, `SELECT `+leadProjection+` FROM consulting.leads WHERE submission_digest=$1`, value.Submission[:]))
			if err != nil {
				return fmt.Errorf("read replayed Consulting lead: %w", err)
			}
			if subtle.ConstantTimeCompare(stored.Payload[:], value.Payload[:]) != 1 {
				return ErrIdempotencyConflict
			}
			result = SubmitLeadResult{Lead: stored, Replayed: true}
			return nil
		}
		if err != nil {
			return fmt.Errorf("insert Consulting lead: %w", err)
		}
		payload, err := json.Marshal(struct {
			LeadID      LeadID    `json:"leadId"`
			SubmittedAt time.Time `json:"submittedAt"`
		}{stored.ID, stored.SubmittedAt})
		if err != nil {
			return fmt.Errorf("encode Consulting lead event: %w", err)
		}
		if _, err := outbox.NewRepository(tx).Enqueue(ctx, outbox.Event{
			Type: LeadCreatedEventType, Version: 1, Source: leadEventSource, Subject: string(stored.ID),
			Payload: payload, OccurredAt: stored.SubmittedAt,
		}); err != nil {
			return fmt.Errorf("enqueue Consulting lead event: %w", err)
		}
		result = SubmitLeadResult{Lead: stored}
		return nil
	})
	return result, err
}

func scanLead(row pgx.Row) (Lead, error) {
	var value Lead
	var assignedTo *string
	var submission, payload []byte
	err := row.Scan(&value.ID, &value.FirstName, &value.LastName, &value.Email, &value.NormalizedEmail,
		&value.Company, &value.Role, &value.Message, &value.Status, &assignedTo, &value.AssignedAt, &value.ClosedAt, &submission, &payload,
		&value.Version, &value.SubmittedAt, &value.UpdatedAt)
	if err != nil {
		return Lead{}, err
	}
	if assignedTo != nil {
		assigned := UserID(*assignedTo)
		value.AssignedTo = &assigned
	}
	if len(submission) != 32 || len(payload) != 32 {
		return Lead{}, errors.New("Consulting lead contains an invalid digest")
	}
	copy(value.Submission[:], submission)
	copy(value.Payload[:], payload)
	return value, nil
}
