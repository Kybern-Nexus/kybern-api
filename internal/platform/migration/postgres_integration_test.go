package migration_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestMigrationsAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	testURL := testDatabase.URL()
	testConfig, err := pgx.ParseConfig(testURL)
	if err != nil {
		t.Fatalf("parse isolated migration database URL: %v", err)
	}
	engine, err := migration.New(testURL, migrations.Files)
	if err != nil {
		t.Fatalf("create migration engine: %v", err)
	}
	t.Cleanup(func() {
		if err := engine.Close(); err != nil {
			t.Errorf("close migration engine: %v", err)
		}
	})

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionVersion,
	}), migration.State{Empty: true})

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionUp,
	}), migration.State{Version: 58})

	database, err := pgx.ConnectConfig(ctx, testConfig)
	if err != nil {
		t.Fatalf("connect to isolated migration database: %v", err)
	}
	t.Cleanup(func() {
		_ = database.Close(context.Background())
	})
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 57})
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionUp, Steps: 1}), migration.State{Version: 58})
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 57})
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 56})
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionUp, Steps: 1}), migration.State{Version: 57})
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 56})
	// Historical receipts must round-trip only while empty; the new permission
	// is never automatically assigned and down removes explicit test grants.
	var granted bool
	if err := database.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.role_permissions rp JOIN auth.permissions p ON p.id=rp.permission_id WHERE p.permission_key='academy.legacy_learning.apply')`).Scan(&granted); err != nil || granted {
		t.Fatal("historical learning permission was granted", err)
	}
	if _, err := database.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='platform.admin' AND p.permission_key='academy.legacy_learning.apply'`); err != nil {
		t.Fatal(err)
	}
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 55})
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionUp, Steps: 1}), migration.State{Version: 56})
	if err := database.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.role_permissions rp JOIN auth.permissions p ON p.id=rp.permission_id WHERE p.permission_key='academy.legacy_learning.apply')`).Scan(&granted); err != nil || granted {
		t.Fatal("historical permission restored a removed grant", err)
	}
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 55})
	// Course admissions must round-trip before the historical migration checks.
	assertCourseAdmissionsColumn := func(want bool) {
		t.Helper()
		var exists bool
		if err := database.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='academy' AND table_name='courses' AND column_name='applications_open')`).Scan(&exists); err != nil || exists != want {
			t.Fatalf("course admissions column = %t, want %t: %v", exists, want, err)
		}
	}
	assertCourseAdmissionsColumn(true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 54})
	assertCourseAdmissionsColumn(false)
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionUp, Steps: 1}), migration.State{Version: 55})
	assertCourseAdmissionsColumn(true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 54})
	// Check the new invitation index round-trip before the existing migration
	// history checks, which intentionally start at version 53.
	assertInvitationIndex := func(roleScoped bool) {
		t.Helper()
		var definition string
		if err := database.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname='auth' AND indexname='uq_one_time_secrets_active_user_purpose'`).Scan(&definition); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(definition, "invitation") != roleScoped {
			t.Fatalf("invitation index role scoping = %t, want %t", !roleScoped, roleScoped)
		}
	}
	assertInvitationIndex(true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 53})
	assertInvitationIndex(false)
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionUp, Steps: 1}), migration.State{Version: 54})
	assertInvitationIndex(true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 53})
	assertPendingApplicationPermission(t, ctx, database, true)
	assertApplicantIdentityPermission(t, ctx, database, true)
	if _, err := database.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='academy.student' AND p.permission_key='identity.legacy_applicant.apply'`); err != nil {
		t.Fatal(err)
	}
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 52})
	assertApplicantIdentityPermission(t, ctx, database, false)
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionUp, Steps: 1}), migration.State{Version: 53})
	assertApplicantIdentityPermission(t, ctx, database, true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 52})
	if _, err := database.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='academy.student' AND p.permission_key='academy.legacy_application.apply'`); err != nil {
		t.Fatal(err)
	}
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 51})
	assertPendingApplicationPermission(t, ctx, database, false)
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionUp, Steps: 1}), migration.State{Version: 52})
	assertPendingApplicationPermission(t, ctx, database, true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 51})
	assertStudentAccessPermission(t, ctx, database, true)
	// An explicit operator grant is removed by down; re-up stays unassigned.
	if _, err := database.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='academy.student' AND p.permission_key='identity.legacy_student_access.apply'`); err != nil {
		t.Fatal(err)
	}
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 50})
	assertStudentAccessPermission(t, ctx, database, false)
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionUp, Steps: 1}), migration.State{Version: 51})
	assertStudentAccessPermission(t, ctx, database, true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 50})
	assertInstructorReportingGrant := func(want bool) {
		t.Helper()
		var granted bool
		err := database.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM auth.role_permissions rp
			JOIN auth.roles r ON r.id = rp.role_id
			JOIN auth.permissions p ON p.id = rp.permission_id
			WHERE r.role_key = 'academy.instructor' AND p.permission_key = 'academy.reporting.read'
		)`).Scan(&granted)
		if err != nil || granted != want {
			t.Fatalf("instructor reporting grant = %v, want %v: %v", granted, want, err)
		}
	}
	var profileExists bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('auth.account_profiles') IS NOT NULL`).Scan(&profileExists); err != nil || !profileExists {
		t.Fatalf("profile migration: %v %v", profileExists, err)
	}
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 49})
	assertInstructorReportingGrant(true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 1,
	}), migration.State{Version: 48})
	var adminInboxExists bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('admin.notifications') IS NOT NULL`).Scan(&adminInboxExists); err != nil || adminInboxExists {
		t.Fatalf("admin inbox rollback: %v %v", adminInboxExists, err)
	}
	assertInstructorReportingGrant(true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{Direction: migration.DirectionDown, Steps: 1}), migration.State{Version: 47})
	assertInstructorReportingGrant(false)
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionUp, Steps: 2,
	}), migration.State{Version: 49})
	assertInstructorReportingGrant(true)

	// Revert the five operational additions before the existing historical
	// migration-by-migration rollback sequence, which starts at version 44.
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 5,
	}), migration.State{Version: 44})

	assertSchemas(t, ctx, database)
	assertOutboxTable(t, ctx, database)
	assertOutboxConstraints(t, ctx, database)
	assertIdentityTables(t, ctx, database)
	assertIdentityConstraints(t, ctx, database)
	assertInvitationStorage(t, ctx, database)
	assertInvitationPurposeBinding(t, ctx, database)
	assertRecoveryStorage(t, ctx, database)
	assertRecoveryPurposeBinding(t, ctx, database)
	assertAcademyStorage(t, ctx, database)
	assertLegacyEnrollmentProvenance(t, ctx, database, true)
	assertLegacyInstallmentProvenance(t, ctx, database, true)
	assertAcademyInstallmentProvenance(t, ctx, database, true)
	assertAcademyApplyPermission(t, ctx, database, true)
	assertAcademyConstraints(t, ctx, database)
	assertAcademyApplicationUniqueness(t, ctx, database, true)
	assertAcademySelfServiceEnrollment(t, ctx, database, true)
	assertBillingStorage(t, ctx, database)
	assertBillingConstraints(t, ctx, database)
	assertPaystackInitializationStorage(t, ctx, database, true)
	assertPaystackInitializationConstraints(t, ctx, database)
	assertPaystackWebhookStorage(t, ctx, database, true)
	assertPaystackWebhookConstraints(t, ctx, database)
	assertIdentityStudentRole(t, ctx, database, true)
	assertAcademyCourseTuition(t, ctx, database, true)
	assertIdentityApplicantSessions(t, ctx, database, true)
	assertIdentityPasswordSetup(t, ctx, database, true)
	assertAcademyCurriculumContent(t, ctx, database, true)
	assertAcademyClassSessions(t, ctx, database, true)
	assertAcademyAttendance(t, ctx, database, true)
	assertAcademyAssignments(t, ctx, database, true)
	assertAcademyLabs(t, ctx, database, true)
	assertAcademyDiscussions(t, ctx, database, true)
	assertAcademyNotifications(t, ctx, database, true)
	assertInstallmentBilling(t, ctx, database, true)
	assertAcademyDiscipline(t, ctx, database, true)
	assertAcademyCapstones(t, ctx, database, true)
	assertAcademyReportingViews(t, ctx, database, true)
	assertContentStorage(t, ctx, database, true)
	assertContentBlogStorage(t, ctx, database, true)
	assertConsultingLeadStorage(t, ctx, database, true)
	assertConsultingLeadAdministrationStorage(t, ctx, database, true)
	assertConsultingLeadAssigneeListIndex(t, ctx, database, true)
	assertWorkforceStorage(t, ctx, database, true)
	assertWorkforceConstraints(t, ctx, database)
	assertWorkforceStaffAccessStorage(t, ctx, database, true)
	assertWorkforceGatewayPermissions(t, ctx, database, true)
	assertLegacyIDMappingStorage(t, ctx, database, true)
	assertAcademyAdminRolesAndPermissions(t, ctx, database, true)

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionUp,
	}), migration.State{Version: 58})
	// Migration 55 deliberately refuses rollback while a published course has
	// closed admissions. Archive those historical test fixtures first so removing
	// the flag cannot accidentally reopen them under the older schema.
	prepareAdmissionsRollback := func() {
		t.Helper()
		if _, err := database.Exec(ctx, `UPDATE academy.courses SET status='archived', archived_at=updated_at, status_changed_at=updated_at WHERE status='published' AND NOT applications_open`); err != nil {
			t.Fatalf("archive closed fixture courses before admissions rollback: %v", err)
		}
	}
	prepareAdmissionsRollback()
	// Rollback must remove explicit operator assignments as well as the key.
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 14,
	}), migration.State{Version: 44})
	if _, err := database.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM (SELECT id FROM auth.roles ORDER BY id LIMIT 1) r,auth.permissions p WHERE p.permission_key='academy.legacy_enrollment.apply'`); err != nil {
		t.Fatal(err)
	}
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 1,
	}), migration.State{Version: 43})
	assertAcademyApplyPermission(t, ctx, database, false)
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 1,
	}), migration.State{Version: 42})
	assertAcademyInstallmentProvenance(t, ctx, database, false)
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 1,
	}), migration.State{Version: 41})
	assertLegacyInstallmentProvenance(t, ctx, database, false)
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 1,
	}), migration.State{Version: 40})
	assertLegacyEnrollmentProvenance(t, ctx, database, false)
	assertAcademyAdminRolesAndPermissions(t, ctx, database, true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 1,
	}), migration.State{Version: 39})
	assertAcademyAdminRolesAndPermissions(t, ctx, database, false)
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 1,
	}), migration.State{Version: 38})
	assertWorkforceImportStorage(t, ctx, database, true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 1,
	}), migration.State{Version: 37})
	assertWorkforceImportStorage(t, ctx, database, false)
	assertIdentityRoleImportStorage(t, ctx, database, true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 1,
	}), migration.State{Version: 36})
	assertIdentityRoleImportStorage(t, ctx, database, false)
	assertIdentityImportStorage(t, ctx, database, true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 1,
	}), migration.State{Version: 35})
	assertIdentityImportStorage(t, ctx, database, false)
	assertImportJournalStorage(t, ctx, database, true)
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 1,
	}), migration.State{Version: 34})
	assertImportJournalStorage(t, ctx, database, false)

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown,
		Steps:     1,
	}), migration.State{Version: 33})
	assertLegacyIDMappingStorage(t, ctx, database, false)
	assertWorkforceGatewayPermissions(t, ctx, database, true)

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown,
		Steps:     1,
	}), migration.State{Version: 32})
	assertWorkforceGatewayPermissions(t, ctx, database, false)
	assertWorkforceStaffAccessStorage(t, ctx, database, true)
	seedWorkforceStaffAccessRollbackData(t, ctx, database)

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown,
		Steps:     1,
	}), migration.State{Version: 31})
	assertWorkforceStaffAccessStorage(t, ctx, database, false)
	assertWorkforceStaffAccessRollbackData(t, ctx, database)
	assertWorkforceStorage(t, ctx, database, true)
	assertConsultingLeadStorage(t, ctx, database, true)
	assertConsultingLeadAdministrationStorage(t, ctx, database, true)
	assertConsultingLeadAssigneeListIndex(t, ctx, database, true)
	assertAcademyApplicationUniqueness(t, ctx, database, true)
	assertAcademySelfServiceEnrollment(t, ctx, database, true)
	assertBillingStorage(t, ctx, database)
	assertPaystackInitializationStorage(t, ctx, database, true)
	assertPaystackWebhookStorage(t, ctx, database, true)
	assertIdentityStudentRole(t, ctx, database, true)
	assertAcademyCourseTuition(t, ctx, database, true)
	assertIdentityApplicantSessions(t, ctx, database, true)
	assertIdentityPasswordSetup(t, ctx, database, true)
	assertAcademyCurriculumContent(t, ctx, database, true)
	assertAcademyClassSessions(t, ctx, database, true)
	assertAcademyAttendance(t, ctx, database, true)
	assertAcademyAssignments(t, ctx, database, true)
	assertAcademyLabs(t, ctx, database, true)
	assertAcademyDiscussions(t, ctx, database, true)
	assertAcademyNotifications(t, ctx, database, true)
	assertInstallmentBilling(t, ctx, database, true)
	assertAcademyDiscipline(t, ctx, database, true)
	assertAcademyCapstones(t, ctx, database, true)
	assertAcademyReportingViews(t, ctx, database, true)
	assertContentStorage(t, ctx, database, true)
	assertContentBlogStorage(t, ctx, database, true)

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionUp,
		Steps:     3,
	}), migration.State{Version: 34})
	assertWorkforceStaffAccessStorage(t, ctx, database, true)
	assertWorkforceGatewayPermissions(t, ctx, database, true)
	assertLegacyIDMappingStorage(t, ctx, database, true)
	assertAcademyApplicationUniqueness(t, ctx, database, true)
	assertAcademySelfServiceEnrollment(t, ctx, database, true)
	assertBillingStorage(t, ctx, database)
	assertPaystackInitializationStorage(t, ctx, database, true)
	assertPaystackWebhookStorage(t, ctx, database, true)
	assertIdentityStudentRole(t, ctx, database, true)
	assertAcademyCourseTuition(t, ctx, database, true)
	assertIdentityApplicantSessions(t, ctx, database, true)
	assertIdentityPasswordSetup(t, ctx, database, true)
	assertAcademyCurriculumContent(t, ctx, database, true)
	assertAcademyClassSessions(t, ctx, database, true)
	assertAcademyAttendance(t, ctx, database, true)
	assertAcademyAssignments(t, ctx, database, true)
	assertAcademyLabs(t, ctx, database, true)
	assertAcademyDiscussions(t, ctx, database, true)
	assertAcademyNotifications(t, ctx, database, true)
	assertInstallmentBilling(t, ctx, database, true)
	assertAcademyDiscipline(t, ctx, database, true)
	assertAcademyCapstones(t, ctx, database, true)
	assertAcademyReportingViews(t, ctx, database, true)
	assertContentStorage(t, ctx, database, true)
	assertContentBlogStorage(t, ctx, database, true)
	assertConsultingLeadStorage(t, ctx, database, true)
	assertConsultingLeadAdministrationStorage(t, ctx, database, true)
	assertConsultingLeadAssigneeListIndex(t, ctx, database, true)
	assertWorkforceStorage(t, ctx, database, true)

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown,
		Steps:     5,
	}), migration.State{Version: 29})
	assertLegacyIDMappingStorage(t, ctx, database, false)
	assertWorkforceStaffAccessStorage(t, ctx, database, false)
	assertWorkforceStorage(t, ctx, database, false)
	assertConsultingLeadStorage(t, ctx, database, true)
	assertConsultingLeadAdministrationStorage(t, ctx, database, true)
	assertConsultingLeadAssigneeListIndex(t, ctx, database, false)

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionUp,
		Steps:     5,
	}), migration.State{Version: 34})
	assertConsultingLeadStorage(t, ctx, database, true)
	assertConsultingLeadAdministrationStorage(t, ctx, database, true)
	assertConsultingLeadAssigneeListIndex(t, ctx, database, true)
	assertWorkforceStorage(t, ctx, database, true)
	assertWorkforceStaffAccessStorage(t, ctx, database, true)
	assertWorkforceGatewayPermissions(t, ctx, database, true)
	assertLegacyIDMappingStorage(t, ctx, database, true)

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown,
		Steps:     30,
	}), migration.State{Version: 4})
	assertLegacyIDMappingStorage(t, ctx, database, false)
	assertWorkforceStorage(t, ctx, database, false)
	assertAcademyRolledBack(t, ctx, database)
	assertSchemas(t, ctx, database)
	assertOutboxTable(t, ctx, database)
	assertIdentityTables(t, ctx, database)
	assertInvitationStorage(t, ctx, database)
	assertRecoveryStorage(t, ctx, database)
	assertIdentityPasswordSetup(t, ctx, database, false)
	assertAcademyCurriculumContent(t, ctx, database, false)
	assertAcademyClassSessions(t, ctx, database, false)
	assertAcademyAttendance(t, ctx, database, false)
	assertAcademyAssignments(t, ctx, database, false)
	assertAcademyLabs(t, ctx, database, false)
	assertAcademyDiscussions(t, ctx, database, false)
	assertAcademyNotifications(t, ctx, database, false)
	assertInstallmentBilling(t, ctx, database, false)
	assertAcademyDiscipline(t, ctx, database, false)
	assertAcademyCapstones(t, ctx, database, false)
	assertAcademyReportingViews(t, ctx, database, false)
	assertContentStorage(t, ctx, database, false)
	assertContentBlogStorage(t, ctx, database, false)
	assertConsultingLeadStorage(t, ctx, database, false)
	assertConsultingLeadAdministrationStorage(t, ctx, database, false)

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionUp,
		Steps:     30,
	}), migration.State{Version: 34})
	assertSchemas(t, ctx, database)
	assertOutboxTable(t, ctx, database)
	assertIdentityTables(t, ctx, database)
	assertInvitationStorage(t, ctx, database)
	assertRecoveryStorage(t, ctx, database)
	assertAcademyStorage(t, ctx, database)
	assertAcademyApplicationUniqueness(t, ctx, database, true)
	assertAcademySelfServiceEnrollment(t, ctx, database, true)
	assertBillingStorage(t, ctx, database)
	assertPaystackInitializationStorage(t, ctx, database, true)
	assertPaystackWebhookStorage(t, ctx, database, true)
	assertIdentityStudentRole(t, ctx, database, true)
	assertAcademyCourseTuition(t, ctx, database, true)
	assertIdentityApplicantSessions(t, ctx, database, true)
	assertIdentityPasswordSetup(t, ctx, database, true)
	assertAcademyCurriculumContent(t, ctx, database, true)
	assertAcademyClassSessions(t, ctx, database, true)
	assertAcademyAttendance(t, ctx, database, true)
	assertAcademyAssignments(t, ctx, database, true)
	assertAcademyLabs(t, ctx, database, true)
	assertAcademyDiscussions(t, ctx, database, true)
	assertAcademyNotifications(t, ctx, database, true)
	assertInstallmentBilling(t, ctx, database, true)
	assertAcademyDiscipline(t, ctx, database, true)
	assertAcademyCapstones(t, ctx, database, true)
	assertAcademyReportingViews(t, ctx, database, true)
	assertContentStorage(t, ctx, database, true)
	assertContentBlogStorage(t, ctx, database, true)
	assertConsultingLeadStorage(t, ctx, database, true)
	assertConsultingLeadAdministrationStorage(t, ctx, database, true)
	assertConsultingLeadAssigneeListIndex(t, ctx, database, true)
	assertWorkforceStorage(t, ctx, database, true)
	assertWorkforceStaffAccessStorage(t, ctx, database, true)
	assertWorkforceGatewayPermissions(t, ctx, database, true)
	assertLegacyIDMappingStorage(t, ctx, database, true)

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown,
		Steps:     34,
	}), migration.State{Empty: true})
	assertRolledBack(t, ctx, database)
	assertWorkforceStorage(t, ctx, database, false)
	assertWorkforceStaffAccessStorage(t, ctx, database, false)
	assertWorkforceGatewayPermissions(t, ctx, database, false)
	assertLegacyIDMappingStorage(t, ctx, database, false)

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionUp,
	}), migration.State{Version: 58})
	// Validate the new operational grants before exercising the historical
	// baseline assertions, which deliberately require unassigned permissions.
	for _, key := range []string{"academy.instructor.administer", "academy.reporting.read", "content.manage", "workforce.member.read"} {
		var granted bool
		if err := database.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.role_permissions rp JOIN auth.roles r ON r.id=rp.role_id JOIN auth.permissions p ON p.id=rp.permission_id WHERE r.role_key='platform.admin' AND p.permission_key=$1)`, key).Scan(&granted); err != nil || !granted {
			t.Fatalf("operational permission %s: granted=%t error=%v", key, granted, err)
		}
	}
	assertAcademyApplyPermission(t, ctx, database, true)
	prepareAdmissionsRollback()
	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown, Steps: 14,
	}), migration.State{Version: 44})
	assertAcademyApplyPermission(t, ctx, database, true)
	assertAcademyAdminRolesAndPermissions(t, ctx, database, true)
	assertLegacyEnrollmentProvenance(t, ctx, database, true)
	assertLegacyInstallmentProvenance(t, ctx, database, true)
	assertWorkforceImportStorage(t, ctx, database, true)
	assertIdentityRoleImportStorage(t, ctx, database, true)
	assertIdentityImportStorage(t, ctx, database, true)
	assertImportJournalStorage(t, ctx, database, true)
	assertSchemas(t, ctx, database)
	assertOutboxTable(t, ctx, database)
	assertIdentityTables(t, ctx, database)
	assertInvitationStorage(t, ctx, database)
	assertRecoveryStorage(t, ctx, database)
	assertAcademyStorage(t, ctx, database)
	assertContentStorage(t, ctx, database, true)
	assertContentBlogStorage(t, ctx, database, true)
	assertConsultingLeadStorage(t, ctx, database, true)
	assertConsultingLeadAdministrationStorage(t, ctx, database, true)
	assertConsultingLeadAssigneeListIndex(t, ctx, database, true)
	assertWorkforceStorage(t, ctx, database, true)
	assertWorkforceStaffAccessStorage(t, ctx, database, true)
	assertWorkforceGatewayPermissions(t, ctx, database, true)
	assertLegacyIDMappingStorage(t, ctx, database, true)
	assertAcademyApplicationUniqueness(t, ctx, database, true)
	assertAcademySelfServiceEnrollment(t, ctx, database, true)
	assertBillingStorage(t, ctx, database)
	assertPaystackInitializationStorage(t, ctx, database, true)
	assertPaystackWebhookStorage(t, ctx, database, true)
	assertIdentityStudentRole(t, ctx, database, true)
	assertAcademyCourseTuition(t, ctx, database, true)
	assertIdentityApplicantSessions(t, ctx, database, true)
	assertIdentityPasswordSetup(t, ctx, database, true)
	assertAcademyCurriculumContent(t, ctx, database, true)
	assertAcademyClassSessions(t, ctx, database, true)
	assertAcademyAttendance(t, ctx, database, true)
	assertAcademyAssignments(t, ctx, database, true)
	assertAcademyLabs(t, ctx, database, true)
	assertAcademyDiscussions(t, ctx, database, true)
	assertAcademyNotifications(t, ctx, database, true)
	assertInstallmentBilling(t, ctx, database, true)
	assertAcademyDiscipline(t, ctx, database, true)
	assertAcademyCapstones(t, ctx, database, true)
}

func assertAcademyCapstones(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var capstones, revisions, reviews, graduations, alumni, reviewChronology, graduationApproval, preventDelete, permission bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('academy.capstones') IS NOT NULL,to_regclass('academy.capstone_revisions') IS NOT NULL,to_regclass('academy.capstone_reviews') IS NOT NULL,to_regclass('academy.graduations') IS NOT NULL,to_regclass('academy.alumni_profiles') IS NOT NULL,to_regprocedure('academy.enforce_capstone_review_chronology()') IS NOT NULL,to_regprocedure('academy.enforce_graduation_approval()') IS NOT NULL,to_regprocedure('academy.prevent_alumni_profile_delete()') IS NOT NULL,EXISTS(SELECT 1 FROM auth.permissions WHERE permission_key='academy.graduation.manage')`).Scan(&capstones, &revisions, &reviews, &graduations, &alumni, &reviewChronology, &graduationApproval, &preventDelete, &permission); err != nil {
		t.Fatalf("query Academy capstone storage: %v", err)
	}
	values := []bool{capstones, revisions, reviews, graduations, alumni, reviewChronology, graduationApproval, preventDelete, permission}
	for index, value := range values {
		if value != want {
			t.Fatalf("Academy capstone storage item %d exists = %t, want %t", index, value, want)
		}
	}
}

