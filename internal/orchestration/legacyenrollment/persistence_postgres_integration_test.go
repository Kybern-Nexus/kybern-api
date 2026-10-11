package legacyenrollment

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestLegacyEnrollmentPersistenceAgainstPostgreSQL(t *testing.T) {
	db := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := db.OpenPool(t)
	ctx := t.Context()
	cat := catalogueFixture(t)
	require(t, pool.WithinTransaction(ctx, func(tx database.Transaction) error { return academy.ImportLegacyCatalogue(ctx, tx, cat) }))
	principal, a, b := relationshipFixture(t, cat)
	importIdentity := func(p identity.LegacyPrincipal) {
		t.Helper()
		require(t, pool.WithinTransaction(ctx, func(tx database.Transaction) error { _, err := identity.ImportLegacyPrincipal(ctx, tx, p); return err }))
	}
	write := func(p identity.LegacyPrincipal, a academy.LegacyEnrollmentGraph, b billing.LegacyPaymentGraph) error {
		return pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			return InsertFullPayment(ctx, tx, p, a, b, time.Now().UTC().Truncate(time.Microsecond))
		})
	}
	counts := func() []int {
		t.Helper()
		var apps, profiles, enrollments, payments, tr, alloc, receipts, reservations, roles, events, proofs int
		require(t, pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM academy.applications),(SELECT count(*) FROM academy.application_profiles),(SELECT count(*) FROM academy.enrollments),(SELECT count(*) FROM billing.payments),(SELECT count(*) FROM billing.transactions),(SELECT count(*) FROM billing.allocations),(SELECT count(*) FROM billing.receipts),(SELECT count(*) FROM academy.seat_reservations),(SELECT count(*) FROM auth.role_assignments),(SELECT count(*) FROM shared.outbox_events),(SELECT count(*) FROM academy.legacy_enrollment_receipts)`).Scan(&apps, &profiles, &enrollments, &payments, &tr, &alloc, &receipts, &reservations, &roles, &events, &proofs))
		return []int{apps, profiles, enrollments, payments, tr, alloc, receipts, reservations, roles, events, proofs}
	}
	if err := write(principal, a, b); !errors.Is(err, ErrIdentityProvenance) {
		t.Fatal("unimported learner accepted", err)
	}
	importIdentity(principal)
	require(t, write(principal, a, b))
	inspect := func(a academy.LegacyEnrollmentGraph, b billing.LegacyPaymentGraph, want bool) {
		t.Helper()
		require(t, pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := billing.LockLegacyPayments(ctx, tx); err != nil {
				return err
			}
			if err := academy.LockLegacyEnrollments(ctx, tx); err != nil {
				return err
			}
			proof, err := Settlement(a, b)
			if err != nil {
				return err
			}
			ap, am, err := academy.InspectLegacyEnrollmentGraph(ctx, tx, a, proof)
			if err != nil {
				return err
			}
			bp, bm, err := billing.InspectLegacyPaymentGraph(ctx, tx, b)
			if err != nil {
				return err
			}
			if !ap || !bp || (am && bm) != want {
				t.Fatal("exact native graph mismatch", ap, am, bp, bm)
			}
			return nil
		}))
	}
	inspect(a, b, true)
	// Exact-content matches still cannot authorize adopting existing graphs.
	if err := write(principal, a, b); err == nil {
		t.Fatal("existing graph adopted")
	}
	want := counts()
	for i, n := range want {
		if (i < 7 || i == 10) && n != 1 || i >= 7 && i < 10 && n != 0 {
			t.Fatal("unexpected counts", want)
		}
	}
	// Immutable provenance is neither editable nor removable, even by no-op writes.
	for _, sql := range []string{
		`UPDATE academy.legacy_enrollment_receipts SET amount_minor=amount_minor`,
		`DELETE FROM academy.legacy_enrollment_receipts`,
		`UPDATE academy.applications SET payment_confirmed_at=payment_confirmed_at+interval '1 minute',updated_at=updated_at+interval '1 minute'`,
	} {
		if _, err := pool.Exec(ctx, sql); err == nil {
			t.Fatal("historical causation mutated", sql)
		}
	}
	// A live-style reservation cannot be attached to a historical import.
	if _, err := pool.Exec(ctx, `INSERT INTO academy.seat_reservations(application_id,cohort_id,course_id,user_id,status,reserved_at,expires_at,created_at,updated_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,'held',$5,$6,$5,$5)`, a.Application.ID, a.Application.CohortID, a.Application.CourseID, a.Application.ApplicantUserID, a.Application.CreatedAt, a.Application.CreatedAt.Add(time.Hour)); err == nil {
		t.Fatal("invented checkout reservation accepted")
	}
	// A downstream Academy conflict occurs AFTER Billing INSERTs: all roll back.
	p2, a2, b2 := relationshipFixture(t, cat)
	importIdentity(p2)
	a2.Profile.ID = a.Profile.ID
	if err := write(p2, a2, b2); !errors.Is(err, academy.ErrLegacyEnrollmentConflict) {
		t.Fatal("profile collision not classified", err)
	}
	if got := counts(); !equalCounts(want, got) {
		t.Fatal("Billing committed before Academy", got)
	}
	// Caller-owned mapping/journal failure also rolls back both domain graphs.
	p3, a3, b3 := relationshipFixture(t, cat)
	importIdentity(p3)
	abort := errors.New("caller journal failed")
	err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := InsertFullPayment(ctx, tx, p3, a3, b3, time.Now().UTC().Truncate(time.Microsecond)); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) || !equalCounts(want, counts()) {
		t.Fatal("journal rollback failed", err)
	}
	// An immutable-receipt failure happens last and rolls back both full graphs.
	_, err = pool.Exec(ctx, `CREATE FUNCTION academy.fail_test_receipt() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic receipt failure' USING ERRCODE='23514'; END $$; CREATE TRIGGER fail_test_receipt BEFORE INSERT ON academy.legacy_enrollment_receipts FOR EACH ROW EXECUTE FUNCTION academy.fail_test_receipt()`)
	require(t, err)
	if err := write(p3, a3, b3); !errors.Is(err, academy.ErrLegacyEnrollmentConflict) {
		t.Fatal("receipt failure not rolled back", err)
	}
	if !equalCounts(want, counts()) {
		t.Fatal("receipt failure left native rows")
	}
	_, err = pool.Exec(ctx, `DROP TRIGGER fail_test_receipt ON academy.legacy_enrollment_receipts; DROP FUNCTION academy.fail_test_receipt()`)
	require(t, err)
	// A syntactically valid but wrong learner proof is rejected at COMMIT.
	_, err = pool.Exec(ctx, `CREATE FUNCTION academy.fail_test_binding() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.payer_user_id=gen_random_uuid(); RETURN NEW; END $$; CREATE TRIGGER fail_test_binding BEFORE INSERT ON academy.legacy_enrollment_receipts FOR EACH ROW EXECUTE FUNCTION academy.fail_test_binding()`)
	require(t, err)
	err = write(p3, a3, b3)
	var pgerr *pgconn.PgError
	if !errors.As(err, &pgerr) || pgerr.ConstraintName != "legacy_enrollment_receipt_binding_check" {
		t.Fatal("wrong receipt binding accepted", err)
	}
	if !equalCounts(want, counts()) {
		t.Fatal("deferred binding failure left records")
	}
	_, err = pool.Exec(ctx, `DROP TRIGGER fail_test_binding ON academy.legacy_enrollment_receipts; DROP FUNCTION academy.fail_test_binding()`)
	require(t, err)
	// Live confirmed applications still require real reservations/event causation.
	err = pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		_, err := tx.Exec(ctx, `INSERT INTO academy.applications(id,cohort_id,course_id,applicant_user_id,payment_plan,status,started_at,submitted_at,payment_confirmed_at,created_at,updated_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,'full','seat_confirmed',$5,$6,$7,$5,$7)`, a3.Application.ID, a3.Application.CohortID, a3.Application.CourseID, a3.Application.ApplicantUserID, a3.Application.CreatedAt, a3.Application.SubmittedAt, a3.Application.PaymentConfirmedAt)
		return err
	})
	if !errors.As(err, &pgerr) || pgerr.ConstraintName != "applications_seat_reservation_check" {
		t.Fatal("unproven confirmed application accepted", err)
	}
	if !equalCounts(want, counts()) {
		t.Fatal("unproven application left rows")
	}
	// Capacity changes are respected, rather than bypassed for history.
	_, err = pool.Exec(ctx, `UPDATE academy.cohorts SET capacity=1 WHERE id=$1::uuid`, cat.Cohort.ID)
	require(t, err)
	if err := write(p3, a3, b3); !errors.Is(err, academy.ErrCohortCapacityReached) {
		t.Fatal("capacity bypassed", err)
	}
	if !equalCounts(want, counts()) {
		t.Fatal("capacity rejection left Billing rows")
	}
	_, err = pool.Exec(ctx, `UPDATE academy.cohorts SET capacity=40 WHERE id=$1::uuid`, cat.Cohort.ID)
	require(t, err)
	// Cross-domain racing attempts produce one winner and exact stable records.
	var wg sync.WaitGroup
	results := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); results <- write(p3, a3, b3) }()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if !errors.Is(err, billing.ErrLegacyPaymentConflict) {
			t.Fatal("unexpected race failure", err)
		}
	}
	if success != 1 {
		t.Fatal("race winners", success)
	}
	inspect(a3, b3, true)
	// Preserve subsequent live restrictions; inspection does not reset them.
	_, err = pool.Exec(ctx, `UPDATE academy.enrollments SET status='suspended',suspended_at=$2,suspension_reason='Reviewed live suspension',status_changed_at=$2,updated_at=$2 WHERE id=$1::uuid`, a3.Enrollment.ID, time.Now().UTC().Truncate(time.Microsecond))
	require(t, err)
	inspect(a3, b3, false)
	if err := write(p3, a3, b3); err == nil {
		t.Fatal("live suspension overwritten")
	}
	// Wrong catalogue destinations fail and cannot leave a Billing obligation.
	p4, a4, b4 := relationshipFixture(t, cat)
	importIdentity(p4)
	a4.Application.CourseID = academy.CourseID(uuid.NewString())
	a4.Enrollment.CourseID = a4.Application.CourseID
	before := counts()
	if err := write(p4, a4, b4); !errors.Is(err, academy.ErrLegacyEnrollmentConflict) {
		t.Fatal("missing destination accepted", err)
	}
	if !equalCounts(before, counts()) {
		t.Fatal("missing destination left rows")
	}
	if c := counts(); c[7] != 0 || c[8] != 0 || c[9] != 0 {
		t.Fatal("invented reservations, roles or events", c)
	}
	// Down migration fails closed rather than erase proof for existing learners.
	engine, err := migration.New(db.URL(), migrations.Files)
	require(t, err)
	t.Cleanup(func() { require(t, engine.Close()) })
	state, err := engine.Run(ctx, migration.Command{Direction: migration.DirectionVersion})
	require(t, err)
	if _, err = engine.Run(ctx, migration.Command{Direction: migration.DirectionDown, Steps: int(state.Version) - 40}); err == nil {
		t.Fatal("populated provenance rolled back destructively")
	}
	if !equalCounts(before, counts()) {
		t.Fatal("failed provenance rollback changed records")
	}
}

func equalCounts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
