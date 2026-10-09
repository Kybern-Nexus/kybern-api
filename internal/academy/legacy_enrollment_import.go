package academy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var ErrLegacyEnrollmentGraph = errors.New("invalid legacy academy enrollment graph")
var ErrLegacyEnrollmentConflict = errors.New("legacy academy target conflicts with reviewed graph")
var ErrLegacyEnrollmentStore = errors.New("legacy academy persistence unavailable")

// LegacyEnrollmentGraph is an explicitly materialized historical relationship.
// The caller owns original evidence, financial proof, Identity eligibility,
// stable mappings and immutable provenance in the same transaction.
type LegacyEnrollmentGraph struct {
	Application Application
	Profile     ApplicationProfile
	Enrollment  Enrollment
}

// LegacyEnrollmentSettlement is a Billing-domain assertion from the atomic
// coordinator, not a payment event or operator approval. InitialDigest pins the
// original two-domain graph; signed evidence and replay authority remain the
// import coordinator's responsibility. Academy never queries Billing tables.
type LegacyEnrollmentSettlement struct {
	PaymentID     string
	PayerUserID   UserID
	AmountMinor   int64
	Currency      string
	PaidAt        time.Time
	InitialDigest [32]byte
}

func (LegacyEnrollmentSettlement) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEGACY ENROLLMENT SETTLEMENT]")
}

func (p LegacyEnrollmentSettlement) Validate(g LegacyEnrollmentGraph) error {
	if g.Validate() != nil || validateUserID("payment_id", UserID(p.PaymentID)) != nil ||
		p.PayerUserID != g.Application.ApplicantUserID || p.AmountMinor <= 0 || p.Currency != "NGN" ||
		!p.PaidAt.Equal(*g.Application.PaymentConfirmedAt) || p.InitialDigest == [32]byte{} {
		return ErrLegacyEnrollmentGraph
	}
	return nil
}

func (LegacyEnrollmentGraph) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEGACY ACADEMY ENROLLMENT GRAPH]")
}

func (g LegacyEnrollmentGraph) Validate() error {
	return g.validateRelationship(PaymentPlanFull, false)
}

func (g LegacyEnrollmentGraph) validateRelationship(plan PaymentPlan, allowLock bool) error {
	a, p, e := g.Application, g.Profile, g.Enrollment
	if a.Validate() != nil || p.Validate() != nil || e.Validate() != nil ||
		a.Status != ApplicationStatusSeatConfirmed || a.PaymentPlan != plan || !allowLock && e.PaymentLockID != nil ||
		p.ApplicationID != a.ID || e.ApplicationID != a.ID || e.UserID != a.ApplicantUserID ||
		e.CourseID != a.CourseID || e.CohortID != a.CohortID ||
		a.SubmittedAt.Before(a.StartedAt) || a.PaymentConfirmedAt.Before(*a.SubmittedAt) ||
		p.CreatedAt.Before(a.CreatedAt) || e.CreatedAt.Before(a.UpdatedAt) ||
		e.ActivatedAt != nil && e.ActivatedAt.Before(*a.PaymentConfirmedAt) {
		return ErrLegacyEnrollmentGraph
	}
	for _, at := range []time.Time{a.StartedAt, a.CreatedAt, a.UpdatedAt, p.CreatedAt, p.UpdatedAt, e.CreatedAt, e.UpdatedAt, e.StatusChangedAt} {
		if !legacyEnrollmentDate(at) {
			return ErrLegacyEnrollmentGraph
		}
	}
	for _, at := range []*time.Time{a.SubmittedAt, a.PaymentConfirmedAt, e.ActivatedAt, e.SuspendedAt, e.CompletedAt, e.CancelledAt, e.DisqualifiedAt} {
		if at != nil && !legacyEnrollmentDate(*at) {
			return ErrLegacyEnrollmentGraph
		}
	}
	return nil
}

func legacyEnrollmentDate(at time.Time) bool {
	return !at.IsZero() && at.Nanosecond()%1000 == 0 && at.UTC().Year() >= 1 && at.UTC().Year() <= 9999
}