func assertAcademyDiscipline(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var actions, disqualifiedAt, disqualificationReason, permission bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('academy.disciplinary_actions') IS NOT NULL,EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='academy' AND table_name='enrollments' AND column_name='disqualified_at'),EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='academy' AND table_name='enrollments' AND column_name='disqualification_reason'),EXISTS(SELECT 1 FROM auth.permissions WHERE permission_key='academy.discipline.manage')`).Scan(&actions, &disqualifiedAt, &disqualificationReason, &permission); err != nil {
		t.Fatalf("query Academy discipline storage: %v", err)
	}
	if actions != want || disqualifiedAt != want || disqualificationReason != want || permission != want {
		t.Fatalf("Academy discipline exists = actions:%t disqualifiedAt:%t reason:%t permission:%t, want %t", actions, disqualifiedAt, disqualificationReason, permission, want)
	}
}

func assertInstallmentBilling(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var plans, installments, manual, locks, paymentPlan, installmentTerms, permission bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('billing.installment_plans') IS NOT NULL,to_regclass('billing.installments') IS NOT NULL,to_regclass('billing.manual_payment_records') IS NOT NULL,to_regclass('academy.enrollment_payment_locks') IS NOT NULL,EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='academy' AND table_name='applications' AND column_name='payment_plan'),EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='academy' AND table_name='courses' AND column_name='installment_enabled'),EXISTS(SELECT 1 FROM auth.permissions WHERE permission_key='billing.payment.record')`).Scan(&plans, &installments, &manual, &locks, &paymentPlan, &installmentTerms, &permission); err != nil {
		t.Fatalf("query installment storage: %v", err)
	}
	if plans != want || installments != want || manual != want || locks != want || paymentPlan != want || installmentTerms != want || permission != want {
		t.Fatalf("installment storage exists = %t/%t/%t/%t/%t/%t permission:%t, want %t", plans, installments, manual, locks, paymentPlan, installmentTerms, permission, want)
	}
}

