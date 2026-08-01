package academy

import (
	"context"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

const AcademyApplicationPurgedEventType = "academy.application.purged.v1"

func (store *PostgreSQLApplicationEnrollmentStore) AbandonStaleApplicationDrafts(
	ctx context.Context,
	inactiveBefore time.Time,
	abandonedAt time.Time,
	limit int,
) (int, error) {
	if err := store.available(); err != nil {
		return 0, err
	}
	if inactiveBefore.IsZero() || abandonedAt.IsZero() || !inactiveBefore.Before(abandonedAt) {
		return 0, invalidField("retention_time", "must contain an ordered cutoff and transition time")
	}
	if limit < 1 || limit > maxApplicationDraftCleanupBatchSize {
		return 0, invalidField("batch_size", "must be between 1 and 100")
	}
	count := 0
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		rows, err := tx.Query(ctx, `
			WITH candidates AS (
			    SELECT id
			    FROM academy.applications
			    WHERE status = 'draft' AND updated_at <= $1
			    ORDER BY updated_at, id
			    FOR UPDATE SKIP LOCKED
			    LIMIT $3
			)
			UPDATE academy.applications AS application
			SET status = 'abandoned', abandoned_at = $2, updated_at = $2
			FROM candidates
			WHERE application.id = candidates.id
			RETURNING `+qualifiedApplicationProjection,
			inactiveBefore, abandonedAt, limit,
		)
		if err != nil {
			return err
		}
		defer rows.Close()
		applications := make([]Application, 0, limit)
		for rows.Next() {
			application, scanErr := scanApplication(rows)
			if scanErr != nil {
				return scanErr
			}
			applications = append(applications, application)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		for _, application := range applications {
			if err := enqueueApplicationStatusChanged(ctx, tx, application, nil); err != nil {
				return err
			}
		}
		count = len(applications)
		return nil
	})
	if err != nil {
		return 0, mapApplicationEnrollmentWriteError("abandon stale academy application drafts", err)
	}
	return count, nil
}

func (store *PostgreSQLApplicationEnrollmentStore) PurgeAbandonedApplications(
	ctx context.Context,
	abandonedBefore time.Time,
	purgedAt time.Time,
	limit int,
) (int, error) {
	if err := store.available(); err != nil {
		return 0, err
	}
	if abandonedBefore.IsZero() || purgedAt.IsZero() || !abandonedBefore.Before(purgedAt) {
		return 0, invalidField("retention_time", "must contain an ordered cutoff and purge time")
	}
	if limit < 1 || limit > maxApplicationDraftCleanupBatchSize {
		return 0, invalidField("batch_size", "must be between 1 and 100")
	}
	count := 0
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		rows, err := tx.Query(ctx, `
			SELECT `+applicationProjection+`
			FROM academy.applications
			WHERE status = 'abandoned' AND abandoned_at <= $1
			ORDER BY abandoned_at, id
			FOR UPDATE SKIP LOCKED
			LIMIT $2`, abandonedBefore, limit)
		if err != nil {
			return err
		}
		applications := make([]Application, 0, limit)
		for rows.Next() {
			application, scanErr := scanApplication(rows)
			if scanErr != nil {
				rows.Close()
				return scanErr
			}
			applications = append(applications, application)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, application := range applications {
			if _, err := tx.Exec(ctx, `DELETE FROM academy.application_profiles WHERE application_id = $1::uuid`, application.ID); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `
				DELETE FROM academy.applications
				WHERE id = $1::uuid AND status = 'abandoned' AND updated_at = $2`,
				application.ID, application.UpdatedAt,
			)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return ErrConcurrentApplicationEnrollmentUpdate
			}
			if err := enqueueApplicationEnrollmentEvent(ctx, tx, applicationEnrollmentEvent{
				Type: AcademyApplicationPurgedEventType, Subject: string(application.ID), OccurredAt: purgedAt,
				Payload: applicationEnrollmentEventPayload{
					Operation: "application_purged", ApplicationID: &application.ID,
					CohortID: &application.CohortID, CourseID: &application.CourseID,
					UserID: &application.ApplicantUserID, Status: "purged",
				},
			}); err != nil {
				return err
			}
		}
		count = len(applications)
		return nil
	})
	if err != nil {
		return 0, mapApplicationEnrollmentWriteError("purge abandoned academy applications", err)
	}
	return count, nil
}
