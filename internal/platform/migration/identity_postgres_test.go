package migration_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	testIdentityUserID     = "11111111-1111-4111-8111-111111111111"
	testSecondUserID       = "12121212-1212-4121-8121-121212121212"
	testCredentialID       = "22222222-2222-4222-8222-222222222222"
	testSecondCredentialID = "23232323-2323-4232-8232-232323232323"
	testRoleID             = "33333333-3333-4333-8333-333333333333"
	testPermissionID       = "44444444-4444-4444-8444-444444444444"
	testRoleAssignmentID   = "55555555-5555-4555-8555-555555555555"
	testSessionFamilyID    = "66666666-6666-4666-8666-666666666666"
	testSessionID          = "77777777-7777-4777-8777-777777777777"
	testOneTimeSecretID    = "88888888-8888-4888-8888-888888888888"
)

func assertIdentityTables(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()

	wantTables := []string{
		"credentials",
		"one_time_secrets",
		"permissions",
		"role_assignments",
		"role_permissions",
		"roles",
		"session_families",
		"sessions",
		"users",
	}
	var invitationExists bool
	if err := database.QueryRow(
		ctx,
		`SELECT to_regclass('auth.invitations') IS NOT NULL`,
	).Scan(&invitationExists); err != nil {
		t.Fatalf("query invitation table presence: %v", err)
	}
	if invitationExists {
		wantTables = append(wantTables, "invitations")
		slices.Sort(wantTables)
	}
	var recoveryExists bool
	if err := database.QueryRow(
		ctx,
		`SELECT to_regclass('auth.password_resets') IS NOT NULL`,
	).Scan(&recoveryExists); err != nil {
		t.Fatalf("query recovery table presence: %v", err)
	}
	if recoveryExists {
		wantTables = append(wantTables, "email_verifications", "password_resets")
		slices.Sort(wantTables)
	}
	var applicantSessionsExist bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('auth.applicant_sessions') IS NOT NULL`).Scan(&applicantSessionsExist); err != nil {
		t.Fatalf("query applicant-session table presence: %v", err)
	}
	if applicantSessionsExist {
		wantTables = append(wantTables, "applicant_sessions")
		slices.Sort(wantTables)
	}
	var applicantAccessTokensExist bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('auth.applicant_access_tokens') IS NOT NULL`).Scan(&applicantAccessTokensExist); err != nil {
		t.Fatalf("query applicant-access token table presence: %v", err)
	}
	if applicantAccessTokensExist {
		wantTables = append(wantTables, "applicant_access_tokens")
		slices.Sort(wantTables)
	}
	var passwordSetupsExist bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('auth.password_setups') IS NOT NULL`).Scan(&passwordSetupsExist); err != nil {
		t.Fatalf("query password-setup table presence: %v", err)
	}
	if passwordSetupsExist {
		wantTables = append(wantTables, "password_setups")
		slices.Sort(wantTables)
	}
	var staffApplicationAccessExists bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('auth.staff_application_access_grants') IS NOT NULL`).Scan(&staffApplicationAccessExists); err != nil {
		t.Fatalf("query staff application-access table presence: %v", err)
	}
	if staffApplicationAccessExists {
		wantTables = append(wantTables, "staff_application_access_grants")
		slices.Sort(wantTables)
	}
	var legacyImportReceiptsExist bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('auth.legacy_import_receipts') IS NOT NULL`).Scan(&legacyImportReceiptsExist); err != nil {
		t.Fatalf("query legacy import receipt table presence: %v", err)
	}
	if legacyImportReceiptsExist {
		wantTables = append(wantTables, "legacy_import_receipts")
		slices.Sort(wantTables)
	}
	var legacyRoleReceiptsExist bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('auth.legacy_role_import_receipts') IS NOT NULL`).Scan(&legacyRoleReceiptsExist); err != nil {
		t.Fatal(err)
	}
	if legacyRoleReceiptsExist {
		wantTables = append(wantTables, "legacy_role_import_receipts")
		slices.Sort(wantTables)
	}
	rows, err := database.Query(
		ctx,
		`SELECT table_name
		 FROM information_schema.tables
		 WHERE table_schema = 'auth'
		   AND table_type = 'BASE TABLE'
		 ORDER BY table_name`,
	)
	if err != nil {
		t.Fatalf("query Identity tables: %v", err)
	}
	gotTables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect Identity tables: %v", err)
	}
	if !slices.Equal(gotTables, wantTables) {
		t.Errorf("Identity tables = %v, want %v", gotTables, wantTables)
	}
	assertIdentityColumnShapes(t, ctx, database)

	wantIndexes := []string{
		"idx_credentials_user",
		"idx_one_time_secrets_active_expiry",
		"idx_one_time_secrets_user_purpose_active",
		"idx_role_assignments_user_active",
		"idx_role_permissions_permission",
		"idx_session_families_user_status",
		"idx_sessions_active_expiry",
		"idx_sessions_family_status",
		"idx_sessions_user_status",
		"idx_users_status",
		"uq_credentials_active_password_per_user",
		"uq_role_assignments_unrevoked_user_role",
	}
	if recoveryExists {
		wantIndexes = append(
			wantIndexes,
			"idx_email_verifications_user",
			"idx_password_resets_credential",
			"uq_one_time_secrets_active_user_purpose",
		)
	}
	if passwordSetupsExist {
		wantIndexes = append(wantIndexes, "idx_password_setups_user")
	}
	rows, err = database.Query(
		ctx,
		`SELECT indexname
		 FROM pg_indexes
		 WHERE schemaname = 'auth'
		   AND indexname = ANY($1)
		 ORDER BY indexname`,
		wantIndexes,
	)
	if err != nil {
		t.Fatalf("query Identity indexes: %v", err)
	}
	gotIndexes, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect Identity indexes: %v", err)
	}
	slices.Sort(wantIndexes)
	if !slices.Equal(gotIndexes, wantIndexes) {
		t.Errorf("Identity indexes = %v, want %v", gotIndexes, wantIndexes)
	}
}