func assertAcademyNotifications(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var notifications, preferences, readFunction, preferenceFunction bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('academy.notifications') IS NOT NULL,to_regclass('academy.notification_preferences') IS NOT NULL,to_regprocedure('academy.enforce_notification_read_state()') IS NOT NULL,to_regprocedure('academy.enforce_notification_preference_update()') IS NOT NULL`).Scan(&notifications, &preferences, &readFunction, &preferenceFunction); err != nil {
		t.Fatalf("query Academy notification storage: %v", err)
	}
	if notifications != want || preferences != want || readFunction != want || preferenceFunction != want {
		t.Fatalf("Academy notifications exist = notifications:%t preferences:%t read:%t preference:%t, want %t", notifications, preferences, readFunction, preferenceFunction, want)
	}
}

func assertAcademyDiscussions(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var threads, threadRevisions, replies, replyRevisions, media, mentions, reactions, endorsements bool
	var revisionFunction, artifactFunction, reactionFunction, immutableFunction bool
	if err := database.QueryRow(ctx, `
		SELECT
		    to_regclass('academy.discussion_threads') IS NOT NULL,
		    to_regclass('academy.discussion_thread_revisions') IS NOT NULL,
		    to_regclass('academy.discussion_replies') IS NOT NULL,
		    to_regclass('academy.discussion_reply_revisions') IS NOT NULL,
		    to_regclass('academy.discussion_media') IS NOT NULL,
		    to_regclass('academy.discussion_mentions') IS NOT NULL,
		    to_regclass('academy.discussion_reactions') IS NOT NULL,
		    to_regclass('academy.discussion_reply_endorsements') IS NOT NULL,
		    to_regprocedure('academy.enforce_discussion_current_revision()') IS NOT NULL,
		    to_regprocedure('academy.enforce_discussion_artifact_scope()') IS NOT NULL,
		    to_regprocedure('academy.enforce_discussion_reaction()') IS NOT NULL,
		    to_regprocedure('academy.prevent_discussion_history_mutation()') IS NOT NULL`,
	).Scan(&threads, &threadRevisions, &replies, &replyRevisions, &media, &mentions, &reactions, &endorsements, &revisionFunction, &artifactFunction, &reactionFunction, &immutableFunction); err != nil {
		t.Fatalf("query Academy discussion storage: %v", err)
	}
	values := []bool{threads, threadRevisions, replies, replyRevisions, media, mentions, reactions, endorsements, revisionFunction, artifactFunction, reactionFunction, immutableFunction}
	for index, value := range values {
		if value != want {
			t.Fatalf("Academy discussion storage item %d exists = %t, want %t", index, value, want)
		}
	}
}

func assertAcademyLabs(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var labs, submissions, revisions, reviews, winners bool
	var scopeFunction, submissionFunction, reviewStateFunction, winnerFunction, immutableFunction bool
	if err := database.QueryRow(ctx, `
		SELECT
		    to_regclass('academy.break_it_labs') IS NOT NULL,
		    to_regclass('academy.lab_submissions') IS NOT NULL,
		    to_regclass('academy.lab_submission_revisions') IS NOT NULL,
		    to_regclass('academy.lab_submission_reviews') IS NOT NULL,
		    to_regclass('academy.lab_winners') IS NOT NULL,
		    to_regprocedure('academy.enforce_break_it_lab_scope()') IS NOT NULL,
		    to_regprocedure('academy.enforce_lab_submission_state()') IS NOT NULL,
		    to_regprocedure('academy.enforce_lab_submission_review_state()') IS NOT NULL,
		    to_regprocedure('academy.enforce_lab_winner()') IS NOT NULL,
		    to_regprocedure('academy.prevent_lab_history_mutation()') IS NOT NULL`,
	).Scan(&labs, &submissions, &revisions, &reviews, &winners, &scopeFunction, &submissionFunction, &reviewStateFunction, &winnerFunction, &immutableFunction); err != nil {
		t.Fatalf("query Academy lab storage: %v", err)
	}
	if labs != want || submissions != want || revisions != want || reviews != want || winners != want || scopeFunction != want || submissionFunction != want || reviewStateFunction != want || winnerFunction != want || immutableFunction != want {
		t.Fatalf("Academy labs exist = labs:%t submissions:%t revisions:%t reviews:%t winners:%t scope:%t submission:%t review_state:%t winner:%t immutable:%t, want %t", labs, submissions, revisions, reviews, winners, scopeFunction, submissionFunction, reviewStateFunction, winnerFunction, immutableFunction, want)
	}
}

func assertAcademyAssignments(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var assignments, submissions, revisions, files, grades bool
	var scopeFunction, revisionFunction, gradeFunction, immutableFunction bool
	if err := database.QueryRow(ctx, `
		SELECT
		    to_regclass('academy.assignments') IS NOT NULL,
		    to_regclass('academy.assignment_submissions') IS NOT NULL,
		    to_regclass('academy.assignment_submission_revisions') IS NOT NULL,
		    to_regclass('academy.assignment_submission_files') IS NOT NULL,
		    to_regclass('academy.assignment_grades') IS NOT NULL,
		    to_regprocedure('academy.enforce_assignment_scope()') IS NOT NULL,
		    to_regprocedure('academy.enforce_assignment_revision()') IS NOT NULL,
		    to_regprocedure('academy.enforce_assignment_grade()') IS NOT NULL,
		    to_regprocedure('academy.prevent_assignment_history_mutation()') IS NOT NULL`,
	).Scan(&assignments, &submissions, &revisions, &files, &grades, &scopeFunction, &revisionFunction, &gradeFunction, &immutableFunction); err != nil {
		t.Fatalf("query Academy assignment storage: %v", err)
	}
	if assignments != want || submissions != want || revisions != want || files != want || grades != want || scopeFunction != want || revisionFunction != want || gradeFunction != want || immutableFunction != want {
		t.Fatalf("Academy assignments exist = assignments:%t submissions:%t revisions:%t files:%t grades:%t scope:%t revision:%t grade:%t immutable:%t, want %t", assignments, submissions, revisions, files, grades, scopeFunction, revisionFunction, gradeFunction, immutableFunction, want)
	}
}

func assertAcademyAttendance(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var records, joinFunction, updateFunction, deleteFunction, rescheduleFunction bool
	if err := database.QueryRow(ctx, `
		SELECT
		    to_regclass('academy.attendance_records') IS NOT NULL,
		    to_regprocedure('academy.enforce_attendance_join()') IS NOT NULL,
		    to_regprocedure('academy.enforce_attendance_update()') IS NOT NULL,
		    to_regprocedure('academy.prevent_attendance_delete()') IS NOT NULL,
		    to_regprocedure('academy.prevent_attended_session_reschedule()') IS NOT NULL`,
	).Scan(&records, &joinFunction, &updateFunction, &deleteFunction, &rescheduleFunction); err != nil {
		t.Fatalf("query Academy attendance storage: %v", err)
	}
	if records != want || joinFunction != want || updateFunction != want || deleteFunction != want || rescheduleFunction != want {
		t.Fatalf("Academy attendance exists = records:%t join:%t update:%t delete:%t reschedule:%t, want %t", records, joinFunction, updateFunction, deleteFunction, rescheduleFunction, want)
	}
}

func assertAcademyClassSessions(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var sessions, reschedules, recordings, scopeFunction, updateFunction bool
	var rescheduleFunction, recordingFunction, historyFunction bool
	if err := database.QueryRow(ctx, `
		SELECT
		    to_regclass('academy.class_sessions') IS NOT NULL,
		    to_regclass('academy.class_session_reschedules') IS NOT NULL,
		    to_regclass('academy.class_session_recordings') IS NOT NULL,
		    to_regprocedure('academy.enforce_class_session_scope()') IS NOT NULL,
		    to_regprocedure('academy.enforce_class_session_update()') IS NOT NULL,
		    to_regprocedure('academy.enforce_class_session_reschedule()') IS NOT NULL,
		    to_regprocedure('academy.enforce_session_recording_publication()') IS NOT NULL,
		    to_regprocedure('academy.prevent_class_session_history_mutation()') IS NOT NULL`,
	).Scan(&sessions, &reschedules, &recordings, &scopeFunction, &updateFunction, &rescheduleFunction, &recordingFunction, &historyFunction); err != nil {
		t.Fatalf("query Academy class-session storage: %v", err)
	}
	if sessions != want || reschedules != want || recordings != want || scopeFunction != want || updateFunction != want || rescheduleFunction != want || recordingFunction != want || historyFunction != want {
		t.Fatalf("Academy class sessions exist = sessions:%t reschedules:%t recordings:%t scope:%t update:%t reschedule:%t recording:%t history:%t, want %t", sessions, reschedules, recordings, scopeFunction, updateFunction, rescheduleFunction, recordingFunction, historyFunction, want)
	}
}

func assertAcademyCurriculumContent(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
	want bool,
) {
	t.Helper()
	var weeks, materials, editFunction, requiredFunction bool
	if err := database.QueryRow(ctx, `
		SELECT
		    to_regclass('academy.curriculum_weeks') IS NOT NULL,
		    to_regclass('academy.curriculum_materials') IS NOT NULL,
		    to_regprocedure('academy.enforce_curriculum_content_editable()') IS NOT NULL,
		    to_regprocedure('academy.enforce_curriculum_content_required()') IS NOT NULL`,
	).Scan(&weeks, &materials, &editFunction, &requiredFunction); err != nil {
		t.Fatalf("query Academy curriculum-content storage: %v", err)
	}
	if weeks != want || materials != want || editFunction != want || requiredFunction != want {
		t.Fatalf(
			"Academy curriculum content exists = weeks:%t materials:%t editable:%t required:%t, want %t",
			weeks, materials, editFunction, requiredFunction, want,
		)
	}
}

func assertIdentityPasswordSetup(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var tableExists, indexExists bool
	if err := database.QueryRow(ctx, `
		SELECT to_regclass('auth.password_setups') IS NOT NULL,
		       to_regclass('auth.idx_password_setups_user') IS NOT NULL`,
	).Scan(&tableExists, &indexExists); err != nil {
		t.Fatalf("query Identity password-setup storage: %v", err)
	}
	if tableExists != want || indexExists != want {
		t.Fatalf(
			"Identity password-setup storage exists = table:%t index:%t, want %t",
			tableExists, indexExists, want,
		)
	}
	if !want {
		return
	}
	var passwordResetFixtureExists bool
	if err := database.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1 FROM auth.one_time_secrets WHERE id = $1::uuid
		)`, testOneTimeSecretID,
	).Scan(&passwordResetFixtureExists); err != nil {
		t.Fatalf("query password-reset purpose-binding fixture: %v", err)
	}
	if !passwordResetFixtureExists {
		return
	}

	_, err := database.Exec(ctx, `
		INSERT INTO auth.password_setups (
		    one_time_secret_id, user_id, normalized_email, created_at
		)
		SELECT ots.id, ots.user_id, u.normalized_email, ots.created_at
		FROM auth.one_time_secrets AS ots
		JOIN auth.users AS u ON u.id = ots.user_id
		WHERE ots.id = $1::uuid`, testOneTimeSecretID)
	assertPostgreSQLCode(
		t, err, "23503", "password-reset secret used as password setup",
	)
}

