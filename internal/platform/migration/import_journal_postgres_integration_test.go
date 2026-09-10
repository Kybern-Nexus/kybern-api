package migration_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func assertImportJournalStorage(t *testing.T, ctx context.Context, connection *pgx.Conn, want bool) {
	t.Helper()
	for _, name := range []string{"import_runs", "import_checkpoints", "import_completions"} {
		var exists bool
		if err := connection.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, "shared."+name).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists != want {
			t.Fatalf("%s exists=%t want=%t", name, exists, want)
		}
	}
}

func TestImportJournalAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	fixture := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := fixture.OpenPool(t)
	intent := migration.ImportIntent{RunID: uuid.NewString(), Scope: "consulting_contacts", Digest: [32]byte{1}, SourceRows: 3, BatchSize: 2}
	var progress migration.ImportProgress
	transaction := func(fn func(*migration.ImportJournal) error) error {
		return pool.WithinTransaction(ctx, func(tx database.Transaction) error { return fn(migration.NewImportJournal(tx)) })
	}
	if err := transaction(func(j *migration.ImportJournal) error {
		var err error
		progress, err = j.Start(ctx, intent)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := transaction(func(j *migration.ImportJournal) error { return j.Complete(ctx, intent.RunID) }); !errors.Is(err, migration.ErrImportJournalConflict) {
		t.Fatalf("premature completion=%v", err)
	}
	for _, counts := range [][2]int64{{1, 0}, {3, 0}, {-1, 1}, {0, 0}} {
		if err := transaction(func(j *migration.ImportJournal) error {
			_, err := j.Advance(ctx, intent.RunID, progress, counts[0], counts[1])
			return err
		}); !errors.Is(err, migration.ErrImportJournalConflict) {
			t.Fatalf("invalid batch %v=%v", counts, err)
		}
	}
	rollback := errors.New("forced domain failure")
	if err := transaction(func(j *migration.ImportJournal) error {
		if _, err := j.Advance(ctx, intent.RunID, progress, 2, 0); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if err := transaction(func(j *migration.ImportJournal) error {
		got, err := j.Progress(ctx, intent.RunID)
		if got != progress {
			t.Fatal("rolled-back receipt survived")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := transaction(func(j *migration.ImportJournal) error {
		var err error
		progress, err = j.Advance(ctx, intent.RunID, progress, 2, 0)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	changed := intent
	changed.Digest[0]++
	if err := transaction(func(j *migration.ImportJournal) error { _, err := j.Start(ctx, changed); return err }); !errors.Is(err, migration.ErrImportJournalConflict) {
		t.Fatalf("changed intent=%v", err)
	}
	if err := transaction(func(j *migration.ImportJournal) error {
		_, err := j.Advance(ctx, intent.RunID, migration.ImportProgress{}, 1, 0)
		return err
	}); !errors.Is(err, migration.ErrImportJournalConflict) {
		t.Fatalf("stale progress=%v", err)
	}
	if err := transaction(func(j *migration.ImportJournal) error {
		var err error
		progress, err = j.Advance(ctx, intent.RunID, progress, 0, 1)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := transaction(func(j *migration.ImportJournal) error { return j.Complete(ctx, intent.RunID) }); err != nil {
			t.Fatal(err)
		}
	}
	for _, query := range []string{
		`UPDATE shared.import_runs SET batch_size=1 WHERE id=$1::uuid`,
		`DELETE FROM shared.import_runs WHERE id=$1::uuid`,
		`UPDATE shared.import_checkpoints SET inserted_total=inserted_total WHERE run_id=$1::uuid`,
		`DELETE FROM shared.import_checkpoints WHERE run_id=$1::uuid`,
		`UPDATE shared.import_completions SET completed_at=NOW() WHERE run_id=$1::uuid`,
		`DELETE FROM shared.import_completions WHERE run_id=$1::uuid`,
		`INSERT INTO shared.import_checkpoints VALUES($1::uuid,3,4,3,1,NOW())`,
	} {
		if _, err := pool.Exec(ctx, query, intent.RunID); err == nil {
			t.Fatalf("journal mutation accepted: %s", query)
		}
	}
	empty := intent
	empty.RunID = uuid.NewString()
	empty.SourceRows = 0
	if err := transaction(func(j *migration.ImportJournal) error {
		if _, err := j.Start(ctx, empty); err != nil {
			return err
		}
		return j.Complete(ctx, empty.RunID)
	}); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []migration.ImportIntent{intent, empty} {
		if err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY`); err != nil {
				return err
			}
			got, err := migration.NewImportJournal(tx).Inspect(ctx, candidate)
			if err == nil && (!got.Completed || got.Processed != candidate.SourceRows) {
				t.Fatal("incorrect read-only journal progress")
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, mutate := range []func(*migration.ImportIntent){
		func(i *migration.ImportIntent) { i.RunID = uuid.NewString() },
		func(i *migration.ImportIntent) { i.Scope = "identity_principals" },
		func(i *migration.ImportIntent) { i.Digest[0]++ },
		func(i *migration.ImportIntent) { i.SourceRows++ },
		func(i *migration.ImportIntent) { i.BatchSize++ },
	} {
		candidate := intent
		mutate(&candidate)
		if err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			if _, err := tx.Exec(ctx, `SET TRANSACTION READ ONLY`); err != nil {
				return err
			}
			_, err := migration.NewImportJournal(tx).Inspect(ctx, candidate)
			return err
		}); !errors.Is(err, migration.ErrImportJournalConflict) {
			t.Fatalf("unreviewed inspection accepted: %v", err)
		}
	}
}
