package consulting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/jackc/pgx/v5"
)

type AdministrationStore interface {
	ListLeads(context.Context, LeadFilters) (LeadPage, error)
	Lead(context.Context, LeadID) (Lead, error)
	LeadDetail(context.Context, LeadID) (LeadDetail, error)
	AssignLead(context.Context, LeadAssignmentHistory, int64) (Lead, error)
	ChangeLeadStatus(context.Context, LeadStatusHistory, int64) (Lead, error)
	AddLeadNote(context.Context, LeadNote) (LeadNote, error)
}

func (store *PostgreSQLAdministrationStore) Lead(ctx context.Context, id LeadID) (Lead, error) {
	if store == nil || store.db == nil {
		return Lead{}, ErrUnavailable
	}
	lead, err := scanLead(store.db.QueryRow(ctx, `SELECT `+leadProjection+` FROM consulting.leads WHERE id=$1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Lead{}, ErrLeadNotFound
	}
	if err != nil {
		return Lead{}, fmt.Errorf("read Consulting lead: %w", err)
	}
	return lead, nil
}

type PostgreSQLAdministrationStore struct{ db Database }

func NewPostgreSQLAdministrationStore(db Database) *PostgreSQLAdministrationStore {
	return &PostgreSQLAdministrationStore{db: db}
}

func (store *PostgreSQLAdministrationStore) ListLeads(ctx context.Context, filters LeadFilters) (LeadPage, error) {
	if store == nil || store.db == nil {
		return LeadPage{}, ErrUnavailable
	}
	var status any
	if filters.Status != nil {
		status = string(*filters.Status)
	}
	var assigned any
	if filters.AssignedTo != nil {
		assigned = string(*filters.AssignedTo)
	}
	rows, err := store.db.Query(ctx, `SELECT `+leadProjection+`,COUNT(*) OVER()
        FROM consulting.leads
        WHERE ($1::text IS NULL OR status=$1)
          AND ($2::uuid IS NULL OR assigned_to_user_id=$2)
        ORDER BY submitted_at DESC,id DESC LIMIT $3 OFFSET $4`, status, assigned, filters.Limit, filters.Offset)
	if err != nil {
		return LeadPage{}, fmt.Errorf("list Consulting leads: %w", err)
	}
	defer rows.Close()
	page := LeadPage{Items: []Lead{}, Limit: filters.Limit, Offset: filters.Offset}
	for rows.Next() {
		lead, total, err := scanLeadWithTotal(rows)
		if err != nil {
			return LeadPage{}, fmt.Errorf("decode Consulting lead list: %w", err)
		}
		page.Items = append(page.Items, lead)
		page.Total = total
	}
	if err := rows.Err(); err != nil {
		return LeadPage{}, fmt.Errorf("iterate Consulting lead list: %w", err)
	}
	if len(page.Items) == 0 {
		err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM consulting.leads
            WHERE ($1::text IS NULL OR status=$1)
              AND ($2::uuid IS NULL OR assigned_to_user_id=$2)`, status, assigned).Scan(&page.Total)
		if err != nil {
			return LeadPage{}, fmt.Errorf("count Consulting leads: %w", err)
		}
	}
	return page, nil
}

