package v1import

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
)

type legacyCurriculumWeek struct {
	ID, CohortID, Position, Title, RecordingURL, Materials, Transcript, Instructions *string
	CreatedAt, UpdatedAt, DueAt                                                      *time.Time
}

type AcademyCurriculumInspection struct {
	Snapshot               Snapshot         `json:"snapshot"`
	CutoverAt              time.Time        `json:"cutover_at"`
	Status                 string           `json:"status"`
	Cohorts                int              `json:"cohorts"`
	EmptyCohorts           int              `json:"empty_cohorts"`
	NoncontiguousCohorts   int              `json:"noncontiguous_cohorts"`
	InvalidWeeks           int64            `json:"invalid_weeks"`
	Reasons                map[string]int64 `json:"reasons"`
	MaterialEntries        int64            `json:"material_entries"`
	InvalidMaterialEntries int64            `json:"invalid_material_entries"`
	CreatedAtFallbacks     int64            `json:"created_at_fallbacks"`
	UpdatedAtFallbacks     int64            `json:"updated_at_fallbacks"`
	TranscriptArchiveRows  int64            `json:"transcript_archive_rows"`
	RecordingReviewRows    int64            `json:"recording_review_rows"`
	AssignmentReviewRows   int64            `json:"assignment_review_rows"`
	DueDateReviewRows      int64            `json:"due_date_review_rows"`
	ArchiveMaterialized    bool             `json:"archive_materialized"`
	CurriculumApproved     bool             `json:"curriculum_approved"`
	TargetWritten          bool             `json:"target_written"`
	FullMigrationComplete  bool             `json:"full_migration_complete"`
}

// InspectAcademyCurriculum observes source structure only. It does not infer
// approval, ownership, assignment definitions, recording matches or access.
func InspectAcademyCurriculum(ctx context.Context, sourceURL string, cutover time.Time) (AcademyCurriculumInspection, error) {
	return inspectAcademyCurriculumRows(ctx, sourceURL, cutover, nil)
}

// The visitor observes exactly the rows included in the digest, never a second
// query of mutable source content. Callers must validate the final report.
func inspectAcademyCurriculumRows(ctx context.Context, sourceURL string, cutover time.Time, visit func(legacyCurriculumWeek) error) (AcademyCurriculumInspection, error) {
	if cutover.IsZero() || cutover.After(time.Now()) {
		return AcademyCurriculumInspection{}, ErrConfig
	}
	conn, tx, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return AcademyCurriculumInspection{}, err
	}
	defer conn.Close(context.Background())
	defer tx.Rollback(context.Background())
	// Bound the total input as well as individual rows before fetching content.
	var bounded bool
	if err := tx.QueryRow(ctx, `SELECT count(*)<=10000 AND COALESCE(max(octet_length(row_to_json(w)::text)),0)<=1048576 AND COALESCE(sum(octet_length(row_to_json(w)::text)),0)<=67108864 FROM public.cohort_weeks w`).Scan(&bounded); err != nil || !bounded {
		return AcademyCurriculumInspection{}, ErrSource
	}
	if err := tx.QueryRow(ctx, `SELECT count(*)<=10000 AND COALESCE(max(octet_length(id::text)),0)<=4096 FROM public.cohorts`).Scan(&bounded); err != nil || !bounded {
		return AcademyCurriculumInspection{}, ErrSource
	}
	pinned := pinForSource(tx)
	r := AcademyCurriculumInspection{Snapshot: Snapshot{Scope: "academy_curriculum", SourceCommit: pinned.Commit, MigrationTree: pinned.MigrationTree, Database: name}, CutoverAt: cutover.UTC(), Status: "review_required", Reasons: map[string]int64{}}
	digest := sha256.New()
	digest.Write([]byte("kybern-v1/academy-curriculum-snapshot/v1\n"))
	write := func(v any) error {
		b, e := json.Marshal(v)
		if e != nil {
			return ErrSource
		}
		digest.Write(b)
		digest.Write([]byte("\n"))
		return nil
	}
	parents := map[string]*time.Time{}
	positions := map[string]map[int]bool{}
	rows, err := tx.Query(ctx, `SELECT id::text,created_at FROM public.cohorts ORDER BY id::text COLLATE "C",created_at`)
	if err != nil {
		return AcademyCurriculumInspection{}, ErrSource
	}
	for rows.Next() {
		var p struct {
			ID        *string
			CreatedAt *time.Time
		}
		if rows.Scan(&p.ID, &p.CreatedAt) != nil {
			rows.Close()
			return AcademyCurriculumInspection{}, ErrSource
		}
		if !canonicalLegacyInteger(p.ID) {
			rows.Close()
			return AcademyCurriculumInspection{}, ErrSource
		}
		if _, ok := parents[*p.ID]; ok {
			rows.Close()
			return AcademyCurriculumInspection{}, ErrSource
		}
		utcTime(&p.CreatedAt)
		parents[*p.ID] = p.CreatedAt
		positions[*p.ID] = map[int]bool{}
		if write(p) != nil {
			rows.Close()
			return AcademyCurriculumInspection{}, ErrSource
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return AcademyCurriculumInspection{}, ErrSource
	}
	r.Cohorts = len(parents)
	digest.Write([]byte("weeks\n"))
	rows, err = tx.Query(ctx, `SELECT id::text,cohort_id::text,week_number::text,title,recording_url,materials::text,transcript,assignment_instructions,created_at,updated_at,assignment_due_date FROM public.cohort_weeks w ORDER BY id::text COLLATE "C",row_to_json(w)::text COLLATE "C"`)
	if err != nil {
		return AcademyCurriculumInspection{}, ErrSource
	}
	defer rows.Close()
	seen := map[string]bool{}
	cohortsWithRows := map[string]bool{}
	for rows.Next() {
		var w legacyCurriculumWeek
		if rows.Scan(&w.ID, &w.CohortID, &w.Position, &w.Title, &w.RecordingURL, &w.Materials, &w.Transcript, &w.Instructions, &w.CreatedAt, &w.UpdatedAt, &w.DueAt) != nil {
			return AcademyCurriculumInspection{}, ErrSource
		}
		utcTime(&w.CreatedAt)
		utcTime(&w.UpdatedAt)
		utcTime(&w.DueAt)
		if write(w) != nil {
			return AcademyCurriculumInspection{}, ErrSource
		}
		r.Snapshot.Rows++
		cohortsWithRows[stringValue(w.CohortID)] = true
		inspectCurriculumWeek(w, cutover, parents, positions, seen, &r)
		if visit != nil {
			if err := visit(w); err != nil {
				return AcademyCurriculumInspection{}, err
			}
		}
	}
	if rows.Err() != nil {
		return AcademyCurriculumInspection{}, ErrSource
	}
	for id, ps := range positions {
		if !cohortsWithRows[id] {
			r.EmptyCohorts++
			continue
		}
		if len(ps) == 0 {
			r.NoncontiguousCohorts++
			continue
		}
		for i := 1; i <= len(ps); i++ {
			if !ps[i] {
				r.NoncontiguousCohorts++
				break
			}
		}
	}
	r.Snapshot.SHA256 = hex.EncodeToString(digest.Sum(nil))
	return r, nil
}