func assertIdentityApplicantSessions(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var sessionsExist, tokensExist bool
	if err := database.QueryRow(ctx, `
		SELECT to_regclass('auth.applicant_sessions') IS NOT NULL,
		       to_regclass('auth.applicant_access_tokens') IS NOT NULL`).Scan(&sessionsExist, &tokensExist); err != nil {
		t.Fatalf("query Identity applicant-access tables: %v", err)
	}
	if sessionsExist != want || tokensExist != want {
		t.Fatalf("Identity applicant-access tables exist = sessions:%t tokens:%t, want %t", sessionsExist, tokensExist, want)
	}
}

func assertAcademyCourseTuition(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var exists bool
	if err := database.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1 FROM information_schema.columns
		    WHERE table_schema = 'academy' AND table_name = 'courses'
		      AND column_name = 'tuition_amount_minor'
		)`).Scan(&exists); err != nil {
		t.Fatalf("query Academy course tuition column: %v", err)
	}
	if exists != want {
		t.Fatalf("Academy course tuition column exists = %t, want %t", exists, want)
	}
}

func assertIdentityStudentRole(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
	want bool,
) {
	t.Helper()
	var exists bool
	if err := database.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1 FROM auth.roles
		    WHERE id = '00000000-0000-4000-8000-000000000011'::uuid
		      AND role_key = 'academy.student'
		      AND name = 'Academy student'
		      AND system = TRUE
		)`,
	).Scan(&exists); err != nil {
		t.Fatalf("query Identity student role: %v", err)
	}
	if exists != want {
		t.Fatalf("Identity student role exists = %t, want %t", exists, want)
	}
}

