package v1import

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

type contact struct {
	ID        string     `json:"id"`
	FirstName *string    `json:"first_name"`
	LastName  *string    `json:"last_name"`
	Email     *string    `json:"email"`
	Company   *string    `json:"company"`
	Role      *string    `json:"role"`
	Message   *string    `json:"message"`
	CreatedAt *time.Time `json:"created_at"`
}

type Snapshot struct {
	Scope         string `json:"scope"`
	SourceCommit  string `json:"source_commit"`
	MigrationTree string `json:"migration_tree"`
	Database      string `json:"source_database"`
	Rows          int64  `json:"source_rows"`
	SHA256        string `json:"source_sha256"`
}

func (s Snapshot) matchesPin(c interface{ sourcePin() (string, string) }) bool {
	commit, tree := c.sourcePin()
	return s.SourceCommit == commit && s.MigrationTree == tree
}

type pinnedSourceTx struct {
	pgx.Tx
	pin manifest
}

func pinForSource(tx pgx.Tx) manifest {
	if source, ok := tx.(*pinnedSourceTx); ok {
		return source.pin
	}
	return sourceManifest()
}

// Inspect only reads the pinned source schema and contacts; it never queries
// credentials, sessions or recovery secrets. This digest is review evidence,
// not proof of source authenticity; operators must use a trusted V1 snapshot.
func Inspect(ctx context.Context, sourceURL string) (Snapshot, error) {
	conn, tx, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return Snapshot{}, err
	}
	defer conn.Close(context.Background())
	defer tx.Rollback(context.Background())
	result, err := scanContacts(ctx, tx, nil)
	if err != nil {
		return Snapshot{}, err
	}
	result.Database = name
	return result, nil
}

func openSource(ctx context.Context, sourceURL string) (*pgx.Conn, pgx.Tx, string, error) {
	if sourceURL == "" {
		return nil, nil, "", ErrSource
	}
	conn, err := pgx.Connect(ctx, sourceURL)
	if err != nil {
		return nil, nil, "", ErrUnavailable
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		conn.Close(context.Background())
		return nil, nil, "", ErrUnavailable
	}
	name, pin, err := validateSource(ctx, tx)
	if err != nil {
		tx.Rollback(context.Background())
		conn.Close(context.Background())
		return nil, nil, "", err
	}
	return conn, &pinnedSourceTx{Tx: tx, pin: pin}, name, nil
}

func validateSource(ctx context.Context, tx pgx.Tx) (string, manifest, error) {
	var name string
	var version int
	var dirty bool
	if err := tx.QueryRow(ctx, `SELECT current_database(),version,dirty FROM public.schema_migrations
		WHERE (SELECT count(*) FROM public.schema_migrations)=1`).Scan(&name, &version, &dirty); err != nil {
		return "", manifest{}, ErrSource
	}
	pinned := sourceManifest()
	if version == 34 {
		pinned = productionSourceManifest()
		if !rehearsalDatabase(name) {
			return "", manifest{}, ErrSource
		}
	}
	if version != pinned.Version || dirty {
		return "", manifest{}, ErrSource
	}
	rows, err := tx.Query(ctx, `SELECT table_name,column_name FROM information_schema.columns WHERE table_schema='public' AND table_name<>'schema_migrations'`)
	if err != nil {
		return "", manifest{}, ErrSource
	}
	defer rows.Close()
	expected := make(map[string]bool)
	for table, columns := range pinned.Tables {
		for _, column := range columns {
			expected[table+"."+column] = true
		}
	}
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			return "", manifest{}, ErrSource
		}
		key := table + "." + column
		if !expected[key] {
			return "", manifest{}, ErrSource
		}
		delete(expected, key)
	}
	if rows.Err() != nil || len(expected) != 0 {
		return "", manifest{}, ErrSource
	}
	if version == 34 {
		var typesMatch bool
		err := tx.QueryRow(ctx, `SELECT count(*)=9 AND bool_and(
		  CASE column_name WHEN 'updated_at' THEN data_type='timestamp with time zone'
		    ELSE data_type='text' END)
		  FROM information_schema.columns WHERE table_schema='public' AND (
		    (table_name='capstone_projects' AND column_name IN ('architecture_diagram_url','live_demo_url','repo_url','student_comment','updated_at'))
		    OR (table_name IN ('students','alumni_profiles') AND column_name IN ('linkedin_url','github_url')))`).Scan(&typesMatch)
		if err != nil || !typesMatch {
			return "", manifest{}, ErrSource
		}
	}
	return name, pinned, nil
}

func scanContacts(ctx context.Context, tx pgx.Tx, visit func(contact, int64) error) (Snapshot, error) {
	pinned := pinForSource(tx)
	result := Snapshot{Scope: Scope, SourceCommit: pinned.Commit, MigrationTree: pinned.MigrationTree}
	// pgx streams rows; the visitor may retain a bounded batch of records.
	rows, err := tx.Query(ctx, `SELECT id::text,first_name,last_name,email,company,role,message,created_at FROM public.contacts ORDER BY id::text COLLATE "C"`)
	if err != nil {
		return result, ErrSource
	}
	defer rows.Close()
	digest := sha256.New()
	digest.Write([]byte("kybern-v1/contacts-snapshot/v1\n"))
	for rows.Next() {
		var row contact
		if err := rows.Scan(&row.ID, &row.FirstName, &row.LastName, &row.Email, &row.Company, &row.Role, &row.Message, &row.CreatedAt); err != nil {
			return result, ErrSource
		}
		if row.CreatedAt != nil {
			value := row.CreatedAt.UTC()
			row.CreatedAt = &value
		}
		encoded, err := json.Marshal(row)
		if err != nil {
			return result, ErrSource
		}
		digest.Write(encoded)
		digest.Write([]byte("\n"))
		result.Rows++
		if visit != nil {
			if err := visit(row, result.Rows); err != nil {
				return result, err
			}
		}
	}
	if rows.Err() != nil {
		return result, ErrSource
	}
	result.SHA256 = hex.EncodeToString(digest.Sum(nil))
	return result, nil
}