func utcTime(v **time.Time) {
	if *v != nil {
		t := (*v).UTC()
		*v = &t
	}
}
func canonicalLegacyInteger(v *string) bool {
	if v == nil {
		return false
	}
	n, e := strconv.ParseInt(*v, 10, 32)
	return e == nil && n > 0 && strconv.FormatInt(n, 10) == *v
}

func inspectCurriculumWeek(w legacyCurriculumWeek, cutover time.Time, parents map[string]*time.Time, positions map[string]map[int]bool, seen map[string]bool, r *AcademyCurriculumInspection) {
	invalid := false
	reason := func(key string) { r.Reasons[key]++; invalid = true }
	if !canonicalLegacyInteger(w.ID) {
		reason("invalid_source_id")
	}
	if w.ID != nil {
		if seen[*w.ID] {
			reason("duplicate_source_id")
		}
		seen[*w.ID] = true
	}
	parent, hasParent := parents[stringValue(w.CohortID)]
	if !canonicalLegacyInteger(w.CohortID) || !hasParent {
		reason("missing_cohort")
	}
	position, e := strconv.Atoi(stringValue(w.Position))
	if e != nil || strconv.Itoa(position) != stringValue(w.Position) || academy.ValidateLegacyCurriculumWeek(position, stringValue(w.Title)) != nil {
		reason("invalid_week_content")
	}
	if hasParent && position >= 1 && position <= academy.MaximumCurriculumWeeks {
		ps := positions[*w.CohortID]
		if ps[position] {
			reason("duplicate_position")
		}
		ps[position] = true
	}
	created := w.CreatedAt
	if created == nil {
		created = parent
		r.CreatedAtFallbacks++
	}
	if created == nil || created.IsZero() || created.After(cutover) {
		reason("invalid_created_at")
	}
	updated := w.UpdatedAt
	if updated == nil {
		updated = created
		r.UpdatedAtFallbacks++
	}
	if updated == nil || updated.IsZero() || updated.After(cutover) || created != nil && updated.Before(*created) {
		reason("invalid_updated_at")
	}
	if w.Transcript != nil {
		r.TranscriptArchiveRows++
	}
	if strings.TrimSpace(stringValue(w.RecordingURL)) != "" {
		r.RecordingReviewRows++
	}
	if strings.TrimSpace(stringValue(w.Instructions)) != "" {
		r.AssignmentReviewRows++
	}
	if w.DueAt != nil {
		r.DueDateReviewRows++
	}
	var entries []json.RawMessage
	if w.Materials == nil || json.Unmarshal([]byte(stringValue(w.Materials)), &entries) != nil || bytes.Equal(bytes.TrimSpace([]byte(stringValue(w.Materials))), []byte("null")) {
		reason("invalid_materials_array")
	} else if len(entries) > academy.MaximumCurriculumMaterials {
		reason("too_many_materials")
	} else {
		for _, raw := range entries {
			r.MaterialEntries++
			var link struct {
				Title string `json:"title"`
				URL   string `json:"url"`
			}
			d := json.NewDecoder(bytes.NewReader(raw))
			d.DisallowUnknownFields()
			if !uniqueFields(raw) || d.Decode(&link) != nil || academy.ValidateLegacyCurriculumLink(link.Title, link.URL) != nil {
				r.InvalidMaterialEntries++
				invalid = true
			}
		}
	}
	if invalid {
		r.InvalidWeeks++
	}
}