func assertAcademySelfServiceEnrollment(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var profiles, reservations bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('academy.application_profiles') IS NOT NULL, to_regclass('academy.seat_reservations') IS NOT NULL`).Scan(&profiles, &reservations); err != nil {
		t.Fatalf("query Academy self-service enrollment storage: %v", err)
	}
	if profiles != want || reservations != want {
		t.Errorf("Academy self-service storage profiles/reservations = %t/%t, want %t", profiles, reservations, want)
	}
}

func assertAcademyApplicationUniqueness(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
	want bool,
) {
	t.Helper()
	var exists bool
	if err := database.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1
		    FROM pg_constraint
		    WHERE connamespace = 'academy'::regnamespace
		      AND conname = 'applications_course_applicant_key'
		      AND contype = 'u'
		)`).Scan(&exists); err != nil {
		t.Fatalf("query Academy application uniqueness constraint: %v", err)
	}
	if exists != want {
		t.Errorf("Academy application uniqueness exists = %t, want %t", exists, want)
	}
}

func assertRecoveryStorage(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	wantTables := []string{"email_verifications", "password_resets"}
	rows, err := database.Query(ctx, `
		SELECT table_name
		FROM information_schema.tables
		WHERE table_schema = 'auth'
		  AND table_name = ANY($1)
		ORDER BY table_name`, wantTables)
	if err != nil {
		t.Fatalf("query recovery tables: %v", err)
	}
	gotTables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect recovery tables: %v", err)
	}
	if !slices.Equal(gotTables, wantTables) {
		t.Errorf("recovery tables = %v, want %v", gotTables, wantTables)
	}

	wantIndexes := []string{
		"idx_email_verifications_user",
		"idx_password_resets_credential",
		"uq_one_time_secrets_active_user_purpose",
	}
	rows, err = database.Query(ctx, `
		SELECT indexname
		FROM pg_indexes
		WHERE schemaname = 'auth' AND indexname = ANY($1)
		ORDER BY indexname`, wantIndexes)
	if err != nil {
		t.Fatalf("query recovery indexes: %v", err)
	}
	gotIndexes, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect recovery indexes: %v", err)
	}
	if !slices.Equal(gotIndexes, wantIndexes) {
		t.Errorf("recovery indexes = %v, want %v", gotIndexes, wantIndexes)
	}
}

