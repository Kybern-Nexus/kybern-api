package academy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

// LegacyApplicationGraph deliberately cannot contain a seat or enrollment.
// Its coordinator owns signed routing, Identity resolution and the immutable
// journal plus identifier mappings in the same transaction.
type LegacyApplicationGraph struct {
	Application Application
	Profile     ApplicationProfile
}

func (LegacyApplicationGraph) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEGACY APPLICATION GRAPH]")
}

func (g LegacyApplicationGraph) Validate() error {
	a, p := g.Application, g.Profile
	if a.Validate() != nil || p.Validate() != nil || p.ApplicationID != a.ID ||
		(a.Status != ApplicationStatusDraft && a.Status != ApplicationStatusExpired) ||
		p.CreatedAt.Before(a.CreatedAt) || p.UpdatedAt.After(a.UpdatedAt) {
		return ErrLegacyEnrollmentGraph
	}
	if a.Status == ApplicationStatusExpired && (a.SubmittedAt.Before(a.StartedAt) || a.ExpiredAt.Before(*a.SubmittedAt)) {
		return ErrLegacyEnrollmentGraph
	}
	for _, at := range []time.Time{a.StartedAt, a.CreatedAt, a.UpdatedAt, p.CreatedAt, p.UpdatedAt} {
		if !legacyEnrollmentDate(at) {
			return ErrLegacyEnrollmentGraph
		}
	}
	for _, at := range []*time.Time{a.SubmittedAt, a.ExpiredAt} {
		if at != nil && !legacyEnrollmentDate(*at) {
			return ErrLegacyEnrollmentGraph
		}
	}
	return nil
}

// ImportLegacyApplication is insert-only. It performs no lifecycle events or
// timestamp refresh and never adopts an unrelated owner/course application.
func ImportLegacyApplication(ctx context.Context, tx database.Transaction, g LegacyApplicationGraph) error {
	if tx == nil || g.Validate() != nil {
		return ErrLegacyEnrollmentGraph
	}
	a := g.Application
	var route bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.courses WHERE id=$1::uuid AND cohort_id=$2::uuid)`, a.CourseID, a.CohortID).Scan(&route); err != nil {
		return legacyEnrollmentError(ctx, err)
	}
	if !route {
		return ErrLegacyEnrollmentConflict
	}
	_, err := tx.Exec(ctx, `INSERT INTO academy.applications(id,cohort_id,course_id,applicant_user_id,payment_plan,status,started_at,submitted_at,expired_at,created_at,updated_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7,$8,$9,$10,$11)`, a.ID, a.CohortID, a.CourseID, a.ApplicantUserID, a.PaymentPlan, a.Status, a.StartedAt, a.SubmittedAt, a.ExpiredAt, a.CreatedAt, a.UpdatedAt)
	if err != nil {
		return legacyEnrollmentError(ctx, err)
	}
	_, err = insertApplicationProfileRow(ctx, tx, g.Profile)
	return legacyEnrollmentError(ctx, err)
}

// InspectLegacyApplication compares original content. A live resume/retention
// change blocks replay; it is never reverted to the historical state.
func InspectLegacyApplication(ctx context.Context, tx database.Transaction, g LegacyApplicationGraph) (bool, error) {
	if tx == nil || g.Validate() != nil {
		return false, ErrLegacyEnrollmentGraph
	}
	a, err := scanApplication(tx.QueryRow(ctx, `SELECT `+applicationProjection+` FROM academy.applications WHERE id=$1::uuid`, g.Application.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, legacyEnrollmentError(ctx, err)
	}
	p, err := scanApplicationProfile(tx.QueryRow(ctx, `SELECT `+applicationProfileProjection+` FROM academy.application_profiles WHERE application_id=$1::uuid`, a.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, legacyEnrollmentError(ctx, err)
	}
	var paid bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.enrollments WHERE application_id=$1::uuid) OR EXISTS(SELECT 1 FROM academy.seat_reservations WHERE application_id=$1::uuid)`, a.ID).Scan(&paid); err != nil {
		return false, legacyEnrollmentError(ctx, err)
	}
	return !paid && legacyEnrollmentModelsEqual(a, g.Application) && legacyEnrollmentModelsEqual(p, g.Profile), nil
}
