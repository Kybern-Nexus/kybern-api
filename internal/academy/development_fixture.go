package academy

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DevelopmentEnrollmentFixtures is deliberately not part of paid admissions.
// Its only event is a QA audit event; it never emits a settlement or receipt.
// The gateway must explicitly enable it in a development environment.
type DevelopmentEnrollmentFixtures struct {
	store    *PostgreSQLApplicationEnrollmentStore
	identity ApplicationEnrollmentIdentity
}

func NewDevelopmentEnrollmentFixtures(db AdministrationDatabase, identity ApplicationEnrollmentIdentity) (*DevelopmentEnrollmentFixtures, error) {
	if db == nil || identity == nil {
		return nil, ErrApplicationEnrollmentUnavailable
	}
	return &DevelopmentEnrollmentFixtures{store: NewPostgreSQLApplicationEnrollmentStore(db), identity: identity}, nil
}

func (service *DevelopmentEnrollmentFixtures) Enroll(ctx context.Context, actor, user UserID, courseID CourseID) (Enrollment, error) {
	if err := validateUserID("actor_id", actor); err != nil {
		return Enrollment{}, err
	}
	if err := validateUserID("user_id", user); err != nil {
		return Enrollment{}, err
	}
	if err := validateCourseID(courseID); err != nil {
		return Enrollment{}, err
	}
	allowed, err := service.identity.HasPermission(ctx, actor, PermissionEnrollmentAdminister)
	if err != nil {
		return Enrollment{}, ErrApplicationEnrollmentUnavailable
	}
	if !allowed {
		return Enrollment{}, ErrAdministrationForbidden
	}
	eligible, err := service.identity.IsEligibleApplicant(ctx, user)
	if err != nil {
		return Enrollment{}, ErrApplicationEnrollmentUnavailable
	}
	if !eligible {
		return Enrollment{}, ErrAdministrationForbidden
	}
	var result Enrollment
	err = service.store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		// Lock the cohort before counting seats or looking for an existing fixture.
		var cohortID string
		if err := tx.QueryRow(ctx, `SELECT cohort_id::text FROM academy.courses WHERE id=$1::uuid`, courseID).Scan(&cohortID); errors.Is(err, pgx.ErrNoRows) {
			return ErrCourseNotFound
		} else if err != nil {
			return err
		}
		cohort, err := scanCohort(tx.QueryRow(ctx, `SELECT `+cohortProjection+` FROM academy.cohorts WHERE id=$1::uuid FOR UPDATE`, cohortID))
		if err != nil {
			return err
		}
		course, err := scanCourse(tx.QueryRow(ctx, `SELECT `+courseProjection+` FROM academy.courses WHERE id=$1::uuid FOR SHARE`, courseID))
		if err != nil {
			return err
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		if !developmentFixtureCourseAllowed(cohort, course, now) {
			return ErrAdministrationForbidden
		}
		existing, err := scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentProjection+` FROM academy.enrollments WHERE course_id=$1::uuid AND user_id=$2::uuid ORDER BY created_at LIMIT 1`, courseID, user))
		if err == nil {
			result = existing
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var occupied int
		if err := tx.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM academy.enrollments WHERE cohort_id=$1::uuid AND status <> 'cancelled') + (SELECT COUNT(*) FROM academy.seat_reservations WHERE cohort_id=$1::uuid AND status='held' AND expires_at>$2)`, cohort.ID, now).Scan(&occupied); err != nil {
			return err
		}
		if occupied >= cohort.Capacity {
			return ErrCohortCapacityReached
		}
		// Minimal admission fixture satisfies existing relational constraints.
		// The reservation marker is a QA identifier, never a Billing event.
		application := Application{ID: ApplicationID(uuid.NewString()), CohortID: cohort.ID, CourseID: course.ID, ApplicantUserID: user, PaymentPlan: PaymentPlanFull, Status: ApplicationStatusSeatConfirmed, StartedAt: now, SubmittedAt: &now, PaymentConfirmedAt: &now, CreatedAt: now, UpdatedAt: now}
		if err := application.Validate(); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO academy.applications (id,cohort_id,course_id,applicant_user_id,payment_plan,status,started_at,submitted_at,payment_confirmed_at,created_at,updated_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,'full','seat_confirmed',$5,$5,$5,$5,$5)`, application.ID, cohort.ID, course.ID, user, now)
		if err != nil {
			return err
		}
		marker := BillingEventID(uuid.NewString())
		reservation := SeatReservation{ID: SeatReservationID(uuid.NewString()), ApplicationID: application.ID, CohortID: cohort.ID, CourseID: course.ID, UserID: user, Status: SeatReservationStatusConfirmed, ReservedAt: now, ExpiresAt: now.Add(time.Hour), ConfirmedAt: &now, BillingEventID: &marker, CreatedAt: now, UpdatedAt: now}
		if err := reservation.Validate(); err != nil {
			return err
		}
		if _, err = insertSeatReservationRow(ctx, tx, reservation); err != nil {
			return err
		}
		enrollment, err := NewEnrollment(EnrollmentID(uuid.NewString()), application, now)
		if err != nil {
			return err
		}
		if err = enrollment.Activate(now); err != nil {
			return err
		}
		result, err = insertEnrollmentRow(ctx, tx, enrollment)
		if err != nil {
			return err
		}
		return enqueueApplicationEnrollmentEvent(ctx, tx, applicationEnrollmentEvent{Type: "academy.qa.enrollment_fixture_created.v1", Subject: string(result.ID), OccurredAt: now, Payload: applicationEnrollmentEventPayload{Operation: "qa_enrollment_fixture_created", ActorID: &actor, ApplicationID: &application.ID, EnrollmentID: &result.ID, CohortID: &cohort.ID, CourseID: &course.ID, UserID: &user, Status: result.Status.String()}})
	})
	if err != nil {
		return Enrollment{}, mapApplicationEnrollmentWriteError("create development enrollment fixture", err)
	}
	return result, nil
}

func developmentFixtureCourseAllowed(cohort Cohort, course Course, at time.Time) bool {
	return strings.HasPrefix(cohort.Code, "qa-") && cohort.Status == CohortStatusActive && !at.Before(cohort.StartsAt) && at.Before(cohort.EndsAt) && course.CohortID == cohort.ID && course.Status == CourseStatusPublished
}
