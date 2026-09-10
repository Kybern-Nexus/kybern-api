package migration

import (
	"bytes"
	"context"
	"errors"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var ErrImportJournalConflict = errors.New("import journal conflicts with reviewed run")
var ErrImportJournalUnavailable = errors.New("import journal unavailable")

type ImportIntent struct {
	RunID      string
	Scope      string
	Digest     [32]byte
	SourceRows int64
	BatchSize  int
}

type ImportProgress struct {
	BatchNumber int64
	Processed   int64
	Inserted    int64
	Replayed    int64
	Completed   bool
}

// ImportJournal always participates in the transaction containing domain
// writes. Checkpoints are never advanced independently of their data.
type ImportJournal struct{ tx database.Transaction }

func NewImportJournal(tx database.Transaction) *ImportJournal { return &ImportJournal{tx: tx} }

func (journal *ImportJournal) Start(ctx context.Context, intent ImportIntent) (ImportProgress, error) {
	if journal == nil || journal.tx == nil {
		return ImportProgress{}, ErrImportJournalUnavailable
	}
	if validateLegacyUUID("run_id", intent.RunID) != nil || !boundedPattern(intent.Scope, 64, sourceEntityPattern) ||
		intent.SourceRows < 0 || intent.BatchSize < 1 || intent.BatchSize > 1000 {
		return ImportProgress{}, ErrImportJournalConflict
	}
	if _, err := journal.tx.Exec(ctx, `INSERT INTO shared.import_runs(id,scope,intent_digest,source_rows,batch_size)
		VALUES($1::uuid,$2,$3,$4,$5) ON CONFLICT(id) DO NOTHING`, intent.RunID, intent.Scope, intent.Digest[:], intent.SourceRows, intent.BatchSize); err != nil {
		return ImportProgress{}, ErrImportJournalUnavailable
	}
	return journal.inspect(ctx, intent, true)
}

// Inspect validates an existing run's exact intent without creating a run,
// changing checkpoints, or acquiring a write lock. It supports read-only audits.
func (journal *ImportJournal) Inspect(ctx context.Context, intent ImportIntent) (ImportProgress, error) {
	if journal == nil || journal.tx == nil {
		return ImportProgress{}, ErrImportJournalUnavailable
	}
	if validateLegacyUUID("run_id", intent.RunID) != nil || !boundedPattern(intent.Scope, 64, sourceEntityPattern) ||
		intent.SourceRows < 0 || intent.BatchSize < 1 || intent.BatchSize > 1000 {
		return ImportProgress{}, ErrImportJournalConflict
	}
	return journal.inspect(ctx, intent, false)
}

func (journal *ImportJournal) inspect(ctx context.Context, intent ImportIntent, lock bool) (ImportProgress, error) {
	var scope string
	var digest []byte
	var rows int64
	var size int
	query := `SELECT scope,intent_digest,source_rows,batch_size FROM shared.import_runs WHERE id=$1::uuid`
	if lock {
		query += ` FOR UPDATE`
	}
	if err := journal.tx.QueryRow(ctx, query, intent.RunID).Scan(&scope, &digest, &rows, &size); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ImportProgress{}, ErrImportJournalConflict
		}
		return ImportProgress{}, ErrImportJournalUnavailable
	}
	if scope != intent.Scope || !bytes.Equal(digest, intent.Digest[:]) || rows != intent.SourceRows || size != intent.BatchSize {
		return ImportProgress{}, ErrImportJournalConflict
	}
	return journal.Progress(ctx, intent.RunID)
}

func (journal *ImportJournal) Progress(ctx context.Context, runID string) (ImportProgress, error) {
	if journal == nil || journal.tx == nil {
		return ImportProgress{}, ErrImportJournalUnavailable
	}
	if validateLegacyUUID("run_id", runID) != nil {
		return ImportProgress{}, ErrImportJournalConflict
	}
	var value ImportProgress
	err := journal.tx.QueryRow(ctx, `SELECT COALESCE(c.batch_number,0),COALESCE(c.processed_rows,0),
		COALESCE(c.inserted_total,0),COALESCE(c.replayed_total,0),
		EXISTS(SELECT 1 FROM shared.import_completions WHERE run_id=r.id)
		FROM shared.import_runs r LEFT JOIN LATERAL (SELECT * FROM shared.import_checkpoints
		WHERE run_id=r.id ORDER BY batch_number DESC LIMIT 1) c ON TRUE WHERE r.id=$1::uuid`, runID).
		Scan(&value.BatchNumber, &value.Processed, &value.Inserted, &value.Replayed, &value.Completed)
	if errors.Is(err, pgx.ErrNoRows) {
		return ImportProgress{}, ErrImportJournalConflict
	}
	if err != nil {
		return ImportProgress{}, ErrImportJournalUnavailable
	}
	return value, nil
}

func (journal *ImportJournal) Advance(ctx context.Context, runID string, expected ImportProgress, inserted, replayed int64) (ImportProgress, error) {
	if journal == nil || journal.tx == nil {
		return ImportProgress{}, ErrImportJournalUnavailable
	}
	current, err := journal.Progress(ctx, runID)
	if err != nil {
		return ImportProgress{}, err
	}
	if current != expected || current.Completed || inserted < 0 || inserted > 1000 || replayed < 0 || replayed > 1000 || inserted+replayed < 1 || inserted+replayed > 1000 {
		return ImportProgress{}, ErrImportJournalConflict
	}
	next := ImportProgress{BatchNumber: current.BatchNumber + 1, Processed: current.Processed + inserted + replayed, Inserted: current.Inserted + inserted, Replayed: current.Replayed + replayed}
	if _, err := journal.tx.Exec(ctx, `INSERT INTO shared.import_checkpoints(run_id,batch_number,processed_rows,inserted_total,replayed_total)
		VALUES($1::uuid,$2,$3,$4,$5)`, runID, next.BatchNumber, next.Processed, next.Inserted, next.Replayed); err != nil {
		return ImportProgress{}, importJournalWriteError(err)
	}
	return next, nil
}

func (journal *ImportJournal) Complete(ctx context.Context, runID string) error {
	if journal == nil || journal.tx == nil {
		return ErrImportJournalUnavailable
	}
	if validateLegacyUUID("run_id", runID) != nil {
		return ErrImportJournalConflict
	}
	if _, err := journal.tx.Exec(ctx, `INSERT INTO shared.import_completions(run_id) VALUES($1::uuid) ON CONFLICT DO NOTHING`, runID); err != nil {
		return importJournalWriteError(err)
	}
	return nil
}

func importJournalWriteError(err error) error {
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) && (postgres.Code == "23514" || postgres.Code == "23505" || postgres.Code == "23503") {
		return ErrImportJournalConflict
	}
	return ErrImportJournalUnavailable
}
