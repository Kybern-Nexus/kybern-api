package academy

import (
	"context"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

const AcademyCourseAdmissionsChangedEventType = "academy.course.admissions_changed.v1"

type ChangeCourseAdmissionsInput struct {
	ActorID           UserID
	CourseID          CourseID
	ExpectedUpdatedAt time.Time
	Open              bool
}
type courseAdmissionsWriter interface {
	ChangeCourseAdmissions(context.Context, CourseID, time.Time, bool, time.Time, UserID, bool) (Course, error)
}

func (service *AdministrationService) ChangeCourseAdmissions(ctx context.Context, input ChangeCourseAdmissionsInput) (Course, error) {
	if err := service.available(); err != nil {
		return Course{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionCourseAdminister); err != nil {
		return Course{}, err
	}
	if input.ExpectedUpdatedAt.IsZero() {
		return Course{}, invalidField("expected_updated_at", "is required")
	}
	canOpenParent, err := service.authorizer.HasPermission(ctx, input.ActorID, PermissionCohortAdminister)
	if err != nil {
		return Course{}, ErrAdministrationUnavailable
	}
	writer, ok := service.store.(courseAdmissionsWriter)
	if !ok {
		return Course{}, ErrAdministrationUnavailable
	}
	course, err := writer.ChangeCourseAdmissions(ctx, input.CourseID, input.ExpectedUpdatedAt, input.Open, service.clock.Now().UTC(), input.ActorID, canOpenParent)
	if err != nil {
		return Course{}, service.storeFailure("change course admissions", err)
	}
	return course, nil
}
func (store *PostgreSQLAdministrationStore) ChangeCourseAdmissions(ctx context.Context, id CourseID, expected time.Time, open bool, at time.Time, actor UserID, canOpenParent bool) (Course, error) {
	if err := store.available(); err != nil {
		return Course{}, err
	}
	if err := validateCourseID(id); err != nil {
		return Course{}, err
	}
	if err := validateUserID("actor_id", actor); err != nil {
		return Course{}, err
	}
	if err := validateAdministrationUpdate(at, expected); err != nil {
		return Course{}, err
	}
	var stored Course
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var cohortID string
		if err := tx.QueryRow(ctx, `SELECT cohort_id::text FROM academy.courses WHERE id=$1::uuid`, id).Scan(&cohortID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrCourseNotFound
			}
			return err
		}
		cohort, err := scanCohort(tx.QueryRow(ctx, `SELECT `+cohortProjection+` FROM academy.cohorts WHERE id=$1::uuid FOR UPDATE`, cohortID))
		if err != nil {
			return err
		}
		course, err := scanCourse(tx.QueryRow(ctx, `SELECT `+courseProjection+` FROM academy.courses WHERE id=$1::uuid FOR UPDATE`, id))
		if err != nil {
			return err
		}
		if !course.UpdatedAt.Equal(expected) {
			return ErrConcurrentAdministrationUpdate
		}
		if open {
			if course.Status != CourseStatusPublished || course.TuitionAmountMinor <= 0 {
				return ErrAdministrationConflict
			}
			if !at.Before(cohort.ApplicationsCloseAt) || !at.Before(cohort.StartsAt) || (cohort.Status != CohortStatusDraft && cohort.Status != CohortStatusAcceptingApplications && cohort.Status != CohortStatusApplicationsClosed) {
				return ErrAdministrationConflict
			}
			if cohort.Status != CohortStatusAcceptingApplications {
				if !canOpenParent {
					return ErrAdministrationForbidden
				}
				if err := cohort.OpenForCourseAdmissions(at); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `UPDATE academy.cohorts SET status='accepting_applications',status_changed_at=$2,updated_at=$2 WHERE id=$1::uuid`, cohort.ID, at); err != nil {
					return err
				}
				if err := enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{Type: AcademyCohortStatusChangedEventType, Subject: string(cohort.ID), OccurredAt: at, Payload: administrationEventPayload{Operation: "open_cohort_for_course_admissions", ActorID: actor, CohortID: &cohort.ID, CourseID: &course.ID, Status: string(cohort.Status)}}); err != nil {
					return err
				}
			}
		}
		if course.ApplicationsOpen == open {
			stored = course
			return nil
		}
		stored, err = scanCourse(tx.QueryRow(ctx, `UPDATE academy.courses SET applications_open=$2,updated_at=$3 WHERE id=$1::uuid RETURNING `+courseProjection, id, open, at))
		if err != nil {
			return err
		}
		state := "closed"
		if open {
			state = "open"
		}
		return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{Type: AcademyCourseAdmissionsChangedEventType, Subject: string(id), OccurredAt: at, Payload: administrationEventPayload{Operation: "change_course_admissions", ActorID: actor, CourseID: &stored.ID, CohortID: &stored.CohortID, Status: state}})
	})
	if err != nil {
		return Course{}, mapAcademyWriteError("change course admissions", err)
	}
	return stored, nil
}