func assertRecoveryRolledBack(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	var passwordResets, emailVerifications, activeSecretIndex bool
	if err := database.QueryRow(ctx, `
		SELECT
		    to_regclass('auth.password_resets') IS NOT NULL,
		    to_regclass('auth.email_verifications') IS NOT NULL,
		    to_regclass('auth.uq_one_time_secrets_active_user_purpose') IS NOT NULL`,
	).Scan(&passwordResets, &emailVerifications, &activeSecretIndex); err != nil {
		t.Fatalf("query rolled-back recovery storage: %v", err)
	}
	if passwordResets || emailVerifications || activeSecretIndex {
		t.Errorf(
			"recovery storage remains after rollback: password=%t email=%t index=%t",
			passwordResets, emailVerifications, activeSecretIndex,
		)
	}
}

func assertRecoveryPurposeBinding(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	_, err := database.Exec(ctx, `
		INSERT INTO auth.email_verifications (
		    one_time_secret_id, user_id, normalized_email, created_at
		)
		SELECT ots.id, ots.user_id, u.normalized_email, ots.created_at
		FROM auth.one_time_secrets AS ots
		JOIN auth.users AS u ON u.id = ots.user_id
		WHERE ots.id = $1::uuid`, testOneTimeSecretID)
	assertPostgreSQLCode(
		t, err, "23503", "password-reset secret used as email verification",
	)
}

