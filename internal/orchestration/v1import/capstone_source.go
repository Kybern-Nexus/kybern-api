package v1import

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

const CapstoneHistoryScope = "academy_capstone_history"

type capstoneSourceRow struct {
	ID              *string    `json:"id"`
	StudentID       *string    `json:"student_id"`
	Title           *string    `json:"project_title"`
	Description     *string    `json:"description"`
	Architecture    *string    `json:"architecture_diagram_url"`
	Demo            *string    `json:"live_demo_url"`
	Repository      *string    `json:"repo_url"`
	Status          *string    `json:"status"`
	CreatedAt       *time.Time `json:"created_at"`
	Feedback        *string    `json:"feedback"`
	StudentComment  *string    `json:"student_comment,omitempty"`
	SourceUpdatedAt *time.Time `json:"updated_at,omitempty"`
}

type capstoneAlumniRow struct {
	ID         *string    `json:"id"`
	StudentID  *string    `json:"student_id"`
	Slug       *string    `json:"slug"`
	CohortName *string    `json:"cohort_name"`
	LinkedIn   *string    `json:"linkedin_url"`
	GitHub     *string    `json:"github_url"`
	CreatedAt  *time.Time `json:"created_at"`
}

type capstoneStudentRow struct {
	ID          *string `json:"id"`
	CohortID    *string `json:"cohort_id"`
	FirstName   *string `json:"first_name"`
	LastName    *string `json:"last_name"`
	DisplayName *string `json:"display_name"`
	LinkedIn    *string `json:"linkedin_url"`
	GitHub      *string `json:"github_url"`
}

type capstoneSource struct {
	Snapshot Snapshot
	Projects map[string]capstoneSourceRow
	Alumni   map[string]capstoneAlumniRow
	Students map[string]capstoneStudentRow
}

type CapstoneInspection struct {
	Snapshot              Snapshot `json:"snapshot"`
	Capstones             int      `json:"capstones"`
	Alumni                int      `json:"alumni"`
	StudentCommentRows    int      `json:"student_comment_rows,omitempty"`
	SourceUpdatedRows     int      `json:"source_updated_rows,omitempty"`
	TargetWritten         bool     `json:"target_written"`
	FullMigrationComplete bool     `json:"full_migration_complete"`
}

func InspectCapstoneHistory(ctx context.Context, sourceURL string) (CapstoneInspection, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, tx, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return CapstoneInspection{}, err
	}
	defer conn.Close(context.Background())
	defer tx.Rollback(context.Background())
	s, err := readCapstoneSource(ctx, tx, name)
	if err != nil {
		return CapstoneInspection{}, err
	}
	report := CapstoneInspection{Snapshot: s.Snapshot, Capstones: len(s.Projects), Alumni: len(s.Alumni)}
	for _, row := range s.Projects {
		if row.StudentComment != nil {
			report.StudentCommentRows++
		}
		if row.SourceUpdatedAt != nil {
			report.SourceUpdatedRows++
		}
	}
	return report, nil
}

func readCapstoneSource(ctx context.Context, tx pgx.Tx, name string) (capstoneSource, error) {
	s := capstoneSource{Projects: map[string]capstoneSourceRow{}, Alumni: map[string]capstoneAlumniRow{}, Students: map[string]capstoneStudentRow{}}
	pinned := pinForSource(tx)
	s.Snapshot = Snapshot{Scope: CapstoneHistoryScope, SourceCommit: pinned.Commit, MigrationTree: pinned.MigrationTree, Database: name}
	if _, err := tx.Exec(ctx, `SET LOCAL TIME ZONE 'UTC'; SET LOCAL statement_timeout='10s'`); err != nil {
		return s, ErrSource
	}
	// These values bind schema-34 reviews to the offline evidence. They are
	// not public alumni fields or proof of when a particular review occurred.
	fields := "id::text,student_id::text,project_title,description,architecture_diagram_url,live_demo_url,repo_url,status,created_at,feedback"
	if pinned.Version == 34 {
		fields += ",student_comment,updated_at"
	}
	queries := []string{
		"SELECT " + fields + " FROM public.capstone_projects",
		`SELECT id::text,student_id::text,slug,cohort_name,linkedin_url,github_url,created_at FROM public.alumni_profiles`,
		`SELECT id::text,cohort_id::text,first_name,last_name,display_name,linkedin_url,github_url FROM public.students WHERE id IN(SELECT student_id FROM public.capstone_projects UNION SELECT student_id FROM public.alumni_profiles)`,
	}
	h := sha256.New()
	h.Write([]byte("kybern-v1/capstone-history/v1\n"))
	var total int64
	for i, q := range queries {
		var count, largest, size int64
		if err := tx.QueryRow(ctx, `SELECT count(*),COALESCE(max(octet_length(row_to_json(s)::text)),0),COALESCE(sum(octet_length(row_to_json(s)::text)),0) FROM (`+q+`) s`).Scan(&count, &largest, &size); err != nil || count > 1000 || largest > 1048576 || size > 16777216-total {
			return s, ErrSource
		}
		total += size
		rows, err := tx.Query(ctx, `SELECT row_to_json(s)::text FROM (`+q+`) s ORDER BY row_to_json(s)::text COLLATE "C"`)
		if err != nil {
			return s, ErrSource
		}
		h.Write([]byte{byte('0' + i), '\n'})
		for rows.Next() {
			var raw string
			if rows.Scan(&raw) != nil {
				rows.Close()
				return s, ErrSource
			}
			h.Write([]byte(raw + "\n"))
			switch i {
			case 0:
				var v capstoneSourceRow
				if json.Unmarshal([]byte(raw), &v) != nil || !canonicalLegacyInteger(v.ID) {
					rows.Close()
					return s, ErrSource
				}
				if _, exists := s.Projects[*v.ID]; exists {
					rows.Close()
					return s, ErrSource
				}
				s.Projects[*v.ID] = v
				s.Snapshot.Rows++
			case 1:
				var v capstoneAlumniRow
				if json.Unmarshal([]byte(raw), &v) != nil || !canonicalLegacyInteger(v.ID) {
					rows.Close()
					return s, ErrSource
				}
				if _, exists := s.Alumni[*v.ID]; exists {
					rows.Close()
					return s, ErrSource
				}
				s.Alumni[*v.ID] = v
				s.Snapshot.Rows++
			case 2:
				var v capstoneStudentRow
				if json.Unmarshal([]byte(raw), &v) != nil || !canonicalUUID(stringValue(v.ID)) {
					rows.Close()
					return s, ErrSource
				}
				s.Students[*v.ID] = v
			}
		}
		if rows.Err() != nil {
			rows.Close()
			return s, ErrSource
		}
		rows.Close()
	}
	s.Snapshot.SHA256 = hex.EncodeToString(h.Sum(nil))
	return s, nil
}
