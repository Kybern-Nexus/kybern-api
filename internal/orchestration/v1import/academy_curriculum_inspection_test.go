package v1import

import (
	"testing"
	"time"
)

func TestCurriculumWeekInspection(t *testing.T) {
	at := time.Now().UTC().Add(-time.Hour)
	id, cohort, pos, title, materials := "1", "1", "1", " Week One ", `[{"title":"Guide","url":"https://example.test/guide"}]`
	w := legacyCurriculumWeek{ID: &id, CohortID: &cohort, Position: &pos, Title: &title, Materials: &materials}
	inspect := func(w legacyCurriculumWeek) AcademyCurriculumInspection {
		r := AcademyCurriculumInspection{Reasons: map[string]int64{}}
		inspectCurriculumWeek(w, at.Add(time.Minute), map[string]*time.Time{"1": &at}, map[string]map[int]bool{"1": {}}, map[string]bool{}, &r)
		return r
	}
	r := inspect(w)
	if r.InvalidWeeks != 0 || r.MaterialEntries != 1 || r.CreatedAtFallbacks != 1 || r.UpdatedAtFallbacks != 1 {
		t.Fatalf("%+v", r)
	}
	for _, bad := range []string{`null`, `{}`, `[null]`, `[{"title":"x","url":"http://example.test"}]`, `[{"title":"x","url":"https://user:pass@example.test"}]`, `[{"title":"x","title":"y","url":"https://example.test"}]`, `[{"title":"x","url":"https://example.test","extra":1}]`, `not json`} {
		w.Materials = &bad
		if inspect(w).InvalidWeeks != 1 {
			t.Fatalf("accepted %s", bad)
		}
	}
	w.Materials = &materials
	badPos := "105"
	w.Position = &badPos
	if inspect(w).Reasons["invalid_week_content"] != 1 {
		t.Fatal("week bounds")
	}
	w.Position = &pos
	missing := "2"
	w.CohortID = &missing
	if inspect(w).Reasons["missing_cohort"] != 1 {
		t.Fatal("missing parent")
	}
	w.CohortID = &cohort
	future := at.Add(time.Hour)
	w.CreatedAt = &future
	if inspect(w).Reasons["invalid_created_at"] != 1 {
		t.Fatal("future timestamp")
	}
	w.CreatedAt = &at
	past := at.Add(-time.Hour)
	w.UpdatedAt = &past
	if inspect(w).Reasons["invalid_updated_at"] != 1 {
		t.Fatal("reversed timeline")
	}
	if _, err := InspectAcademyCurriculum(t.Context(), "", time.Time{}); err != ErrConfig {
		t.Fatal(err)
	}
	w.CreatedAt = &at
	w.UpdatedAt = &at
	r = AcademyCurriculumInspection{Reasons: map[string]int64{}}
	inspectCurriculumWeek(w, at.Add(time.Minute), map[string]*time.Time{"1": &at}, map[string]map[int]bool{"1": {1: true}}, map[string]bool{"1": true}, &r)
	if r.InvalidWeeks != 1 || r.Reasons["duplicate_position"] != 1 || r.Reasons["duplicate_source_id"] != 1 {
		t.Fatal("duplicate counters")
	}
}
