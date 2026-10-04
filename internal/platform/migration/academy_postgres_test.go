package migration_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	testAcademyCohortID            = "10000000-0000-4000-8000-000000000001"
	testAcademyCourseID            = "20000000-0000-4000-8000-000000000002"
	testAcademyLeadAssignmentID    = "30000000-0000-4000-8000-000000000003"
	testAcademyInstructorID        = "40000000-0000-4000-8000-000000000004"
	testAcademyAdminID             = "50000000-0000-4000-8000-000000000005"
	testAcademyCurriculumID        = "60000000-0000-4000-8000-000000000006"
	testAcademyChangeReviewID      = "70000000-0000-4000-8000-000000000007"
	testAcademyApprovalReviewID    = "80000000-0000-4000-8000-000000000008"
	testAcademyApplicationID       = "90000000-0000-4000-8000-000000000009"
	testAcademyApplicantID         = "a0000000-0000-4000-8000-00000000000a"
	testAcademyEnrollmentID        = "b0000000-0000-4000-8000-00000000000b"
	testAcademyOtherCourseID       = "c0000000-0000-4000-8000-00000000000c"
	testAcademyOtherAssignmentID   = "d0000000-0000-4000-8000-00000000000d"
	testAcademyOtherCurriculumID   = "e0000000-0000-4000-8000-00000000000e"
	testAcademyOtherApplicationID  = "f0000000-0000-4000-8000-00000000000f"
	testAcademyReplacementLeadID   = "11000000-0000-4000-8000-000000000011"
	testAcademyOtherInstructorID   = "12000000-0000-4000-8000-000000000012"
	testAcademyDraftSourceID       = "13000000-0000-4000-8000-000000000013"
	testAcademyInvalidCloneID      = "14000000-0000-4000-8000-000000000014"
	testAcademyMismatchApplicantID = "15000000-0000-4000-8000-000000000015"
	testAcademyDraftApplicationID  = "16000000-0000-4000-8000-000000000016"
	testAcademyDraftApplicantID    = "17000000-0000-4000-8000-000000000017"
	testAcademyCurriculumWeekID    = "18000000-0000-4000-8000-000000000018"
	testAcademyCloneWeekID         = "19000000-0000-4000-8000-000000000019"
)

var academyTables = []string{
	"alumni_profiles",
	"application_profiles",
	"applications",
	"assignment_grades",
	"assignment_submission_files",
	"assignment_submission_revisions",
	"assignment_submissions",
	"assignments",
	"attendance_records",
	"break_it_labs",
	"capstone_reviews",
	"capstone_revisions",
	"capstones",
	"class_session_recordings",
	"class_session_reschedules",
	"class_sessions",
	"cohorts",
	"course_instructor_assignments",
	"courses",
	"curriculum_materials",
	"curriculum_reviews",
	"curriculum_versions",
	"curriculum_weeks",
	"disciplinary_actions",
	"discussion_media",
	"discussion_mentions",
	"discussion_reactions",
	"discussion_replies",
	"discussion_reply_endorsements",
	"discussion_reply_revisions",
	"discussion_thread_revisions",
	"discussion_threads",
	"enrollment_payment_locks",
	"enrollments",
	"graduations",
	"lab_submission_reviews",
	"lab_submission_revisions",
	"lab_submissions",
	"lab_winners",
	"notification_preferences",
	"notifications",
	"seat_reservations",
}

func assertAcademyStorage(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	rows, err := database.Query(ctx, `
		SELECT table_name
		FROM information_schema.tables
		WHERE table_schema = 'academy'
		  AND table_type = 'BASE TABLE'
		ORDER BY table_name`)
	if err != nil {
		t.Fatalf("query Academy tables: %v", err)
	}
	gotTables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect Academy tables: %v", err)
	}
	wantTables := slices.Clone(academyTables)
	var version int
	if err := database.QueryRow(ctx, `SELECT version FROM public.schema_migrations`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version >= 39 {
		wantTables = append(wantTables, "migration_approvals")
	}
	if version >= 41 {
		wantTables = append(wantTables, "legacy_enrollment_receipts")
	}
	if version >= 43 {
		wantTables = append(wantTables, "legacy_installment_enrollment_receipts")
	}
	slices.Sort(wantTables)
	if !slices.Equal(gotTables, wantTables) {
		t.Errorf("Academy tables = %v, want %v", gotTables, wantTables)
	}
	assertAcademyColumnShapes(t, ctx, database)
	assertAcademyIndexes(t, ctx, database)
	assertAcademyReportingViews(t, ctx, database, true)
	assertAcademyDeferredIntegrity(t, ctx, database)
	assertAcademyDoesNotReferenceAuth(t, ctx, database)
}

func assertAcademyConstraints(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	assertAcademyValidLifecycle(t, ctx, database)
	assertAcademyCohortConstraints(t, ctx, database)
	assertAcademyLeadConstraints(t, ctx, database)
	assertAcademyCurriculumConstraints(t, ctx, database)
	assertAcademyApplicationConstraints(t, ctx, database)
	assertAcademyEnrollmentConstraints(t, ctx, database)
}

type academyColumnShape struct {
	TableName  string
	ColumnName string
	DataType   string
	Nullable   string
}

