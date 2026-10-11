package v1import

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The CI fixture matches the pinned column inventory; full V1 SQL migration
// materialization is a separate manual rehearsal, not claimed by this fixture.
func newSourceFixture(t *testing.T) *integration.PostgreSQL {
	t.Helper()
	if directory := os.Getenv("KYBERN_V1_TEST_MIGRATIONS_DIR"); directory != "" {
		return integration.NewPostgreSQL(t, integration.WithMigrations(os.DirFS(directory)))
	}
	source := integration.NewPostgreSQL(t)
	pool := source.OpenPool(t)
	ctx := t.Context()
	for table, columns := range sourceManifest().Tables {
		definitions := make([]string, 0, len(columns))
		for _, column := range columns {
			kind := "TEXT"
			if table == "contacts" && column == "created_at" {
				kind = "TIMESTAMPTZ"
			}
			if table == "cohort_applications" && column == "created_at" || table == "waitlist" && column == "joined_at" {
				kind = "TIMESTAMPTZ"
			}
			if (table == "users" || table == "students" || table == "cohorts" || table == "assignments") && column == "created_at" {
				kind = "TIMESTAMPTZ"
			}
			if table == "cohort_weeks" && (column == "created_at" || column == "updated_at" || column == "assignment_due_date") {
				kind = "TIMESTAMPTZ"
			}
			if (table == "users" || table == "students") && column == "is_first_login" {
				kind = "BOOLEAN"
			}
			if table == "contacts" && column == "id" {
				kind = "TEXT PRIMARY KEY"
			}
			definitions = append(definitions, pgx.Identifier{column}.Sanitize()+" "+kind)
		}
		if _, err := pool.Exec(ctx, `CREATE TABLE public.`+pgx.Identifier{table}.Sanitize()+` (`+strings.Join(definitions, ",")+`)`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE public.schema_migrations (version BIGINT PRIMARY KEY,dirty BOOLEAN NOT NULL); INSERT INTO public.schema_migrations VALUES (32,false)`); err != nil {
		t.Fatal(err)
	}
	return source
}

func seedActor(t *testing.T, pool *database.Pool, actor string) {
	t.Helper()
	ctx := t.Context()
	role := uuid.NewString()
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO auth.users(id,email,normalized_email,status) VALUES ($1::uuid,'import-review@example.test','import-review@example.test','active')`, []any{actor}},
		{`INSERT INTO auth.roles(id,role_key,name) VALUES ($1::uuid,'migration.reviewer','Migration reviewer')`, []any{role}},
		{`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT $1::uuid,id FROM auth.permissions WHERE permission_key='consulting.lead.manage'`, []any{role}},
		{`INSERT INTO auth.role_assignments(id,user_id,role_id,granted_at) VALUES ($1::uuid,$2::uuid,$3::uuid,NOW()-interval '1 minute')`, []any{uuid.NewString(), actor, role}},
	} {
		if _, err := pool.Exec(ctx, statement.query, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
}

func TestV1ContactsImportAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	sourcePool := source.OpenPool(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	targetPool := target.OpenPool(t)
	config := validConfig()
	config.SourceDatabase = source.Name()
	config.TargetDatabase = target.Name()
	seedActor(t, targetPool, config.ActorID)
	at := config.CutoverAt.Add(-time.Hour).Truncate(time.Microsecond)
	if _, err := sourcePool.Exec(ctx, `INSERT INTO public.contacts(id,first_name,last_name,email,message,created_at) VALUES
		('1',' Ada ',' Lovelace ',' Ada@Example.test ',' Please review our infrastructure. ',$1),
		('2','Grace','Hopper','grace@example.test','We need help with a cloud migration.',$1)`, at); err != nil {
		t.Fatal(err)
	}
	snapshot, err := Inspect(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	config.SourceRows = snapshot.Rows
	config.SourceSHA256 = snapshot.SHA256
	verified := signConfig(t, config)
	assertCounts := func(leads, mappings int) {
		t.Helper()
		var a, b, c int
		if err := targetPool.QueryRow(ctx, `SELECT (SELECT count(*) FROM consulting.leads),(SELECT count(*) FROM shared.legacy_id_mappings),(SELECT count(*) FROM shared.outbox_events)`).Scan(&a, &b, &c); err != nil {
			t.Fatal(err)
		}
		if a != leads || b != mappings || c != 0 {
			t.Fatalf("counts leads/mappings/notifications=%d/%d/%d", a, b, c)
		}
	}
	preview, err := Run(ctx, verified, source.URL(), target.URL(), false)
	if err != nil || preview.Status != "validated" || preview.Validated != 2 {
		t.Fatalf("validate=%+v err=%v", preview, err)
	}
	assertCounts(0, 0)
	// Force the second lead insert to fail after the first lead and map were
	// inserted. The entire stage, including both mappings, must roll back.
	if _, err := targetPool.Exec(ctx, `ALTER TABLE consulting.leads ADD CONSTRAINT test_import_failure CHECK(first_name<>'Grace')`); err != nil {
		t.Fatal(err)
	}
	failed, err := Run(ctx, verified, source.URL(), target.URL(), true)
	if !errors.Is(err, ErrUnavailable) || failed.Inserted != 0 {
		t.Fatalf("forced failure=%+v err=%v", failed, err)
	}
	assertCounts(0, 0)
	if _, err := targetPool.Exec(ctx, `ALTER TABLE consulting.leads DROP CONSTRAINT test_import_failure`); err != nil {
		t.Fatal(err)
	}
	loaded, err := Run(ctx, verified, source.URL(), target.URL(), true)
	if err != nil || loaded.Inserted != 2 || loaded.FullMigrationComplete || loaded.Status != "stage_completed" {
		t.Fatalf("apply=%+v err=%v", loaded, err)
	}
	assertCounts(2, 2)
	var name, email, normalized, role string
	var submitted time.Time
	if err := targetPool.QueryRow(ctx, `SELECT first_name,email,normalized_email,role,submitted_at FROM consulting.leads WHERE first_name='Ada'`).Scan(&name, &email, &normalized, &role, &submitted); err != nil {
		t.Fatal(err)
	}
	if name != "Ada" || email != "Ada@Example.test" || normalized != "ada@example.test" || role != "" || !submitted.Equal(at) {
		t.Fatal("live persisted transformation mismatch")
	}
	// Change legitimate operational state; replay must retain it.
	if _, err := targetPool.Exec(ctx, `UPDATE consulting.leads SET status='contacted',version=2,updated_at=NOW()`); err != nil {
		t.Fatal(err)
	}
	config.RunID = uuid.NewString()
	replayed, err := Run(ctx, signConfig(t, config), source.URL(), target.URL(), true)
	if err != nil || replayed.Replayed != 2 || replayed.Inserted != 0 {
		t.Fatalf("replay=%+v err=%v", replayed, err)
	}
	var contacted int
	if err := targetPool.QueryRow(ctx, `SELECT count(*) FROM consulting.leads WHERE status='contacted' AND version=2`).Scan(&contacted); err != nil || contacted != 2 {
		t.Fatalf("operational state lost: %d %v", contacted, err)
	}
	assertCounts(2, 2)
	// V1 data changing after review fails before any new target write.
	// A newly signed subset cannot silently leave old mapped records behind.
	if _, err := sourcePool.Exec(ctx, `DELETE FROM public.contacts WHERE id='2'`); err != nil {
		t.Fatal(err)
	}
	subset, err := Inspect(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	subsetConfig := config
	subsetConfig.SourceRows = subset.Rows
	subsetConfig.SourceSHA256 = subset.SHA256
	if _, err := Run(ctx, signConfig(t, subsetConfig), source.URL(), target.URL(), true); !errors.Is(err, ErrConflict) {
		t.Fatalf("source subset left stale mappings: %v", err)
	}
	if _, err := sourcePool.Exec(ctx, `INSERT INTO public.contacts(id,first_name,last_name,email,message,created_at) VALUES ('2','Grace','Hopper','grace@example.test','We need help with a cloud migration.',$1)`, at); err != nil {
		t.Fatal(err)
	}
	assertCounts(2, 2)

	if _, err := sourcePool.Exec(ctx, `UPDATE public.contacts SET message='A changed private message for review.' WHERE id='1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, verified, source.URL(), target.URL(), true); !errors.Is(err, ErrSource) {
		t.Fatalf("unreviewed source drift=%v", err)
	}
	// Even signing the changed snapshot does not overwrite immutable intake.
	changed, err := Inspect(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	config.SourceSHA256 = changed.SHA256
	if _, err := Run(ctx, signConfig(t, config), source.URL(), target.URL(), true); !errors.Is(err, ErrConflict) {
		t.Fatalf("target drift=%v", err)
	}
	assertCounts(2, 2)
	if _, err := sourcePool.Exec(ctx, `UPDATE public.contacts SET message='tiny' WHERE id='1'`); err != nil {
		t.Fatal(err)
	}
	invalid, err := Inspect(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	config.SourceSHA256 = invalid.SHA256
	quarantine, err := Run(ctx, signConfig(t, config), source.URL(), target.URL(), true)
	if !errors.Is(err, ErrInvalidRow) || quarantine.Quarantined != 1 || quarantine.FirstInvalidOrdinal != 1 {
		t.Fatalf("quarantine=%+v err=%v", quarantine, err)
	}
	encoded, _ := json.Marshal(quarantine)
	for _, secret := range []string{"Ada", "Example.test", "tiny", "private message"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatal("report exposed private source data")
		}
	}
	assertCounts(2, 2)
	if _, err := sourcePool.Exec(ctx, `ALTER TABLE public.contacts ADD COLUMN unexpected TEXT`); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(ctx, source.URL()); !errors.Is(err, ErrSource) {
		t.Fatalf("schema drift=%v", err)
	}
}

func TestV1ImportGuardsAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := target.OpenPool(t)
	config := validConfig()
	config.SourceDatabase = source.Name()
	config.TargetDatabase = target.Name()
	snapshot, err := Inspect(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	config.SourceRows = snapshot.Rows
	config.SourceSHA256 = snapshot.SHA256
	if _, err := Run(ctx, signConfig(t, config), source.URL(), target.URL(), true); !errors.Is(err, ErrTarget) {
		t.Fatalf("missing actor=%v", err)
	}
	seedActor(t, pool, config.ActorID)
	// The reviewed target pin advances with migration 50, not to "any latest"
	// schema. Older, future and dirty targets still fail closed before writes.
	for _, version := range []int{44, AcademyApplyTargetVersion - 1, AcademyApplyTargetVersion + 1} {
		if _, err := pool.Exec(ctx, `UPDATE public.schema_migrations SET version=$1`, version); err != nil {
			t.Fatal(err)
		}
		if _, err := Run(ctx, signConfig(t, config), source.URL(), target.URL(), false); !errors.Is(err, ErrTarget) {
			t.Fatalf("target version %d accepted: %v", version, err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE public.schema_migrations SET version=$1,dirty=true`, AcademyApplyTargetVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, signConfig(t, config), source.URL(), target.URL(), false); !errors.Is(err, ErrTarget) {
		t.Fatalf("dirty version 50 accepted: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE public.schema_migrations SET dirty=false`); err != nil {
		t.Fatal(err)
	}
	// Lock held by a separate transaction: a competing run returns busy.
	if err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(730003,1)`); err != nil {
			return err
		}
		if _, err := Run(ctx, signConfig(t, config), source.URL(), target.URL(), true); !errors.Is(err, ErrBusy) {
			t.Fatalf("concurrent run=%v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE auth.users SET status='suspended',status_changed_at=NOW(),updated_at=NOW() WHERE id=$1::uuid`, config.ActorID); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, signConfig(t, config), source.URL(), target.URL(), true); !errors.Is(err, ErrTarget) {
		t.Fatalf("suspended actor=%v", err)
	}
	// Source snapshots are protected by PostgreSQL, not just Go conventions.
	conn, tx, _, err := openSource(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	defer tx.Rollback(context.Background())
	_, writeErr := tx.Exec(ctx, `UPDATE public.contacts SET company=company`)
	var postgresErr *pgconn.PgError
	if !errors.As(writeErr, &postgresErr) || postgresErr.Code != "25006" {
		t.Fatalf("source write error=%v, want PostgreSQL read_only_sql_transaction", writeErr)
	}
	if _, err := Run(ctx, VerifiedConfig{}, source.URL(), target.URL(), true); !errors.Is(err, ErrConfig) {
		t.Fatal("unsigned config accepted")
	}
}