type identityColumnShape struct {
	TableName  string
	ColumnName string
	DataType   string
	Nullable   string
}

func assertIdentityColumnShapes(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()

	want := []identityColumnShape{
		{
			TableName:  "credentials",
			ColumnName: "password_hash",
			DataType:   "text",
			Nullable:   "NO",
		},
		{
			TableName:  "one_time_secrets",
			ColumnName: "secret_digest",
			DataType:   "bytea",
			Nullable:   "NO",
		},
		{
			TableName:  "role_assignments",
			ColumnName: "granted_by",
			DataType:   "uuid",
			Nullable:   "YES",
		},
		{
			TableName:  "sessions",
			ColumnName: "client_ip",
			DataType:   "inet",
			Nullable:   "YES",
		},
		{
			TableName:  "sessions",
			ColumnName: "secret_digest",
			DataType:   "bytea",
			Nullable:   "NO",
		},
		{
			TableName:  "users",
			ColumnName: "normalized_email",
			DataType:   "text",
			Nullable:   "NO",
		},
	}
	rows, err := database.Query(
		ctx,
		`SELECT table_name, column_name, data_type, is_nullable
		 FROM information_schema.columns
		 WHERE table_schema = 'auth'
		   AND (table_name, column_name) IN (
		       ('credentials', 'password_hash'),
		       ('one_time_secrets', 'secret_digest'),
		       ('role_assignments', 'granted_by'),
		       ('sessions', 'client_ip'),
		       ('sessions', 'secret_digest'),
		       ('users', 'normalized_email')
		   )
		 ORDER BY table_name, column_name`,
	)
	if err != nil {
		t.Fatalf("query Identity column shapes: %v", err)
	}
	got, err := pgx.CollectRows(
		rows,
		pgx.RowToStructByPos[identityColumnShape],
	)
	if err != nil {
		t.Fatalf("collect Identity column shapes: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("Identity column shapes = %v, want %v", got, want)
	}
}

func assertIdentityConstraints(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()

	var userStatus string
	err := database.QueryRow(
		ctx,
		`INSERT INTO auth.users (id, email, normalized_email)
		 VALUES ($1::uuid, 'Admin@Example.com', 'admin@example.com')
		 RETURNING status`,
		testIdentityUserID,
	).Scan(&userStatus)
	if err != nil {
		t.Fatalf("insert valid Identity user: %v", err)
	}
	if userStatus != "pending" {
		t.Errorf("user default status = %q, want pending", userStatus)
	}

	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.users (email, normalized_email)
		 VALUES ('admin@example.com', 'admin@example.com')`,
	)
	assertPostgreSQLCode(t, err, "23505", "duplicate normalized email")

	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.users (email, normalized_email, status)
		 VALUES ('other@example.com', 'other@example.com', 'unknown')`,
	)
	assertPostgreSQLCode(t, err, "23514", "invalid user status")

	var credentialStatus string
	err = database.QueryRow(
		ctx,
		`INSERT INTO auth.credentials (
		    id, user_id, password_algorithm, password_hash
		 ) VALUES ($1::uuid, $2::uuid, 'argon2id', $3)
		 RETURNING status`,
		testCredentialID,
		testIdentityUserID,
		`$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA`,
	).Scan(&credentialStatus)
	if err != nil {
		t.Fatalf("insert valid credential: %v", err)
	}
	if credentialStatus != "active" {
		t.Errorf("credential default status = %q, want active", credentialStatus)
	}

	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.credentials (
		    user_id, password_algorithm, password_hash
		 ) VALUES ($1::uuid, 'argon2id', $2)`,
		testIdentityUserID,
		`$argon2id$v=19$m=19456,t=2,p=1$b3RoZXI$aGFzaA`,
	)
	assertPostgreSQLCode(t, err, "23505", "duplicate active password")

	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.credentials (
		    user_id,
		    password_algorithm,
		    password_hash,
		    status,
		    revoked_at
		 ) VALUES ($1::uuid, 'bcrypt', $2, 'revoked', NOW())`,
		testIdentityUserID,
		`$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA`,
	)
	assertPostgreSQLCode(t, err, "23514", "credential hash algorithm mismatch")

	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.credentials (
		    user_id, password_algorithm, password_hash, status
		 ) VALUES ($1::uuid, 'argon2id', $2, 'revoked')`,
		testIdentityUserID,
		`$argon2id$v=19$m=19456,t=2,p=1$cmV2b2tlZA$aGFzaA`,
	)
	assertPostgreSQLCode(t, err, "23514", "revoked credential without timestamp")

	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.roles (id, role_key, name)
		 VALUES ($1::uuid, 'academy.instructor', 'Academy instructor')`,
		testRoleID,
	)
	if err != nil {
		t.Fatalf("insert valid role: %v", err)
	}
	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.permissions (id, permission_key, name)
		 VALUES ($1::uuid, 'academy.course.manage', 'Manage courses')`,
		testPermissionID,
	)
	if err != nil {
		t.Fatalf("insert valid permission: %v", err)
	}
	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.role_permissions (role_id, permission_id)
		 VALUES ($1::uuid, $2::uuid)`,
		testRoleID,
		testPermissionID,
	)
	if err != nil {
		t.Fatalf("insert valid role permission: %v", err)
	}
	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.role_assignments (id, user_id, role_id)
		 VALUES ($1::uuid, $2::uuid, $3::uuid)`,
		testRoleAssignmentID,
		testIdentityUserID,
		testRoleID,
	)
	if err != nil {
		t.Fatalf("insert valid role assignment: %v", err)
	}
	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.role_assignments (user_id, role_id)
		 VALUES ($1::uuid, $2::uuid)`,
		testIdentityUserID,
		testRoleID,
	)
	assertPostgreSQLCode(t, err, "23505", "duplicate unrevoked role assignment")

	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.session_families (id, user_id)
		 VALUES ($1::uuid, $2::uuid)`,
		testSessionFamilyID,
		testIdentityUserID,
	)
	if err != nil {
		t.Fatalf("insert valid session family: %v", err)
	}
	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.session_families (user_id, status)
		 VALUES ($1::uuid, 'revoked')`,
		testIdentityUserID,
	)
	assertPostgreSQLCode(t, err, "23514", "revoked session family without metadata")

	var sessionStatus string
	err = database.QueryRow(
		ctx,
		`INSERT INTO auth.sessions (
		    id,
		    family_id,
		    user_id,
		    authenticated_by,
		    secret_digest,
		    csrf_secret_digest,
		    client_ip,
		    idle_expires_at,
		    absolute_expires_at
		 ) VALUES (
		    $1::uuid,
		    $2::uuid,
		    $3::uuid,
		    $4::uuid,
		    DECODE(REPEAT('01', 32), 'hex'),
		    DECODE(REPEAT('02', 32), 'hex'),
		    '192.0.2.10'::inet,
		    NOW() + INTERVAL '30 minutes',
		    NOW() + INTERVAL '12 hours'
		 ) RETURNING status`,
		testSessionID,
		testSessionFamilyID,
		testIdentityUserID,
		testCredentialID,
	).Scan(&sessionStatus)
	if err != nil {
		t.Fatalf("insert valid session: %v", err)
	}
	if sessionStatus != "active" {
		t.Errorf("session default status = %q, want active", sessionStatus)
	}

	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.sessions (
		    family_id,
		    user_id,
		    authenticated_by,
		    secret_digest,
		    csrf_secret_digest,
		    idle_expires_at,
		    absolute_expires_at
		 ) VALUES (
		    $1::uuid,
		    $2::uuid,
		    $3::uuid,
		    DECODE(REPEAT('03', 32), 'hex'),
		    DECODE(REPEAT('03', 32), 'hex'),
		    NOW() + INTERVAL '30 minutes',
		    NOW() + INTERVAL '12 hours'
		 )`,
		testSessionFamilyID,
		testIdentityUserID,
		testCredentialID,
	)
	assertPostgreSQLCode(t, err, "23514", "matching session and CSRF digests")

	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.sessions (
		    family_id,
		    user_id,
		    authenticated_by,
		    secret_digest,
		    csrf_secret_digest,
		    idle_expires_at,
		    absolute_expires_at
		 ) VALUES (
		    $1::uuid,
		    $2::uuid,
		    $3::uuid,
		    DECODE('08', 'hex'),
		    DECODE(REPEAT('09', 32), 'hex'),
		    NOW() + INTERVAL '30 minutes',
		    NOW() + INTERVAL '12 hours'
		 )`,
		testSessionFamilyID,
		testIdentityUserID,
		testCredentialID,
	)
	assertPostgreSQLCode(t, err, "23514", "short session digest")

	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.sessions (
		    family_id,
		    user_id,
		    authenticated_by,
		    secret_digest,
		    csrf_secret_digest,
		    idle_expires_at,
		    absolute_expires_at,
		    status
		 ) VALUES (
		    $1::uuid,
		    $2::uuid,
		    $3::uuid,
		    DECODE(REPEAT('0a', 32), 'hex'),
		    DECODE(REPEAT('0b', 32), 'hex'),
		    NOW() + INTERVAL '30 minutes',
		    NOW() + INTERVAL '12 hours',
		    'revoked'
		 )`,
		testSessionFamilyID,
		testIdentityUserID,
		testCredentialID,
	)
	assertPostgreSQLCode(t, err, "23514", "revoked session without metadata")

	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.users (id, email, normalized_email)
		 VALUES ($1::uuid, 'student@example.com', 'student@example.com')`,
		testSecondUserID,
	)
	if err != nil {
		t.Fatalf("insert second user: %v", err)
	}
	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.credentials (
		    id, user_id, password_algorithm, password_hash
		 ) VALUES ($1::uuid, $2::uuid, 'bcrypt', $3)`,
		testSecondCredentialID,
		testSecondUserID,
		`$2a$10$012345678901234567890u012345678901234567890123456789012`,
	)
	if err != nil {
		t.Fatalf("insert second credential: %v", err)
	}
	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.sessions (
		    family_id,
		    user_id,
		    authenticated_by,
		    secret_digest,
		    csrf_secret_digest,
		    idle_expires_at,
		    absolute_expires_at
		 ) VALUES (
		    $1::uuid,
		    $2::uuid,
		    $3::uuid,
		    DECODE(REPEAT('04', 32), 'hex'),
		    DECODE(REPEAT('05', 32), 'hex'),
		    NOW() + INTERVAL '30 minutes',
		    NOW() + INTERVAL '12 hours'
		 )`,
		testSessionFamilyID,
		testSecondUserID,
		testSecondCredentialID,
	)
	assertPostgreSQLCode(t, err, "23503", "session family user mismatch")

	var oneTimeStatus string
	err = database.QueryRow(
		ctx,
		`INSERT INTO auth.one_time_secrets (
		    id, user_id, purpose, secret_digest, expires_at
		 ) VALUES (
		    $1::uuid,
		    $2::uuid,
		    'password_reset',
		    DECODE(REPEAT('06', 32), 'hex'),
		    NOW() + INTERVAL '15 minutes'
		 ) RETURNING status`,
		testOneTimeSecretID,
		testIdentityUserID,
	).Scan(&oneTimeStatus)
	if err != nil {
		t.Fatalf("insert valid one-time secret: %v", err)
	}
	if oneTimeStatus != "active" {
		t.Errorf("one-time secret default status = %q, want active", oneTimeStatus)
	}

	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.one_time_secrets (
		    user_id,
		    purpose,
		    secret_digest,
		    status,
		    consumed_at,
		    expires_at,
		    updated_at
		 ) VALUES (
		    $1::uuid,
		    'email_verification',
		    DECODE(REPEAT('07', 32), 'hex'),
		    'consumed',
		    NOW() + INTERVAL '15 minutes',
		    NOW() + INTERVAL '15 minutes',
		    NOW() + INTERVAL '15 minutes'
		 )`,
		testIdentityUserID,
	)
	assertPostgreSQLCode(t, err, "23514", "one-time secret consumed at expiry")

	_, err = database.Exec(
		ctx,
		`INSERT INTO auth.one_time_secrets (
		    user_id,
		    purpose,
		    secret_digest,
		    status,
		    expires_at
		 ) VALUES (
		    $1::uuid,
		    'invitation',
		    DECODE(REPEAT('0c', 32), 'hex'),
		    'consumed',
		    NOW() + INTERVAL '15 minutes'
		 )`,
		testIdentityUserID,
	)
	assertPostgreSQLCode(t, err, "23514", "consumed one-time secret without timestamp")

	_, err = database.Exec(
		ctx,
		`DELETE FROM auth.users WHERE id = $1::uuid`,
		testIdentityUserID,
	)
	assertPostgreSQLCode(t, err, "23503", "restricted user deletion")
}

func assertIdentityRolledBack(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()

	var tableCount int
	if err := database.QueryRow(
		ctx,
		`SELECT COUNT(*)
		 FROM information_schema.tables
		 WHERE table_schema = 'auth'
		   AND table_type = 'BASE TABLE'`,
	).Scan(&tableCount); err != nil {
		t.Fatalf("count Identity tables after rollback: %v", err)
	}
	if tableCount != 0 {
		t.Errorf("Identity table count after rollback = %d, want 0", tableCount)
	}

	var authSchemaExists bool
	if err := database.QueryRow(
		ctx,
		`SELECT EXISTS (
		    SELECT 1
		    FROM information_schema.schemata
		    WHERE schema_name = 'auth'
		 )`,
	).Scan(&authSchemaExists); err != nil {
		t.Fatalf("inspect auth schema after Identity rollback: %v", err)
	}
	if !authSchemaExists {
		t.Error("auth schema was removed by Identity-only rollback")
	}
}

func assertPostgreSQLCode(
	t *testing.T,
	err error,
	wantCode string,
	operation string,
) {
	t.Helper()

	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) || pgError.Code != wantCode {
		t.Errorf("%s error = %v, want PostgreSQL code %s", operation, err, wantCode)
	}
}