func assertAcademyColumnShapes(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	want := []academyColumnShape{
		{TableName: "application_profiles", ColumnName: "has_laptop", DataType: "boolean", Nullable: "YES"},
		{TableName: "application_profiles", ColumnName: "learning_goal", DataType: "text", Nullable: "NO"},
		{TableName: "applications", ColumnName: "abandoned_at", DataType: "timestamp with time zone", Nullable: "YES"},
		{TableName: "applications", ColumnName: "course_id", DataType: "uuid", Nullable: "NO"},
		{TableName: "applications", ColumnName: "payment_confirmed_at", DataType: "timestamp with time zone", Nullable: "YES"},
		{TableName: "applications", ColumnName: "started_at", DataType: "timestamp with time zone", Nullable: "NO"},
		{TableName: "applications", ColumnName: "submitted_at", DataType: "timestamp with time zone", Nullable: "YES"},
		{TableName: "attendance_records", ColumnName: "enrollment_id", DataType: "uuid", Nullable: "NO"},
		{TableName: "attendance_records", ColumnName: "first_joined_at", DataType: "timestamp with time zone", Nullable: "NO"},
		{TableName: "attendance_records", ColumnName: "last_joined_at", DataType: "timestamp with time zone", Nullable: "NO"},
		{TableName: "course_instructor_assignments", ColumnName: "instructor_user_id", DataType: "uuid", Nullable: "NO"},
		{TableName: "courses", ColumnName: "cohort_id", DataType: "uuid", Nullable: "NO"},
		{TableName: "courses", ColumnName: "lead_instructor_assignment_id", DataType: "uuid", Nullable: "NO"},
		{TableName: "courses", ColumnName: "published_curriculum_version_id", DataType: "uuid", Nullable: "YES"},
		{TableName: "curriculum_reviews", ColumnName: "feedback", DataType: "text", Nullable: "NO"},
		{TableName: "curriculum_versions", ColumnName: "source_version_id", DataType: "uuid", Nullable: "YES"},
		{TableName: "enrollments", ColumnName: "course_id", DataType: "uuid", Nullable: "NO"},
		{TableName: "seat_reservations", ColumnName: "billing_event_id", DataType: "uuid", Nullable: "YES"},
	}
	rows, err := database.Query(ctx, `
		SELECT table_name, column_name, data_type, is_nullable
		FROM information_schema.columns
		WHERE table_schema = 'academy'
		  AND (table_name, column_name) IN (
		      ('application_profiles', 'has_laptop'),
		      ('application_profiles', 'learning_goal'),
		      ('applications', 'abandoned_at'),
		      ('applications', 'course_id'),
		      ('applications', 'payment_confirmed_at'),
		      ('applications', 'started_at'),
		      ('applications', 'submitted_at'),
		      ('attendance_records', 'enrollment_id'),
		      ('attendance_records', 'first_joined_at'),
		      ('attendance_records', 'last_joined_at'),
		      ('course_instructor_assignments', 'instructor_user_id'),
		      ('courses', 'cohort_id'),
		      ('courses', 'lead_instructor_assignment_id'),
		      ('courses', 'published_curriculum_version_id'),
		      ('curriculum_reviews', 'feedback'),
		      ('curriculum_versions', 'source_version_id'),
		      ('enrollments', 'course_id'),
		      ('seat_reservations', 'billing_event_id')
		  )
		ORDER BY table_name, column_name`)
	if err != nil {
		t.Fatalf("query Academy column shapes: %v", err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[academyColumnShape])
	if err != nil {
		t.Fatalf("collect Academy column shapes: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("Academy column shapes = %v, want %v", got, want)
	}
}

func assertAcademyIndexes(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	want := []string{
		"idx_applications_abandoned_retention",
		"idx_applications_applicant",
		"idx_applications_cohort_status",
		"idx_applications_course_status",
		"idx_applications_inactive_drafts",
		"idx_assignment_submissions_course_status",
		"idx_attendance_records_course_user_joined",
		"idx_attendance_records_enrollment_session",
		"idx_capstones_course_status",
		"idx_cohorts_status_schedule",
		"idx_course_instructors_course_history",
		"idx_course_instructors_instructor_active",
		"idx_courses_cohort_status",
		"idx_curriculum_materials_week",
		"idx_curriculum_reviews_version_decided",
		"idx_curriculum_versions_course_status",
		"idx_curriculum_versions_source",
		"idx_curriculum_weeks_version",
		"idx_disciplinary_actions_course_status",
		"idx_enrollments_cohort_status",
		"idx_enrollments_course_user_status",
		"idx_graduations_course_approved",
		"idx_lab_submissions_course_status",
		"idx_seat_reservations_active_application",
		"idx_seat_reservations_billing_event",
		"idx_seat_reservations_cohort_availability",
		"uq_course_instructors_active_lead",
	}
	rows, err := database.Query(ctx, `
		SELECT indexname
		FROM pg_indexes
		WHERE schemaname = 'academy'
		  AND indexname = ANY($1)
		ORDER BY indexname`, want)
	if err != nil {
		t.Fatalf("query Academy indexes: %v", err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect Academy indexes: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("Academy indexes = %v, want %v", got, want)
	}
}

func assertAcademyReportingViews(t *testing.T, ctx context.Context, database *pgx.Conn, exists bool) {
	t.Helper()
	views := []string{"course_administration_reports_v1", "enrollment_administration_reports_v1"}
	rows, err := database.Query(ctx, `
		SELECT table_name
		FROM information_schema.views
		WHERE table_schema='academy' AND table_name = ANY($1)
		ORDER BY table_name`, views)
	if err != nil {
		t.Fatalf("query Academy reporting views: %v", err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect Academy reporting views: %v", err)
	}
	wantViews := views
	wantPermission := 1
	if !exists {
		wantViews = nil
		wantPermission = 0
	}
	if !slices.Equal(got, wantViews) {
		t.Errorf("Academy reporting views = %v, want %v", got, wantViews)
	}
	var permission int
	if err := database.QueryRow(ctx, `SELECT COUNT(*) FROM auth.permissions WHERE permission_key='academy.reporting.read'`).Scan(&permission); err != nil || permission != wantPermission {
		t.Errorf("Academy reporting permission count = %d, want %d, error = %v", permission, wantPermission, err)
	}
}

func assertAcademyDeferredIntegrity(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	wantConstraints := []string{
		"courses_lead_instructor_assignment_fk",
		"courses_published_curriculum_fk",
		"curriculum_versions_latest_review_fk",
		"curriculum_versions_source_fk",
	}
	rows, err := database.Query(ctx, `
		SELECT conname
		FROM pg_constraint
		WHERE connamespace = 'academy'::regnamespace
		  AND conname = ANY($1)
		  AND condeferrable
		  AND condeferred
		ORDER BY conname`, wantConstraints)
	if err != nil {
		t.Fatalf("query deferred Academy constraints: %v", err)
	}
	gotConstraints, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect deferred Academy constraints: %v", err)
	}
	if !slices.Equal(gotConstraints, wantConstraints) {
		t.Errorf("deferred Academy constraints = %v, want %v", gotConstraints, wantConstraints)
	}

	wantTriggers := []string{
		"applications_confirmed_enrollment_check",
		"applications_seat_reservation_check",
		"course_assignments_active_lead_check",
		"courses_active_lead_check",
		"courses_curriculum_integrity_check",
		"curriculum_reviews_integrity_check",
		"curriculum_versions_integrity_check",
		"enrollments_confirmed_application_check",
		"seat_reservations_application_check",
	}
	rows, err = database.Query(ctx, `
		SELECT trigger.tgname
		FROM pg_trigger AS trigger
		JOIN pg_class AS relation ON relation.oid = trigger.tgrelid
		JOIN pg_namespace AS namespace ON namespace.oid = relation.relnamespace
		WHERE namespace.nspname = 'academy'
		  AND trigger.tgname = ANY($1)
		  AND trigger.tgdeferrable
		  AND trigger.tginitdeferred
		ORDER BY trigger.tgname`, wantTriggers)
	if err != nil {
		t.Fatalf("query deferred Academy triggers: %v", err)
	}
	gotTriggers, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect deferred Academy triggers: %v", err)
	}
	if !slices.Equal(gotTriggers, wantTriggers) {
		t.Errorf("deferred Academy triggers = %v, want %v", gotTriggers, wantTriggers)
	}
}

func assertAcademyDoesNotReferenceAuth(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	var authForeignKeys int
	if err := database.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM pg_constraint AS fk_constraint
		JOIN pg_class AS source ON source.oid = fk_constraint.conrelid
		JOIN pg_namespace AS source_namespace ON source_namespace.oid = source.relnamespace
		JOIN pg_class AS target ON target.oid = fk_constraint.confrelid
		JOIN pg_namespace AS target_namespace ON target_namespace.oid = target.relnamespace
		WHERE fk_constraint.contype = 'f'
		  AND source_namespace.nspname = 'academy'
		  AND target_namespace.nspname = 'auth'`,
	).Scan(&authForeignKeys); err != nil {
		t.Fatalf("count Academy-to-Identity foreign keys: %v", err)
	}
	if authForeignKeys != 0 {
		t.Errorf("Academy-to-Identity foreign key count = %d, want 0", authForeignKeys)
	}
}

func assertAcademyValidLifecycle(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	base := academyTestTime()
	_, err := database.Exec(ctx, `
		INSERT INTO academy.cohorts (
		    id, code, name, description, capacity,
		    applications_open_at, applications_close_at,
		    starts_at, ends_at, status_changed_at, created_at, updated_at
		) VALUES (
		    $1::uuid, 'cohort-2', 'Cohort 2', 'Second Kybern intake.', 200,
		    $2, $3, $4, $5, $6, $6, $6
		)`,
		testAcademyCohortID,
		base.Add(time.Hour),
		base.Add(48*time.Hour),
		base.Add(72*time.Hour),
		base.Add(12*7*24*time.Hour),
		base,
	)
	if err != nil {
		t.Fatalf("insert valid Academy cohort: %v", err)
	}

	requireAcademyTransaction(t, ctx, database, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO academy.courses (
			    id, cohort_id, lead_instructor_assignment_id,
			    code, name, description, status_changed_at, created_at, updated_at
			) VALUES (
			    $1::uuid, $2::uuid, $3::uuid,
			    'devops', 'DevOps', 'DevOps engineering course.', $4, $4, $4
			)`,
			testAcademyCourseID,
			testAcademyCohortID,
			testAcademyLeadAssignmentID,
			base,
		); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO academy.course_instructor_assignments (
			    id, course_id, instructor_user_id, role,
			    assigned_by_user_id, assigned_at
			) VALUES ($1::uuid, $2::uuid, $3::uuid, 'lead', $4::uuid, $5)`,
			testAcademyLeadAssignmentID,
			testAcademyCourseID,
			testAcademyInstructorID,
			testAcademyAdminID,
			base,
		)
		return err
	})

	_, err = database.Exec(ctx, `
		INSERT INTO academy.curriculum_versions (
		    id, course_id, version_number, created_by_user_id,
		    status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, 1, $3::uuid, $4, $4, $4)`,
		testAcademyCurriculumID,
		testAcademyCourseID,
		testAcademyInstructorID,
		base.Add(time.Minute),
	)
	if err != nil {
		t.Fatalf("insert curriculum draft: %v", err)
	}
	_, err = database.Exec(ctx, `
		INSERT INTO academy.curriculum_weeks (
		    id, curriculum_version_id, position, title, summary, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, 1, 'Foundations', 'Core concepts.', $3, $3)`,
		testAcademyCurriculumWeekID, testAcademyCurriculumID, base.Add(time.Minute),
	)
	if err != nil {
		t.Fatalf("insert curriculum week: %v", err)
	}

	submittedAt := base.Add(2 * time.Minute)
	_, err = database.Exec(ctx, `
		UPDATE academy.curriculum_versions
		SET status = 'in_review', status_changed_at = $2,
		    submitted_at = $2, updated_at = $2
		WHERE id = $1::uuid`, testAcademyCurriculumID, submittedAt)
	if err != nil {
		t.Fatalf("submit curriculum: %v", err)
	}

	changeRequestedAt := base.Add(3 * time.Minute)
	requireAcademyTransaction(t, ctx, database, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO academy.curriculum_reviews (
			    id, curriculum_version_id, decision,
			    reviewer_user_id, feedback, decided_at
			) VALUES (
			    $1::uuid, $2::uuid, 'changes_requested',
			    $3::uuid, 'Add incident response assessment.', $4
			)`,
			testAcademyChangeReviewID,
			testAcademyCurriculumID,
			testAcademyAdminID,
			changeRequestedAt,
		); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE academy.curriculum_versions
			SET status = 'changes_requested', status_changed_at = $2,
			    latest_review_id = $3::uuid, updated_at = $2
			WHERE id = $1::uuid`,
			testAcademyCurriculumID,
			changeRequestedAt,
			testAcademyChangeReviewID,
		)
		return err
	})

	resubmittedAt := base.Add(4 * time.Minute)
	_, err = database.Exec(ctx, `
		UPDATE academy.curriculum_versions
		SET status = 'in_review', status_changed_at = $2,
		    submitted_at = $2, updated_at = $2
		WHERE id = $1::uuid`, testAcademyCurriculumID, resubmittedAt)
	if err != nil {
		t.Fatalf("resubmit curriculum: %v", err)
	}

	approvedAt := base.Add(5 * time.Minute)
	requireAcademyTransaction(t, ctx, database, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO academy.curriculum_reviews (
			    id, curriculum_version_id, decision,
			    reviewer_user_id, feedback, decided_at
			) VALUES ($1::uuid, $2::uuid, 'approved', $3::uuid, '', $4)`,
			testAcademyApprovalReviewID,
			testAcademyCurriculumID,
			testAcademyAdminID,
			approvedAt,
		); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE academy.curriculum_versions
			SET status = 'approved', status_changed_at = $2,
			    latest_review_id = $3::uuid, approved_at = $2, updated_at = $2
			WHERE id = $1::uuid`,
			testAcademyCurriculumID,
			approvedAt,
			testAcademyApprovalReviewID,
		)
		return err
	})

	publishedAt := base.Add(6 * time.Minute)
	_, err = database.Exec(ctx, `
		UPDATE academy.courses
		SET status = 'published', status_changed_at = $2,
		    published_curriculum_version_id = $3::uuid,
		    published_at = $2, updated_at = $2
		WHERE id = $1::uuid`,
		testAcademyCourseID,
		publishedAt,
		testAcademyCurriculumID,
	)
	if err != nil {
		t.Fatalf("publish course: %v", err)
	}

	_, err = database.Exec(ctx, `
		UPDATE academy.cohorts
		SET status = 'accepting_applications', status_changed_at = $2, updated_at = $2
		WHERE id = $1::uuid`, testAcademyCohortID, base.Add(7*time.Minute))
	if err != nil {
		t.Fatalf("open cohort applications: %v", err)
	}

	applicationAt := base.Add(time.Hour)
	err = runAcademyTransaction(ctx, database, func(tx pgx.Tx) error {
		if _, insertErr := tx.Exec(ctx, `
			INSERT INTO academy.applications (
			    id, cohort_id, course_id, applicant_user_id,
			    status, started_at, submitted_at, created_at, updated_at
			) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, 'payment_pending', $5, $5, $5, $5)`,
			testAcademyApplicationID, testAcademyCohortID, testAcademyCourseID,
			testAcademyApplicantID, applicationAt); insertErr != nil {
			return insertErr
		}
		if _, insertErr := tx.Exec(ctx, `
			INSERT INTO academy.application_profiles (
			    application_id, first_name, last_name, phone, current_role_name,
			    learning_goal, experience_level, has_laptop, created_at, updated_at
			) VALUES ($1::uuid, 'Ada', 'Okafor', '+2348000000000', 'Engineer',
			          'Build production cloud systems.', 'beginner', TRUE, $2, $2)`,
			testAcademyApplicationID, applicationAt); insertErr != nil {
			return insertErr
		}
		_, insertErr := tx.Exec(ctx, `
			INSERT INTO academy.seat_reservations (
			    application_id, cohort_id, course_id, user_id, reserved_at,
			    expires_at, created_at, updated_at
			) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6, $5, $5)`,
			testAcademyApplicationID, testAcademyCohortID, testAcademyCourseID,
			testAcademyApplicantID, applicationAt, applicationAt.Add(30*time.Minute))
		return insertErr
	})
	if err != nil {
		t.Fatalf("insert course application transaction: %v", err)
	}

	acceptedAt := applicationAt.Add(time.Minute)
	err = runAcademyTransaction(ctx, database, func(tx pgx.Tx) error {
		if _, updateErr := tx.Exec(ctx, `
			UPDATE academy.applications
			SET status = 'seat_confirmed', payment_confirmed_at = $2, updated_at = $2
			WHERE id = $1::uuid`, testAcademyApplicationID, acceptedAt); updateErr != nil {
			return updateErr
		}
		_, updateErr := tx.Exec(ctx, `
			UPDATE academy.seat_reservations
			SET status = 'confirmed', confirmed_at = $2,
			    billing_event_id = $3::uuid, updated_at = $2
			WHERE application_id = $1::uuid`, testAcademyApplicationID, acceptedAt, testAcademyAdminID)
		return updateErr
	})
	if err != nil {
		t.Fatalf("confirm course application seat: %v", err)
	}

	enrolledAt := applicationAt.Add(2 * time.Minute)
	_, err = database.Exec(ctx, `
		INSERT INTO academy.enrollments (
		    id, application_id, cohort_id, course_id, user_id,
		    status_changed_at, created_at, updated_at
		) VALUES (
		    $1::uuid, $2::uuid, $3::uuid, $4::uuid, $5::uuid,
		    $6, $6, $6
		)`,
		testAcademyEnrollmentID,
		testAcademyApplicationID,
		testAcademyCohortID,
		testAcademyCourseID,
		testAcademyApplicantID,
		enrolledAt,
	)
	if err != nil {
		t.Fatalf("insert pending enrollment: %v", err)
	}

	activatedAt := applicationAt.Add(3 * time.Minute)
	_, err = database.Exec(ctx, `
		UPDATE academy.enrollments
		SET status = 'active', status_changed_at = $2,
		    activated_at = $2, updated_at = $2
		WHERE id = $1::uuid`, testAcademyEnrollmentID, activatedAt)
	if err != nil {
		t.Fatalf("activate enrollment: %v", err)
	}

	var (
		courseStatus      string
		curriculumStatus  string
		applicationStatus string
		enrollmentStatus  string
	)
	if err := database.QueryRow(ctx, `
		SELECT course.status, curriculum.status, application.status, enrollment.status
		FROM academy.courses AS course
		JOIN academy.curriculum_versions AS curriculum
		  ON curriculum.id = course.published_curriculum_version_id
		JOIN academy.applications AS application ON application.course_id = course.id
		JOIN academy.enrollments AS enrollment ON enrollment.application_id = application.id
		WHERE course.id = $1::uuid`, testAcademyCourseID).Scan(
		&courseStatus,
		&curriculumStatus,
		&applicationStatus,
		&enrollmentStatus,
	); err != nil {
		t.Fatalf("query Academy lifecycle: %v", err)
	}
	if courseStatus != "published" || curriculumStatus != "approved" ||
		applicationStatus != "seat_confirmed" || enrollmentStatus != "active" {
		t.Errorf(
			"Academy lifecycle = %q/%q/%q/%q",
			courseStatus,
			curriculumStatus,
			applicationStatus,
			enrollmentStatus,
		)
	}
}

func assertAcademyCohortConstraints(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	base := academyTestTime()
	_, err := database.Exec(ctx, `
		INSERT INTO academy.cohorts (
		    code, name, capacity,
		    applications_open_at, applications_close_at,
		    starts_at, ends_at, status_changed_at, created_at, updated_at
		) VALUES ('Bad Code', 'Invalid', 10, $1, $2, $3, $4, $5, $5, $5)`,
		base.Add(time.Hour),
		base.Add(2*time.Hour),
		base.Add(3*time.Hour),
		base.Add(4*time.Hour),
		base,
	)
	assertPostgreSQLCode(t, err, "23514", "invalid cohort code")

	_, err = database.Exec(ctx, `
		INSERT INTO academy.cohorts (
		    code, name, capacity,
		    applications_open_at, applications_close_at,
		    starts_at, ends_at, status_changed_at, created_at, updated_at
		) VALUES ('invalid-schedule', 'Invalid', 10, $1, $1, $2, $3, $4, $4, $4)`,
		base.Add(time.Hour),
		base.Add(3*time.Hour),
		base.Add(4*time.Hour),
		base,
	)
	assertPostgreSQLCode(t, err, "23514", "empty cohort application window")

	_, err = database.Exec(ctx, `
		INSERT INTO academy.cohorts (
		    code, name, capacity,
		    applications_open_at, applications_close_at,
		    starts_at, ends_at, status_changed_at, created_at, updated_at
		) VALUES ('cohort-2', 'Duplicate', 10, $1, $2, $3, $4, $5, $5, $5)`,
		base.Add(time.Hour),
		base.Add(2*time.Hour),
		base.Add(3*time.Hour),
		base.Add(4*time.Hour),
		base,
	)
	assertPostgreSQLCode(t, err, "23505", "duplicate cohort code")

	_, err = database.Exec(ctx, `
		INSERT INTO academy.courses (
		    id, cohort_id, lead_instructor_assignment_id,
		    code, name, status_changed_at, created_at, updated_at
		) VALUES (
		    $1::uuid, $2::uuid, $3::uuid,
		    'devops', 'Duplicate DevOps', $4, $4, $4
		)`,
		testAcademyOtherCourseID,
		testAcademyCohortID,
		testAcademyOtherAssignmentID,
		base,
	)
	assertPostgreSQLCode(t, err, "23505", "duplicate course code inside cohort")
}

func assertAcademyLeadConstraints(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	base := academyTestTime()
	err := runAcademyTransaction(ctx, database, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO academy.courses (
			    id, cohort_id, lead_instructor_assignment_id,
			    code, name, status_changed_at, created_at, updated_at
			) VALUES (
			    $1::uuid, $2::uuid, $3::uuid,
			    'assistant-only', 'Assistant only', $4, $4, $4
			)`,
			testAcademyOtherCourseID,
			testAcademyCohortID,
			testAcademyOtherAssignmentID,
			base,
		); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO academy.course_instructor_assignments (
			    id, course_id, instructor_user_id, role,
			    assigned_by_user_id, assigned_at
			) VALUES ($1::uuid, $2::uuid, $3::uuid, 'assistant', $4::uuid, $5)`,
			testAcademyOtherAssignmentID,
			testAcademyOtherCourseID,
			testAcademyOtherInstructorID,
			testAcademyAdminID,
			base,
		)
		return err
	})
	assertPostgreSQLCode(t, err, "23514", "course points to assistant assignment")

	_, err = database.Exec(ctx, `
		INSERT INTO academy.course_instructor_assignments (
		    id, course_id, instructor_user_id, role,
		    assigned_by_user_id, assigned_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, 'lead', $4::uuid, $5)`,
		testAcademyOtherAssignmentID,
		testAcademyCourseID,
		testAcademyOtherInstructorID,
		testAcademyAdminID,
		base.Add(time.Minute),
	)
	assertPostgreSQLCode(t, err, "23505", "second active course lead")

	err = runAcademyTransaction(ctx, database, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE academy.course_instructor_assignments
			SET revoked_by_user_id = $2::uuid,
			    revocation_reason = 'Instructor replaced',
			    revoked_at = $3
			WHERE id = $1::uuid`,
			testAcademyLeadAssignmentID,
			testAcademyAdminID,
			base.Add(10*time.Minute),
		)
		return err
	})
	assertPostgreSQLCode(t, err, "23514", "revoke current lead without replacement")

	requireAcademyTransaction(t, ctx, database, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE academy.course_instructor_assignments
			SET revoked_by_user_id = $2::uuid,
			    revocation_reason = 'Instructor replaced',
			    revoked_at = $3
			WHERE id = $1::uuid`,
			testAcademyLeadAssignmentID,
			testAcademyAdminID,
			base.Add(10*time.Minute),
		); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO academy.course_instructor_assignments (
			    id, course_id, instructor_user_id, role,
			    assigned_by_user_id, assigned_at
			) VALUES ($1::uuid, $2::uuid, $3::uuid, 'lead', $4::uuid, $5)`,
			testAcademyReplacementLeadID,
			testAcademyCourseID,
			testAcademyOtherInstructorID,
			testAcademyAdminID,
			base.Add(10*time.Minute),
		); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE academy.courses
			SET lead_instructor_assignment_id = $2::uuid
			WHERE id = $1::uuid`,
			testAcademyCourseID,
			testAcademyReplacementLeadID,
		)
		return err
	})

	var currentLead string
	if err := database.QueryRow(ctx, `
		SELECT lead_instructor_assignment_id::text
		FROM academy.courses
		WHERE id = $1::uuid`, testAcademyCourseID).Scan(&currentLead); err != nil {
		t.Fatalf("query replacement lead: %v", err)
	}
	if currentLead != testAcademyReplacementLeadID {
		t.Errorf("current lead = %q, want %q", currentLead, testAcademyReplacementLeadID)
	}
}

func assertAcademyCurriculumConstraints(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	base := academyTestTime()
	_, err := database.Exec(ctx, `
		UPDATE academy.curriculum_reviews
		SET feedback = 'Changed after the decision.'
		WHERE id = $1::uuid`, testAcademyChangeReviewID)
	assertPostgreSQLCode(t, err, "23514", "update immutable curriculum review")

	_, err = database.Exec(ctx, `
		DELETE FROM academy.curriculum_reviews
		WHERE id = $1::uuid`, testAcademyChangeReviewID)
	assertPostgreSQLCode(t, err, "23514", "delete immutable curriculum review")

	_, err = database.Exec(ctx, `
		UPDATE academy.curriculum_weeks
		SET title = 'Changed after approval'
		WHERE id = $1::uuid`, testAcademyCurriculumWeekID)
	assertPostgreSQLCode(t, err, "23514", "update approved curriculum content")

	_, err = database.Exec(ctx, `
		INSERT INTO academy.curriculum_versions (
		    course_id, version_number, created_by_user_id,
		    status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, 0, $2::uuid, $3, $3, $3)`,
		testAcademyCourseID,
		testAcademyOtherInstructorID,
		base.Add(19*time.Minute),
	)
	assertPostgreSQLCode(t, err, "23514", "non-positive curriculum version number")

	cloneAt := base.Add(20 * time.Minute)
	_, err = database.Exec(ctx, `
		INSERT INTO academy.curriculum_versions (
		    id, course_id, version_number, source_version_id,
		    created_by_user_id, status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, 2, $3::uuid, $4::uuid, $5, $5, $5)`,
		testAcademyOtherCurriculumID,
		testAcademyCourseID,
		testAcademyCurriculumID,
		testAcademyOtherInstructorID,
		cloneAt,
	)
	if err != nil {
		t.Fatalf("insert valid approved-source curriculum clone: %v", err)
	}
	_, err = database.Exec(ctx, `
		INSERT INTO academy.curriculum_weeks (
		    id, curriculum_version_id, position, title, summary, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, 1, 'Clone foundations', '', $3, $3)`,
		testAcademyCloneWeekID, testAcademyOtherCurriculumID, cloneAt,
	)
	if err != nil {
		t.Fatalf("insert cloned curriculum week: %v", err)
	}

	draftAt := base.Add(21 * time.Minute)
	_, err = database.Exec(ctx, `
		INSERT INTO academy.curriculum_versions (
		    id, course_id, version_number, created_by_user_id,
		    status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, 3, $3::uuid, $4, $4, $4)`,
		testAcademyDraftSourceID,
		testAcademyCourseID,
		testAcademyOtherInstructorID,
		draftAt,
	)
	if err != nil {
		t.Fatalf("insert draft curriculum source: %v", err)
	}

	_, err = database.Exec(ctx, `
		UPDATE academy.curriculum_versions
		SET status = 'in_review', status_changed_at = $2,
		    submitted_at = $2, updated_at = $2
		WHERE id = $1::uuid`, testAcademyDraftSourceID, draftAt.Add(time.Minute))
	assertPostgreSQLCode(t, err, "23514", "submit empty curriculum")

	err = runAcademyTransaction(ctx, database, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO academy.curriculum_versions (
			    id, course_id, version_number, source_version_id,
			    created_by_user_id, status_changed_at, created_at, updated_at
			) VALUES ($1::uuid, $2::uuid, 4, $3::uuid, $4::uuid, $5, $5, $5)`,
			testAcademyInvalidCloneID,
			testAcademyCourseID,
			testAcademyDraftSourceID,
			testAcademyOtherInstructorID,
			draftAt.Add(time.Minute),
		)
		return err
	})
	assertPostgreSQLCode(t, err, "23514", "clone from unapproved curriculum")

	submittedAt := cloneAt.Add(time.Minute)
	_, err = database.Exec(ctx, `
		UPDATE academy.curriculum_versions
		SET status = 'in_review', status_changed_at = $2,
		    submitted_at = $2, updated_at = $2
		WHERE id = $1::uuid`, testAcademyOtherCurriculumID, submittedAt)
	if err != nil {
		t.Fatalf("submit cloned curriculum: %v", err)
	}

	err = runAcademyTransaction(ctx, database, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO academy.curriculum_reviews (
			    id, curriculum_version_id, decision,
			    reviewer_user_id, feedback, decided_at
			) VALUES ($1::uuid, $2::uuid, 'approved', $3::uuid, '', $4)`,
			testAcademyOtherAssignmentID,
			testAcademyOtherCurriculumID,
			testAcademyOtherInstructorID,
			submittedAt.Add(time.Minute),
		)
		return err
	})
	assertPostgreSQLCode(t, err, "23514", "curriculum author self-approval")

	err = runAcademyTransaction(ctx, database, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE academy.courses
			SET published_curriculum_version_id = $2::uuid,
			    published_at = $3,
			    status_changed_at = $3,
			    updated_at = $3
			WHERE id = $1::uuid`,
			testAcademyCourseID,
			testAcademyOtherCurriculumID,
			submittedAt.Add(2*time.Minute),
		)
		return err
	})
	assertPostgreSQLCode(t, err, "23514", "publish unapproved curriculum")

	_, err = database.Exec(ctx, `
		INSERT INTO academy.curriculum_versions (
		    course_id, version_number, source_version_id,
		    created_by_user_id, status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, 5, $2::uuid, $3::uuid, $4, $4, $4)`,
		testAcademyCourseID,
		testAcademyDraftSourceID,
		testAcademyOtherInstructorID,
		draftAt.Add(-time.Minute),
	)
	assertPostgreSQLCode(t, err, "23514", "curriculum clone predates source")
}