func legacyEnrollmentError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.Code == "23505" || pg.Code == "23514" || pg.Code == "23503") {
		return ErrLegacyEnrollmentConflict
	}
	return ErrLegacyEnrollmentStore
}

// LockLegacyEnrollments bounds locks and excludes application/capacity writers.
// Cross-domain callers lock Billing first, then Academy; they own COMMIT.
func LockLegacyEnrollments(ctx context.Context, tx database.Transaction) error {
	if tx == nil {
		return ErrLegacyEnrollmentGraph
	}
	_, err := tx.Exec(ctx, `SET LOCAL lock_timeout='5s'; LOCK TABLE academy.cohorts,academy.courses,academy.applications,academy.application_profiles,academy.enrollments,academy.seat_reservations,academy.legacy_enrollment_receipts IN SHARE ROW EXCLUSIVE MODE`)
	return legacyEnrollmentError(ctx, err)
}

// ImportLegacyEnrollment inserts only. It does not invent a historical checkout
// reservation/event, grant a student role or send onboarding/learning events.
// at is the current bounded caller evaluation time, NOT a backdated capacity check.
func ImportLegacyEnrollment(ctx context.Context, tx database.Transaction, g LegacyEnrollmentGraph, proof LegacyEnrollmentSettlement, at time.Time) error {
	if tx == nil || proof.Validate(g) != nil || !legacyEnrollmentDate(at) || at.Before(g.Enrollment.UpdatedAt) || at.Before(g.Profile.UpdatedAt) {
		return ErrLegacyEnrollmentGraph
	}
	if err := insertLegacyEnrollmentRows(ctx, tx, g, at); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO academy.legacy_enrollment_receipts(application_id,enrollment_id,payment_id,payer_user_id,amount_minor,currency,paid_at,initial_digest) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7,$8)`, g.Application.ID, g.Enrollment.ID, proof.PaymentID, proof.PayerUserID, proof.AmountMinor, proof.Currency, proof.PaidAt, proof.InitialDigest[:])
	return legacyEnrollmentError(ctx, err)
}

func insertLegacyEnrollmentRows(ctx context.Context, tx database.Transaction, g LegacyEnrollmentGraph, at time.Time) error {
	a := g.Application
	var capacity, occupied int
	if err := tx.QueryRow(ctx, `SELECT h.capacity,(SELECT count(*) FROM academy.enrollments WHERE cohort_id=h.id AND status<>'cancelled')+(SELECT count(*) FROM academy.seat_reservations WHERE cohort_id=h.id AND status='held' AND expires_at>$3) FROM academy.cohorts h JOIN academy.courses c ON c.cohort_id=h.id WHERE h.id=$1::uuid AND c.id=$2::uuid FOR UPDATE OF h`, a.CohortID, a.CourseID, at).Scan(&capacity, &occupied); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLegacyEnrollmentConflict
		}
		return legacyEnrollmentError(ctx, err)
	}
	if g.Enrollment.Status != EnrollmentStatusCancelled && occupied >= capacity {
		return ErrCohortCapacityReached
	}
	_, err := tx.Exec(ctx, `INSERT INTO academy.applications(id,cohort_id,course_id,applicant_user_id,payment_plan,status,started_at,submitted_at,abandoned_at,payment_confirmed_at,expired_at,withdrawn_at,created_at,updated_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, a.ID, a.CohortID, a.CourseID, a.ApplicantUserID, a.PaymentPlan, a.Status, a.StartedAt, a.SubmittedAt, a.AbandonedAt, a.PaymentConfirmedAt, a.ExpiredAt, a.WithdrawnAt, a.CreatedAt, a.UpdatedAt)
	if err != nil {
		return legacyEnrollmentError(ctx, err)
	}
	if _, err = insertApplicationProfileRow(ctx, tx, g.Profile); err != nil {
		return legacyEnrollmentError(ctx, err)
	}
	_, err = insertEnrollmentRow(ctx, tx, g.Enrollment)
	if err != nil {
		return legacyEnrollmentError(ctx, err)
	}
	return nil
}

