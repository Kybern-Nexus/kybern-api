package consulting

import (
	"context"
	"crypto/subtle"
	"errors"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

// ImportLead persists historical intake within the caller's import transaction.
// History must not enqueue a live lead-created notification. The mapping and
// lead commit together. Existing operational status/assignment are preserved.
func ImportLead(ctx context.Context, tx database.Transaction, value Lead) (SubmitLeadResult, error) {
	if tx == nil {
		return SubmitLeadResult{}, ErrUnavailable
	}
	validated, err := NewLead(value.ID, SubmitLeadInput{FirstName: value.FirstName, LastName: value.LastName, Email: value.Email, Company: value.Company, Role: value.Role, Message: value.Message, Submission: value.Submission}, value.SubmittedAt)
	if err != nil {
		return SubmitLeadResult{}, err
	}
	stored, err := scanLead(tx.QueryRow(ctx, `INSERT INTO consulting.leads (
		id,first_name,last_name,email,normalized_email,company,role,message,status,
		submission_digest,payload_digest,version,submitted_at,updated_at
	) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
	ON CONFLICT DO NOTHING RETURNING `+leadProjection,
		validated.ID, validated.FirstName, validated.LastName, validated.Email, validated.NormalizedEmail,
		validated.Company, validated.Role, validated.Message, validated.Status,
		validated.Submission[:], validated.Payload[:], validated.Version, validated.SubmittedAt, validated.UpdatedAt))
	if err == nil {
		return SubmitLeadResult{Lead: stored}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return SubmitLeadResult{}, ErrUnavailable
	}
	return VerifyImportedLead(ctx, tx, validated)
}

// VerifyImportedLead checks immutable historical intake without inserting or
// repairing missing records. Current operational state is deliberately ignored.
func VerifyImportedLead(ctx context.Context, tx database.Transaction, validated Lead) (SubmitLeadResult, error) {
	if tx == nil {
		return SubmitLeadResult{}, ErrUnavailable
	}
	stored, err := scanLead(tx.QueryRow(ctx, `SELECT `+leadProjection+` FROM consulting.leads WHERE id=$1::uuid FOR SHARE`, validated.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return SubmitLeadResult{}, ErrIdempotencyConflict
	}
	if err != nil {
		return SubmitLeadResult{}, ErrUnavailable
	}
	if subtle.ConstantTimeCompare(stored.Submission[:], validated.Submission[:]) != 1 ||
		subtle.ConstantTimeCompare(stored.Payload[:], validated.Payload[:]) != 1 ||
		stored.FirstName != validated.FirstName || stored.LastName != validated.LastName ||
		stored.Email != validated.Email || stored.NormalizedEmail != validated.NormalizedEmail ||
		stored.Company != validated.Company || stored.Role != validated.Role || stored.Message != validated.Message ||
		!stored.SubmittedAt.Equal(validated.SubmittedAt) {
		return SubmitLeadResult{}, ErrIdempotencyConflict
	}
	return SubmitLeadResult{Lead: stored, Replayed: true}, nil
}