func assertAcademyApplicationConstraints(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	applicationAt := academyTestTime().Add(2 * time.Hour)
	_, err := database.Exec(ctx, `
		INSERT INTO academy.applications (
		    id, cohort_id, course_id, applicant_user_id,
		    started_at, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $5, $5)`,
		testAcademyDraftApplicationID, testAcademyCohortID, testAcademyCourseID,
		testAcademyDraftApplicantID, applicationAt,
	)
	if err != nil {
		t.Fatalf("insert non-capacity-holding application draft: %v", err)
	}
	var draftStatus string
	var draftSubmittedAt *time.Time
	if err := database.QueryRow(ctx, `
		SELECT status, submitted_at
		FROM academy.applications
		WHERE id = $1::uuid`, testAcademyDraftApplicationID,
	).Scan(&draftStatus, &draftSubmittedAt); err != nil {
		t.Fatalf("read application draft: %v", err)
	}
	if draftStatus != "draft" || draftSubmittedAt != nil {
		t.Errorf("application draft status/submitted_at = %q/%v", draftStatus, draftSubmittedAt)
	}
	abandonedAt := applicationAt.Add(time.Minute)
	if _, err := database.Exec(ctx, `
		UPDATE academy.applications
		SET status = 'abandoned', abandoned_at = $2, updated_at = $2
		WHERE id = $1::uuid`, testAcademyDraftApplicationID, abandonedAt,
	); err != nil {
		t.Fatalf("abandon application draft without reservation: %v", err)
	}

	_, err = database.Exec(ctx, `
		INSERT INTO academy.applications (
		    cohort_id, course_id, applicant_user_id,
		    status, started_at, submitted_at, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, 'payment_pending', $4, $4, $4, $4)`,
		testAcademyOtherCourseID,
		testAcademyCourseID,
		testAcademyMismatchApplicantID,
		applicationAt,
	)
	assertPostgreSQLCode(t, err, "23503", "application course/cohort mismatch")

	_, err = database.Exec(ctx, `
		INSERT INTO academy.applications (
		    cohort_id, course_id, applicant_user_id, status,
		    started_at, submitted_at, created_at, updated_at
		) VALUES (
		    $1::uuid, $2::uuid, $3::uuid, 'expired',
		    $4, $4, $4, $5
		)`,
		testAcademyCohortID,
		testAcademyCourseID,
		testAcademyOtherInstructorID,
		applicationAt,
		applicationAt.Add(time.Minute),
	)
	assertPostgreSQLCode(t, err, "23514", "expired application without expiration time")

	err = runAcademyTransaction(ctx, database, func(tx pgx.Tx) error {
		if _, insertErr := tx.Exec(ctx, `
			INSERT INTO academy.applications (
			    id, cohort_id, course_id, applicant_user_id,
			    status, started_at, submitted_at, created_at, updated_at
			) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, 'payment_pending', $5, $5, $5, $5)`,
			testAcademyOtherApplicationID, testAcademyCohortID, testAcademyCourseID,
			testAcademyOtherInstructorID, applicationAt); insertErr != nil {
			return insertErr
		}
		_, insertErr := tx.Exec(ctx, `
			INSERT INTO academy.seat_reservations (
			    application_id, cohort_id, course_id, user_id,
			    reserved_at, expires_at, created_at, updated_at
			) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6, $5, $5)`,
			testAcademyOtherApplicationID, testAcademyCohortID, testAcademyCourseID,
			testAcademyOtherInstructorID, applicationAt, applicationAt.Add(2*time.Hour))
		return insertErr
	})
	if err != nil {
		t.Fatalf("insert second application and reservation: %v", err)
	}
}