// InspectLegacyEnrollmentGraph compares original content, not replay authority.
// Missing/changed rows or an added live reservation fail exact comparison.
func InspectLegacyEnrollmentGraph(ctx context.Context, tx database.Transaction, g LegacyEnrollmentGraph, proof LegacyEnrollmentSettlement) (present, matches bool, err error) {
	if tx == nil || proof.Validate(g) != nil {
		return false, false, ErrLegacyEnrollmentGraph
	}
	a, err := scanApplication(tx.QueryRow(ctx, `SELECT `+applicationProjection+` FROM academy.applications WHERE id=$1::uuid OR (applicant_user_id=$2::uuid AND course_id=$3::uuid) ORDER BY id LIMIT 1`, g.Application.ID, g.Application.ApplicantUserID, g.Application.CourseID))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, legacyEnrollmentError(ctx, err)
	}
	if !legacyEnrollmentModelsEqual(a, g.Application) {
		return true, false, nil
	}
	p, err := scanApplicationProfile(tx.QueryRow(ctx, `SELECT `+applicationProfileProjection+` FROM academy.application_profiles WHERE application_id=$1::uuid`, a.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return true, false, nil
	}
	if err != nil {
		return true, false, legacyEnrollmentError(ctx, err)
	}
	e, err := scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentProjection+` FROM academy.enrollments WHERE application_id=$1::uuid`, a.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return true, false, nil
	}
	if err != nil {
		return true, false, legacyEnrollmentError(ctx, err)
	}
	var reservation bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.seat_reservations WHERE application_id=$1::uuid)`, a.ID).Scan(&reservation); err != nil {
		return true, false, legacyEnrollmentError(ctx, err)
	}
	var receiptMatches bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.legacy_enrollment_receipts WHERE application_id=$1::uuid AND enrollment_id=$2::uuid AND payment_id=$3::uuid AND payer_user_id=$4::uuid AND amount_minor=$5 AND currency=$6 AND paid_at=$7 AND initial_digest=$8)`, a.ID, g.Enrollment.ID, proof.PaymentID, proof.PayerUserID, proof.AmountMinor, proof.Currency, proof.PaidAt, proof.InitialDigest[:]).Scan(&receiptMatches); err != nil {
		return true, false, legacyEnrollmentError(ctx, err)
	}
	return true, receiptMatches && !reservation && legacyEnrollmentModelsEqual(p, g.Profile) && legacyEnrollmentModelsEqual(e, g.Enrollment), nil
}

func legacyEnrollmentModelsEqual(a, b any) bool {
	ptr := func(at *time.Time) *time.Time {
		if at == nil {
			return nil
		}
		v := at.UTC()
		return &v
	}
	normalize := func(v any) any {
		switch x := v.(type) {
		case Application:
			x.StartedAt = x.StartedAt.UTC()
			x.CreatedAt = x.CreatedAt.UTC()
			x.UpdatedAt = x.UpdatedAt.UTC()
			x.SubmittedAt = ptr(x.SubmittedAt)
			x.PaymentConfirmedAt = ptr(x.PaymentConfirmedAt)
			x.AbandonedAt = ptr(x.AbandonedAt)
			x.ExpiredAt = ptr(x.ExpiredAt)
			x.WithdrawnAt = ptr(x.WithdrawnAt)
			return x
		case ApplicationProfile:
			x.CreatedAt = x.CreatedAt.UTC()
			x.UpdatedAt = x.UpdatedAt.UTC()
			return x
		case Enrollment:
			x.CreatedAt = x.CreatedAt.UTC()
			x.UpdatedAt = x.UpdatedAt.UTC()
			x.StatusChangedAt = x.StatusChangedAt.UTC()
			x.ActivatedAt = ptr(x.ActivatedAt)
			x.SuspendedAt = ptr(x.SuspendedAt)
			x.CompletedAt = ptr(x.CompletedAt)
			x.CancelledAt = ptr(x.CancelledAt)
			x.DisqualifiedAt = ptr(x.DisqualifiedAt)
			return x
		default:
			return nil
		}
	}
	x, y := normalize(a), normalize(b)
	return x != nil && y != nil && reflect.DeepEqual(x, y)
}