func assertInvitationStorage(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	var tableExists bool
	if err := database.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1
		    FROM information_schema.tables
		    WHERE table_schema = 'auth'
		      AND table_name = 'invitations'
		      AND table_type = 'BASE TABLE'
		)`,
	).Scan(&tableExists); err != nil {
		t.Fatalf("query invitation table: %v", err)
	}
	if !tableExists {
		t.Error("auth.invitations does not exist")
	}

	wantIndexes := []string{"idx_invitations_invited_by", "idx_invitations_role"}
	rows, err := database.Query(ctx, `
		SELECT indexname
		FROM pg_indexes
		WHERE schemaname = 'auth' AND indexname = ANY($1)
		ORDER BY indexname`, wantIndexes)
	if err != nil {
		t.Fatalf("query invitation indexes: %v", err)
	}
	gotIndexes, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect invitation indexes: %v", err)
	}
	if !slices.Equal(gotIndexes, wantIndexes) {
		t.Errorf("invitation indexes = %v, want %v", gotIndexes, wantIndexes)
	}
}

func assertInvitationRolledBack(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	var tableExists bool
	if err := database.QueryRow(ctx, `
		SELECT to_regclass('auth.invitations') IS NOT NULL`,
	).Scan(&tableExists); err != nil {
		t.Fatalf("query rolled-back invitation table: %v", err)
	}
	if tableExists {
		t.Error("auth.invitations remains after rolling back migration 3")
	}
}

func assertInvitationPurposeBinding(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()
	_, err := database.Exec(ctx, `
		INSERT INTO auth.invitations (
		    one_time_secret_id, role_id, invited_by, created_at
		)
		SELECT ots.id, $2::uuid, $3::uuid, ots.created_at
		FROM auth.one_time_secrets AS ots
		WHERE ots.id = $1::uuid`,
		testOneTimeSecretID,
		testRoleID,
		testIdentityUserID,
	)
	assertPostgreSQLCode(
		t,
		err,
		"23503",
		"password-reset secret used as invitation",
	)
}

func runMigration(
	t *testing.T,
	ctx context.Context,
	engine *migration.Engine,
	command migration.Command,
) migration.State {
	t.Helper()

	state, err := engine.Run(ctx, command)
	if err != nil {
		t.Fatalf("run %s migration: %v", command.Direction, err)
	}
	return state
}

func assertState(
	t *testing.T,
	got migration.State,
	want migration.State,
) {
	t.Helper()

	if got != want {
		t.Fatalf("migration state = %+v, want %+v", got, want)
	}
}

func assertSchemas(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()

	want := []string{
		"academy",
		"admin",
		"auth",
		"billing",
		"consulting",
		"content",
		"shared",
	}
	rows, err := database.Query(
		ctx,
		`SELECT schema_name
		 FROM information_schema.schemata
		 WHERE schema_name = ANY($1)
		 ORDER BY schema_name`,
		want,
	)
	if err != nil {
		t.Fatalf("query domain schemas: %v", err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect domain schemas: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("domain schemas = %v, want %v", got, want)
	}
}

func assertOutboxTable(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()

	var columnCount int
	if err := database.QueryRow(
		ctx,
		`SELECT COUNT(*)
		 FROM information_schema.columns
		 WHERE table_schema = 'shared'
		   AND table_name = 'outbox_events'`,
	).Scan(&columnCount); err != nil {
		t.Fatalf("count outbox columns: %v", err)
	}
	if columnCount != 16 {
		t.Errorf("outbox column count = %d, want 16", columnCount)
	}

	rows, err := database.Query(
		ctx,
		`SELECT indexname
		 FROM pg_indexes
		 WHERE schemaname = 'shared'
		   AND tablename = 'outbox_events'
		 ORDER BY indexname`,
	)
	if err != nil {
		t.Fatalf("query outbox indexes: %v", err)
	}
	gotIndexes, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect outbox indexes: %v", err)
	}
	wantIndexes := []string{
		"idx_outbox_events_failed",
		"idx_outbox_events_pending",
		"outbox_events_pkey",
	}
	if !slices.Equal(gotIndexes, wantIndexes) {
		t.Errorf("outbox indexes = %v, want %v", gotIndexes, wantIndexes)
	}
}

func assertOutboxConstraints(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()

	var (
		id       string
		status   string
		attempts int
	)
	err := database.QueryRow(
		ctx,
		`INSERT INTO shared.outbox_events (
		    event_type,
		    event_version,
		    source,
		    subject,
		    payload,
		    occurred_at
		 ) VALUES ($1, $2, $3, $4, $5::jsonb, NOW())
		 RETURNING id::text, status, attempts`,
		"platform.migration.validated",
		1,
		"migration-test",
		"fnd-004",
		`{"validated":true}`,
	).Scan(&id, &status, &attempts)
	if err != nil {
		t.Fatalf("insert valid outbox event: %v", err)
	}
	if id == "" || status != "pending" || attempts != 0 {
		t.Errorf(
			"outbox defaults = id:%q status:%q attempts:%d",
			id,
			status,
			attempts,
		)
	}

	_, err = database.Exec(
		ctx,
		`INSERT INTO shared.outbox_events (
		    event_type,
		    event_version,
		    source,
		    subject,
		    payload,
		    status,
		    occurred_at
		 ) VALUES ($1, $2, $3, $4, $5::jsonb, $6, NOW())`,
		"platform.migration.invalid",
		1,
		"migration-test",
		"fnd-004",
		`{}`,
		"unknown",
	)
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) || pgError.Code != "23514" {
		t.Errorf("invalid outbox status error = %v, want check violation", err)
	}
}

func assertRolledBack(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()

	var domainSchemaCount int
	if err := database.QueryRow(
		ctx,
		`SELECT COUNT(*)
		 FROM information_schema.schemata
		 WHERE schema_name = ANY($1)`,
		[]string{
			"academy",
			"admin",
			"auth",
			"billing",
			"consulting",
			"content",
			"shared",
		},
	).Scan(&domainSchemaCount); err != nil {
		t.Fatalf("count domain schemas after rollback: %v", err)
	}
	if domainSchemaCount != 0 {
		t.Errorf(
			"domain schema count after rollback = %d, want 0",
			domainSchemaCount,
		)
	}

	var outboxTable *string
	if err := database.QueryRow(
		ctx,
		"SELECT to_regclass('shared.outbox_events')::text",
	).Scan(&outboxTable); err != nil {
		t.Fatalf("inspect outbox table after rollback: %v", err)
	}
	if outboxTable != nil {
		t.Errorf("outbox table after rollback = %q, want absent", *outboxTable)
	}
}

func assertAcademyAdminRolesAndPermissions(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
	want bool,
) {
	t.Helper()
	var adminRoleExists, instructorRoleExists bool
	if err := database.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM auth.roles WHERE role_key = 'platform.admin'),
			EXISTS (SELECT 1 FROM auth.roles WHERE role_key = 'academy.instructor')
	`).Scan(&adminRoleExists, &instructorRoleExists); err != nil {
		t.Fatalf("query Academy admin roles: %v", err)
	}
	if (adminRoleExists && instructorRoleExists) != want {
		t.Errorf("Academy admin roles exist = (%t, %t), want %t", adminRoleExists, instructorRoleExists, want)
	}

	var permCount int
	if err := database.QueryRow(ctx, `
		SELECT COUNT(*) FROM auth.permissions
		WHERE permission_key IN (
			'identity.admin.invite',
			'academy.instructor.invite',
			'academy.cohort.administer',
			'academy.course.administer',
			'academy.enrollment.administer',
			'academy.curriculum.manage',
			'academy.curriculum.review',
			'academy.session.manage',
			'academy.assignment.manage',
			'academy.lab.manage',
			'academy.discussion.moderate'
		)
	`).Scan(&permCount); err != nil {
		t.Fatalf("query Academy admin permissions: %v", err)
	}
	if want && permCount != 11 {
		t.Errorf("Academy admin permissions count = %d, want 11", permCount)
	} else if !want && permCount != 0 {
		t.Errorf("Academy admin permissions count when rolled back = %d, want 0", permCount)
	}
}
