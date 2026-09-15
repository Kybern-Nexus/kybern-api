package v1import

import (
	"strings"
	"testing"
	"time"
)

func TestAcademyCohortInspectionReasons(t *testing.T) {
	at := time.Now().UTC()
	id, name, status := "1", "Cohort 1", "active"
	r := legacyCohort{ID: &id, Name: &name, Status: &status, CreatedAt: &at}
	report := AcademyCohortInspection{Reasons: map[string]int64{}}
	seen := map[string]bool{}
	inspectLegacyCohort(r, at, seen, &report)
	if report.InvalidCohorts != 0 || report.Active != 1 {
		t.Fatal(report)
	}
	inspectLegacyCohort(r, at, seen, &report)
	if report.Reasons["duplicate_source_id"] != 1 {
		t.Fatal(report)
	}
	for _, test := range []struct {
		name   string
		row    legacyCohort
		reason string
	}{
		{"missing fields", legacyCohort{}, "invalid_source_id"},
		{"future", legacyCohort{ID: &id, Name: &name, Status: &status, CreatedAt: ptrTime(at.Add(time.Second))}, "invalid_created_at"},
		{"too long", legacyCohort{ID: &id, Name: ptrString(strings.Repeat("x", 161)), Status: &status, CreatedAt: &at}, "invalid_name"},
		{"unknown status", legacyCohort{ID: &id, Name: &name, Status: ptrString("ACTIVE"), CreatedAt: &at}, "unknown_status"},
		{"noncanonical ID", legacyCohort{ID: ptrString("01"), Name: &name, Status: &status, CreatedAt: &at}, "invalid_source_id"},
	} {
		t.Run(test.name, func(t *testing.T) {
			report := AcademyCohortInspection{Reasons: map[string]int64{}}
			inspectLegacyCohort(test.row, at, map[string]bool{}, &report)
			if report.InvalidCohorts != 1 || report.Reasons[test.reason] != 1 {
				t.Fatal(report)
			}
		})
	}
	if _, err := InspectAcademyCohorts(t.Context(), "", time.Time{}); err != ErrConfig {
		t.Fatal(err)
	}
}

func ptrString(s string) *string     { return &s }
func ptrTime(t time.Time) *time.Time { return &t }
