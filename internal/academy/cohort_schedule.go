package academy

import (
	"context"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

type UpdateCohortScheduleInput struct {
	ActorID             UserID
	CohortID            CohortID
	ExpectedUpdatedAt   time.Time
	ApplicationsOpenAt  time.Time
	ApplicationsCloseAt time.Time
	StartsAt            time.Time
	EndsAt              time.Time
}

func (service *AdministrationService) UpdateCohortSchedule(ctx context.Context, input UpdateCohortScheduleInput) (Cohort, error) {
	if err := service.available(); err != nil {
		return Cohort{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionCohortAdminister); err != nil {
		return Cohort{}, err
	}
	cohort, err := service.store.FindCohort(ctx, input.CohortID)
	if err != nil {
		return Cohort{}, err
	}
	if cohort.Status != CohortStatusDraft {
		return Cohort{}, ErrAdministrationConflict
	}
	if !cohort.UpdatedAt.Equal(input.ExpectedUpdatedAt) {
		return Cohort{}, ErrConcurrentAdministrationUpdate
	}
	cohort.ApplicationsOpenAt = input.ApplicationsOpenAt
	cohort.ApplicationsCloseAt = input.ApplicationsCloseAt
	cohort.StartsAt = input.StartsAt
	cohort.EndsAt = input.EndsAt
	cohort.UpdatedAt = service.clock.Now().UTC()
	if err := cohort.Validate(); err != nil {
		return Cohort{}, err
	}
	store, ok := service.store.(interface {
		UpdateEmptyDraftSchedule(context.Context, Cohort, time.Time, UserID) (Cohort, error)
	})
	if !ok {
		return Cohort{}, ErrAdministrationUnavailable
	}
	return store.UpdateEmptyDraftSchedule(ctx, cohort, input.ExpectedUpdatedAt, input.ActorID)
}

func (store *PostgreSQLAdministrationStore) UpdateEmptyDraftSchedule(ctx context.Context, cohort Cohort, expected time.Time, actor UserID) (Cohort, error) {
	if err := store.available(); err != nil {
		return Cohort{}, err
	}
	if err := cohort.Validate(); err != nil {
		return Cohort{}, err
	}
	if err := validateUserID("actor_id", actor); err != nil {
		return Cohort{}, err
	}
	var result Cohort
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		status, err := lockCohortStatusForUpdate(ctx, tx, cohort.ID, expected)
		if err != nil {
			return err
		}
		if status != CohortStatusDraft {
			return ErrAdministrationConflict
		}
		var hasCourses bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.courses WHERE cohort_id=$1::uuid)`, cohort.ID).Scan(&hasCourses); err != nil {
			return err
		}
		if hasCourses {
			return ErrAdministrationConflict
		}
		result, err = scanCohort(tx.QueryRow(ctx, `UPDATE academy.cohorts SET applications_open_at=$2,applications_close_at=$3,starts_at=$4,ends_at=$5,updated_at=$6 WHERE id=$1::uuid AND updated_at=$7 RETURNING `+cohortProjection, cohort.ID, cohort.ApplicationsOpenAt, cohort.ApplicationsCloseAt, cohort.StartsAt, cohort.EndsAt, cohort.UpdatedAt, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentAdministrationUpdate
		}
		if err != nil {
			return err
		}
		return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{Type: "academy.cohort.schedule_changed.v1", Subject: string(result.ID), OccurredAt: result.UpdatedAt, Payload: administrationEventPayload{Operation: "cohort_schedule_changed", ActorID: actor, CohortID: &result.ID, Status: result.Status.String()}})
	})
	if err != nil {
		return Cohort{}, mapAcademyWriteError("update empty draft cohort schedule", err)
	}
	return result, nil
}
