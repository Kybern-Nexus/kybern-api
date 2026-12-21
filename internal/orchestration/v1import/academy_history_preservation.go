package v1import

import (
	"time"
)

// DeferredAcademyHistoryPolicy preserves pending native history work. It is
// never evidence that sessions, recordings, assignments or grades were imported.
const DeferredAcademyHistoryPolicy = "preserve_pending_academy_history"

// One deterministic record per non-null field. Empty/whitespace source strings
// are preserved verbatim, distinct from SQL NULL. Dates preserve the UTC instant.
func academyWeekArchiveRecords(w legacyCurriculumWeek, includeHistory bool) []archiveRecord {
	var out []archiveRecord
	add := func(field string, value *string) {
		if value != nil {
			out = append(out, archiveRecord{Entity: "cohort_weeks", SourceID: stringValue(w.ID), CohortID: stringValue(w.CohortID), Field: field, Value: *value})
		}
	}
	add("transcript", w.Transcript)
	if includeHistory {
		add("recording_url", w.RecordingURL)
		add("assignment_instructions", w.Instructions)
		if w.DueAt != nil {
			value := w.DueAt.UTC().Format(time.RFC3339Nano)
			add("assignment_due_date", &value)
		}
	}
	return out
}

func validateAcademyArchiveRecords(c AcademyArchiveReview, records []archiveRecord) error {
	limit := 20000
	if c.Version == 2 {
		limit = 50000
	}
	if len(records) > limit {
		return ErrArchive
	}
	seen := map[string]bool{}
	parents := map[string]string{}
	for _, r := range records {
		key := r.Entity + ":" + r.SourceID + ":" + r.Field
		if !canonicalLegacyInteger(&r.SourceID) || seen[key] {
			return ErrArchive
		}
		seen[key] = true
		switch r.Entity {
		case "cohorts":
			if r.Field != "telegram_chat_id" || r.CohortID != "" || len(r.Value) > 4096 {
				return ErrArchive
			}
		case "cohort_weeks":
			if !canonicalLegacyInteger(&r.CohortID) || len(r.Value) > 1048576 {
				return ErrArchive
			}
			if p, ok := parents[r.SourceID]; ok && p != r.CohortID {
				return ErrArchive
			}
			parents[r.SourceID] = r.CohortID
			switch r.Field {
			case "transcript":
			case "recording_url", "assignment_instructions":
				if c.Version != 2 {
					return ErrArchive
				}
			case "assignment_due_date":
				at, err := time.Parse(time.RFC3339Nano, r.Value)
				if c.Version != 2 || err != nil || !projectionDate(at) || at.UTC().Format(time.RFC3339Nano) != r.Value {
					return ErrArchive
				}
			default:
				return ErrArchive
			}
		default:
			return ErrArchive
		}
	}
	r := archiveReport(c, records)
	if r.RoutingRows > c.SourceRows || r.TranscriptRows > c.CurriculumRows || r.RecordingRows > c.CurriculumRows || r.AssignmentRows > c.CurriculumRows || r.DueDateRows > c.CurriculumRows {
		return ErrArchive
	}
	return nil
}
