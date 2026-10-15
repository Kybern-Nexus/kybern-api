package academy

import (
	"context"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

var ErrCoursePaymentOptionsLocked = errors.New("course installment terms have pending applicant commitments")

const AcademyCoursePaymentOptionsChangedEventType = "academy.course.payment_options_changed.v1"

type ChangeCoursePaymentOptionsInput struct {
	ActorID           UserID
	CourseID          CourseID
	ExpectedUpdatedAt time.Time
	Terms             CourseInstallmentTerms
}
type coursePaymentOptionsWriter interface {
	ChangeCoursePaymentOptions(context.Context, ChangeCoursePaymentOptionsInput, time.Time) (Course, error)
}

func (service *AdministrationService) ChangeCoursePaymentOptions(ctx context.Context, input ChangeCoursePaymentOptionsInput) (Course, error) {
	if err := service.available(); err != nil {
		return Course{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionCourseAdminister); err != nil {
		return Course{}, err
	}
	if input.ExpectedUpdatedAt.IsZero() {
		return Course{}, invalidField("expected_updated_at", "is required")
	}
	writer, ok := service.store.(coursePaymentOptionsWriter)
	if !ok {
		return Course{}, ErrAdministrationUnavailable
	}
	result, err := writer.ChangeCoursePaymentOptions(ctx, input, service.clock.Now().UTC())
	if err != nil {
		return Course{}, service.storeFailure("change course payment options", err)
	}
	return result, nil
}
func (store *PostgreSQLAdministrationStore) ChangeCoursePaymentOptions(ctx context.Context, input ChangeCoursePaymentOptionsInput, at time.Time) (Course, error) {
	if err := store.available(); err != nil {
		return Course{}, err
	}
	if err := validateCourseID(input.CourseID); err != nil {
		return Course{}, err
	}
	if err := validateUserID("actor_id", input.ActorID); err != nil {
		return Course{}, err
	}
	if err := validateAdministrationUpdate(at, input.ExpectedUpdatedAt); err != nil {
		return Course{}, err
	}
	var stored Course
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var cohortID string
		if err := tx.QueryRow(ctx, `SELECT cohort_id::text FROM academy.courses WHERE id=$1::uuid`, input.CourseID).Scan(&cohortID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrCourseNotFound
			}
			return err
		}
		cohort, err := scanCohort(tx.QueryRow(ctx, `SELECT `+cohortProjection+` FROM academy.cohorts WHERE id=$1::uuid FOR UPDATE`, cohortID))
		if err != nil {
			return err
		}
		course, err := scanCourse(tx.QueryRow(ctx, `SELECT `+courseProjection+` FROM academy.courses WHERE id=$1::uuid FOR UPDATE`, input.CourseID))
		if err != nil {
			return err
		}
		if !course.UpdatedAt.Equal(input.ExpectedUpdatedAt) {
			return ErrConcurrentAdministrationUpdate
		}
		if course.Status == CourseStatusArchived || !cohortAllowsCourseChanges(cohort.Status) || !at.Before(cohort.StartsAt) {
			return ErrAdministrationConflict
		}
		if err := input.Terms.Validate(course.TuitionAmountMinor); err != nil {
			return err
		}
		if input.Terms.Enabled && course.TuitionAmountMinor-input.Terms.InitialAmountMinor < int64(input.Terms.Count-1) {
			return invalidField("installment_initial_amount_minor", "must leave at least one minor unit per remaining installment")
		}
		if course.InstallmentTerms == input.Terms {
			stored = course
			return nil
		}
		// Submission locks this course too. Protect pending selections until the
		// applicant finishes or abandons that application, even if its hold expires.
		var pending bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.applications WHERE course_id=$1::uuid AND payment_plan='installments' AND status IN ('payment_pending','expired'))`, course.ID).Scan(&pending); err != nil {
			return err
		}
		if pending {
			return ErrCoursePaymentOptionsLocked
		}
		stored, err = scanCourse(tx.QueryRow(ctx, `UPDATE academy.courses SET installment_enabled=$2,installment_initial_amount_minor=$3,installment_count=$4,installment_interval_days=$5,installment_grace_days=$6,updated_at=$7 WHERE id=$1::uuid RETURNING `+courseProjection, course.ID, input.Terms.Enabled, nullableInstallmentAmount(input.Terms), nullableInstallmentCount(input.Terms), nullableInstallmentInterval(input.Terms), nullableInstallmentGrace(input.Terms), at))
		if err != nil {
			return err
		}
		return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{Type: AcademyCoursePaymentOptionsChangedEventType, Subject: string(course.ID), OccurredAt: at, Payload: administrationEventPayload{Operation: "change_course_payment_options", ActorID: input.ActorID, CourseID: &course.ID, CohortID: &course.CohortID}})
	})
	if errors.Is(err, ErrCoursePaymentOptionsLocked) {
		return Course{}, err
	}
	if err != nil {
		return Course{}, mapAcademyWriteError("change course payment options", err)
	}
	return stored, nil
}