func (store *PostgreSQLAdministrationStore) LeadDetail(ctx context.Context, id LeadID) (LeadDetail, error) {
	if store == nil || store.db == nil {
		return LeadDetail{}, ErrUnavailable
	}
	lead, err := store.Lead(ctx, id)
	if err != nil {
		return LeadDetail{}, err
	}
	detail := LeadDetail{Lead: lead, Statuses: []LeadStatusHistory{}, Assignments: []LeadAssignmentHistory{}, Notes: []LeadNote{}}
	statusRows, err := store.db.Query(ctx, `SELECT id::text,lead_id::text,from_status,to_status,actor_user_id::text,reason,created_at
        FROM consulting.lead_status_history WHERE lead_id=$1::uuid ORDER BY created_at,id`, id)
	if err != nil {
		return LeadDetail{}, fmt.Errorf("list Consulting lead status history: %w", err)
	}
	for statusRows.Next() {
		var value LeadStatusHistory
		if err := statusRows.Scan(&value.ID, &value.LeadID, &value.From, &value.To, &value.ActorID, &value.Reason, &value.CreatedAt); err != nil {
			statusRows.Close()
			return LeadDetail{}, fmt.Errorf("decode Consulting lead status history: %w", err)
		}
		detail.Statuses = append(detail.Statuses, value)
	}
	if err := statusRows.Err(); err != nil {
		statusRows.Close()
		return LeadDetail{}, fmt.Errorf("iterate Consulting lead status history: %w", err)
	}
	statusRows.Close()

	assignmentRows, err := store.db.Query(ctx, `SELECT id::text,lead_id::text,from_user_id::text,to_user_id::text,actor_user_id::text,reason,created_at
        FROM consulting.lead_assignment_history WHERE lead_id=$1::uuid ORDER BY created_at,id`, id)
	if err != nil {
		return LeadDetail{}, fmt.Errorf("list Consulting lead assignment history: %w", err)
	}
	for assignmentRows.Next() {
		var value LeadAssignmentHistory
		if err := assignmentRows.Scan(&value.ID, &value.LeadID, &value.From, &value.To, &value.ActorID, &value.Reason, &value.CreatedAt); err != nil {
			assignmentRows.Close()
			return LeadDetail{}, fmt.Errorf("decode Consulting lead assignment history: %w", err)
		}
		detail.Assignments = append(detail.Assignments, value)
	}
	if err := assignmentRows.Err(); err != nil {
		assignmentRows.Close()
		return LeadDetail{}, fmt.Errorf("iterate Consulting lead assignment history: %w", err)
	}
	assignmentRows.Close()

	noteRows, err := store.db.Query(ctx, `SELECT id::text,lead_id::text,author_user_id::text,body,created_at
        FROM consulting.lead_notes WHERE lead_id=$1::uuid ORDER BY created_at,id`, id)
	if err != nil {
		return LeadDetail{}, fmt.Errorf("list Consulting lead notes: %w", err)
	}
	defer noteRows.Close()
	for noteRows.Next() {
		var value LeadNote
		if err := noteRows.Scan(&value.ID, &value.LeadID, &value.AuthorID, &value.Body, &value.CreatedAt); err != nil {
			return LeadDetail{}, fmt.Errorf("decode Consulting lead note: %w", err)
		}
		detail.Notes = append(detail.Notes, value)
	}
	if err := noteRows.Err(); err != nil {
		return LeadDetail{}, fmt.Errorf("iterate Consulting lead notes: %w", err)
	}
	return detail, nil
}

