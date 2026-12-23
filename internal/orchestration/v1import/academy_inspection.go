package v1import

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
)

const AcademyCohortScope = "academy_cohorts"
const maxAcademyCohorts = 10000

type legacyCohort struct {
	ID             *string    `json:"id"`
	Name           *string    `json:"name"`
	Status         *string    `json:"status"`
	CreatedAt      *time.Time `json:"created_at"`
	TelegramChatID *string    `json:"telegram_chat_id"`
}

type AcademyCohortInspection struct {
	Snapshot              Snapshot         `json:"snapshot"`
	CutoverAt             time.Time        `json:"cutover_at"`
	Status                string           `json:"status"`
	Onboarding            int64            `json:"onboarding"`
	Active                int64            `json:"active"`
	Graduated             int64            `json:"graduated"`
	UnknownStatus         int64            `json:"unknown_status"`
	InvalidCohorts        int64            `json:"invalid_cohorts"`
	Reasons               map[string]int64 `json:"reasons"`
	RoutingArchiveRows    int64            `json:"routing_archive_rows"`
	ArchiveMaterialized   bool             `json:"archive_materialized"`
	TargetWritten         bool             `json:"target_written"`
	FullMigrationComplete bool             `json:"full_migration_complete"`
}

// InspectAcademyCohorts reads only the pinned V1 cohort source. It deliberately
// emits no names, source IDs, routing values or per-person data. Counters describe
// missing/invalid input, not approval to create courses or activate enrollments.
func InspectAcademyCohorts(ctx context.Context, sourceURL string, cutover time.Time) (AcademyCohortInspection, error) {
	return inspectAcademyCohortRows(ctx, sourceURL, cutover, nil)
}

func inspectAcademyCohortRows(ctx context.Context, sourceURL string, cutover time.Time, visit func(legacyCohort) error) (AcademyCohortInspection, error) {
	if cutover.IsZero() || cutover.After(time.Now()) {
		return AcademyCohortInspection{}, ErrConfig
	}
	conn, tx, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return AcademyCohortInspection{}, err
	}
	defer conn.Close(context.Background())
	defer tx.Rollback(context.Background())
	// Fail before fetching unexpectedly large values from a schema-compatible
	// but untrusted fixture. Column inventory alone does not prove column types.
	var oversized bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM public.cohorts WHERE octet_length(id::text)>4096 OR octet_length(name)>4096 OR octet_length(status)>4096 OR octet_length(telegram_chat_id)>4096)`).Scan(&oversized); err != nil || oversized {
		return AcademyCohortInspection{}, ErrSource
	}
	rows, err := tx.Query(ctx, `SELECT id::text,name,status,created_at,telegram_chat_id FROM public.cohorts ORDER BY id::text COLLATE "C",name COLLATE "C",status COLLATE "C",created_at,telegram_chat_id COLLATE "C" LIMIT 10001`)
	if err != nil {
		return AcademyCohortInspection{}, ErrSource
	}
	defer rows.Close()
	pinned := pinForSource(tx)
	report := AcademyCohortInspection{Snapshot: Snapshot{Scope: AcademyCohortScope, SourceCommit: pinned.Commit, MigrationTree: pinned.MigrationTree, Database: name}, CutoverAt: cutover.UTC(), Status: "review_required", Reasons: map[string]int64{}}
	digest := sha256.New()
	digest.Write([]byte("kybern-v1/academy-cohorts-snapshot/v1\n"))
	seen := map[string]bool{}
	for rows.Next() {
		var r legacyCohort
		if err := rows.Scan(&r.ID, &r.Name, &r.Status, &r.CreatedAt, &r.TelegramChatID); err != nil {
			return AcademyCohortInspection{}, ErrSource
		}
		report.Snapshot.Rows++
		if report.Snapshot.Rows > maxAcademyCohorts {
			return AcademyCohortInspection{}, ErrSource
		}
		if r.CreatedAt != nil {
			v := r.CreatedAt.UTC()
			r.CreatedAt = &v
		}
		raw, err := json.Marshal(r)
		if err != nil {
			return AcademyCohortInspection{}, ErrSource
		}
		digest.Write(raw)
		digest.Write([]byte("\n"))
		inspectLegacyCohort(r, cutover, seen, &report)
		if visit != nil {
			if err := visit(r); err != nil {
				return AcademyCohortInspection{}, err
			}
		}
	}
	if rows.Err() != nil {
		return AcademyCohortInspection{}, ErrSource
	}
	report.Snapshot.SHA256 = hex.EncodeToString(digest.Sum(nil))
	return report, nil
}

func inspectLegacyCohort(r legacyCohort, cutover time.Time, seen map[string]bool, report *AcademyCohortInspection) {
	invalid := false
	reason := func(s string) { report.Reasons[s]++; invalid = true }
	if r.ID == nil {
		reason("invalid_source_id")
	} else {
		n, err := strconv.ParseInt(*r.ID, 10, 32)
		if err != nil || n <= 0 || strconv.FormatInt(n, 10) != *r.ID {
			reason("invalid_source_id")
		}
		if seen[*r.ID] {
			reason("duplicate_source_id")
		}
		seen[*r.ID] = true
	}
	if r.Name == nil || academy.ValidateLegacyCohortName(*r.Name) != nil {
		reason("invalid_name")
	}
	if r.CreatedAt == nil || r.CreatedAt.IsZero() || r.CreatedAt.After(cutover) {
		reason("invalid_created_at")
	}
	status := ""
	if r.Status != nil {
		status = *r.Status
	}
	switch status {
	case "onboarding":
		report.Onboarding++
	case "active":
		report.Active++
	case "graduated":
		report.Graduated++
	default:
		report.UnknownStatus++
		reason("unknown_status")
	}
	if r.TelegramChatID != nil {
		report.RoutingArchiveRows++
	}
	if invalid {
		report.InvalidCohorts++
	}
}