func assertAcademyEnrollmentConstraints(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	enrolledAt := academyTestTime().Add(3 * time.Hour)
	err := runAcademyTransaction(ctx, database, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO academy.enrollments (
			    application_id, cohort_id, course_id, user_id,
			    status_changed_at, created_at, updated_at
			) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $5, $5)`,
			testAcademyOtherApplicationID,
			testAcademyCohortID,
			testAcademyCourseID,
			testAcademyOtherInstructorID,
			enrolledAt,
		)
		return err
	})
	assertPostgreSQLCode(t, err, "23514", "enrollment from payment-pending application")

	err = runAcademyTransaction(ctx, database, func(tx pgx.Tx) error {
		if _, updateErr := tx.Exec(ctx, `
			UPDATE academy.applications
			SET status = 'seat_confirmed', payment_confirmed_at = $2, updated_at = $2
			WHERE id = $1::uuid`, testAcademyOtherApplicationID, enrolledAt); updateErr != nil {
			return updateErr
		}
		_, updateErr := tx.Exec(ctx, `
			UPDATE academy.seat_reservations
			SET status = 'confirmed', confirmed_at = $2,
			    billing_event_id = $3::uuid, updated_at = $2
			WHERE application_id = $1::uuid`, testAcademyOtherApplicationID, enrolledAt, testAcademyOtherApplicationID)
		return updateErr
	})
	if err != nil {
		t.Fatalf("confirm second course application: %v", err)
	}

	_, err = database.Exec(ctx, `
		INSERT INTO academy.enrollments (
		    application_id, cohort_id, course_id, user_id,
		    status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $5, $5)`,
		testAcademyOtherApplicationID,
		testAcademyCohortID,
		testAcademyCourseID,
		testAcademyApplicantID,
		enrolledAt,
	)
	assertPostgreSQLCode(t, err, "23503", "enrollment applicant mismatch")

	_, err = database.Exec(ctx, `
		UPDATE academy.enrollments
		SET status = 'suspended', status_changed_at = $2,
		    suspended_at = $2, suspension_reason = '', updated_at = $2
		WHERE id = $1::uuid`, testAcademyEnrollmentID, enrolledAt)
	assertPostgreSQLCode(t, err, "23514", "suspended enrollment without reason")

	_, err = database.Exec(ctx, `
		INSERT INTO academy.enrollments (
		    application_id, cohort_id, course_id, user_id,
		    status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $5, $5)`,
		testAcademyApplicationID,
		testAcademyCohortID,
		testAcademyCourseID,
		testAcademyApplicantID,
		enrolledAt,
	)
	assertPostgreSQLCode(t, err, "23505", "second enrollment for application")
}

func runAcademyTransaction(
	ctx context.Context,
	database *pgx.Conn,
	run func(pgx.Tx) error,
) error {
	tx, err := database.Begin(ctx)
	if err != nil {
		return err
	}
	if err := run(tx); err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	return tx.Commit(ctx)
}

func requireAcademyTransaction(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
	run func(pgx.Tx) error,
) {
	t.Helper()
	if err := runAcademyTransaction(ctx, database, run); err != nil {
		t.Fatalf("run Academy transaction: %v", err)
	}
}

func academyTestTime() time.Time {
	return time.Date(2026, 7, 29, 12, 0, 0, 0, time.UTC)
}

func assertAcademyRolledBack(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	var tableCount int
	if err := database.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM information_schema.tables
		WHERE table_schema = 'academy'
		  AND table_type = 'BASE TABLE'`,
	).Scan(&tableCount); err != nil {
		t.Fatalf("count rolled-back Academy tables: %v", err)
	}
	if tableCount != 0 {
		t.Errorf("Academy table count after rollback = %d, want 0", tableCount)
	}
}