func (store *PostgreSQLAdministrationStore) AssignLead(ctx context.Context, history LeadAssignmentHistory, expectedVersion int64) (Lead, error) {
	if store == nil || store.db == nil {
		return Lead{}, ErrUnavailable
	}
	var result Lead
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := scanLead(tx.QueryRow(ctx, `SELECT `+leadProjection+` FROM consulting.leads WHERE id=$1::uuid FOR UPDATE`, history.LeadID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLeadNotFound
		}
		if err != nil {
			return fmt.Errorf("lock Consulting lead for assignment: %w", err)
		}
		if current.Version != expectedVersion {
			return ErrConcurrentUpdate
		}
		if sameUser(current.AssignedTo, history.To) {
			return ErrConflict
		}
		history.From = current.AssignedTo
		var assignedAt *time.Time
		if history.To != nil {
			assignedAt = &history.CreatedAt
		}
		result, err = scanLead(tx.QueryRow(ctx, `UPDATE consulting.leads
            SET assigned_to_user_id=$2::uuid,assigned_at=$3,version=version+1,updated_at=$4
            WHERE id=$1::uuid RETURNING `+leadProjection,
			history.LeadID, nullableUserID(history.To), assignedAt, history.CreatedAt))
		if err != nil {
			return fmt.Errorf("update Consulting lead assignment: %w", err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO consulting.lead_assignment_history
            (id,lead_id,from_user_id,to_user_id,actor_user_id,reason,created_at)
            VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6,$7)`,
			history.ID, history.LeadID, nullableUserID(history.From), nullableUserID(history.To), history.ActorID, history.Reason, history.CreatedAt)
		if err != nil {
			return fmt.Errorf("record Consulting lead assignment: %w", err)
		}
		return nil
	})
	return result, err
}

func (store *PostgreSQLAdministrationStore) ChangeLeadStatus(ctx context.Context, history LeadStatusHistory, expectedVersion int64) (Lead, error) {
	if store == nil || store.db == nil {
		return Lead{}, ErrUnavailable
	}
	var result Lead
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := scanLead(tx.QueryRow(ctx, `SELECT `+leadProjection+` FROM consulting.leads WHERE id=$1::uuid FOR UPDATE`, history.LeadID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLeadNotFound
		}
		if err != nil {
			return fmt.Errorf("lock Consulting lead for lifecycle change: %w", err)
		}
		if current.Version != expectedVersion {
			return ErrConcurrentUpdate
		}
		if current.Status != history.From || !leadTransitionAllowed(current.Status, history.To) {
			return ErrInvalidTransition
		}
		var closedAt *time.Time
		if history.To.Terminal() {
			closedAt = &history.CreatedAt
		}
		result, err = scanLead(tx.QueryRow(ctx, `UPDATE consulting.leads
            SET status=$2,closed_at=$3,version=version+1,updated_at=$4
            WHERE id=$1::uuid RETURNING `+leadProjection,
			history.LeadID, history.To, closedAt, history.CreatedAt))
		if err != nil {
			return fmt.Errorf("update Consulting lead lifecycle: %w", err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO consulting.lead_status_history
            (id,lead_id,from_status,to_status,actor_user_id,reason,created_at)
            VALUES ($1::uuid,$2::uuid,$3,$4,$5::uuid,$6,$7)`,
			history.ID, history.LeadID, history.From, history.To, history.ActorID, history.Reason, history.CreatedAt)
		if err != nil {
			return fmt.Errorf("record Consulting lead lifecycle: %w", err)
		}
		payload, err := json.Marshal(struct {
			LeadID    LeadID     `json:"leadId"`
			From      LeadStatus `json:"from"`
			To        LeadStatus `json:"to"`
			ChangedAt time.Time  `json:"changedAt"`
		}{history.LeadID, history.From, history.To, history.CreatedAt})
		if err != nil {
			return fmt.Errorf("encode Consulting lead status event: %w", err)
		}
		if _, err := outbox.NewRepository(tx).Enqueue(ctx, outbox.Event{
			Type: LeadStatusChangedEventType, Version: 1, Source: leadEventSource,
			Subject: string(history.LeadID), Payload: payload, OccurredAt: history.CreatedAt,
		}); err != nil {
			return fmt.Errorf("enqueue Consulting lead status event: %w", err)
		}
		return nil
	})
	return result, err
}

func (store *PostgreSQLAdministrationStore) AddLeadNote(ctx context.Context, note LeadNote) (LeadNote, error) {
	if store == nil || store.db == nil {
		return LeadNote{}, ErrUnavailable
	}
	var stored LeadNote
	err := store.db.QueryRow(ctx, `INSERT INTO consulting.lead_notes (id,lead_id,author_user_id,body,created_at)
        SELECT $1::uuid,$2::uuid,$3::uuid,$4,$5 WHERE EXISTS (SELECT 1 FROM consulting.leads WHERE id=$2::uuid)
        RETURNING id::text,lead_id::text,author_user_id::text,body,created_at`,
		note.ID, note.LeadID, note.AuthorID, note.Body, note.CreatedAt).
		Scan(&stored.ID, &stored.LeadID, &stored.AuthorID, &stored.Body, &stored.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return LeadNote{}, ErrLeadNotFound
	}
	if err != nil {
		return LeadNote{}, fmt.Errorf("append Consulting lead note: %w", err)
	}
	return stored, nil
}

func scanLeadWithTotal(row pgx.Row) (Lead, int, error) {
	var value Lead
	var assignedTo *string
	var submission, payload []byte
	var total int
	err := row.Scan(&value.ID, &value.FirstName, &value.LastName, &value.Email, &value.NormalizedEmail,
		&value.Company, &value.Role, &value.Message, &value.Status, &assignedTo, &value.AssignedAt, &value.ClosedAt,
		&submission, &payload, &value.Version, &value.SubmittedAt, &value.UpdatedAt, &total)
	if err != nil {
		return Lead{}, 0, err
	}
	if assignedTo != nil {
		assigned := UserID(*assignedTo)
		value.AssignedTo = &assigned
	}
	if len(submission) != 32 || len(payload) != 32 {
		return Lead{}, 0, errors.New("Consulting lead contains an invalid digest")
	}
	copy(value.Submission[:], submission)
	copy(value.Payload[:], payload)
	return value, total, nil
}

func sameUser(left, right *UserID) bool {
	return left == nil && right == nil || left != nil && right != nil && *left == *right
}

func nullableUserID(value *UserID) any {
	if value == nil {
		return nil
	}
	return string(*value)
}
