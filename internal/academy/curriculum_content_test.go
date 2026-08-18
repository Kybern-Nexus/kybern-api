package academy

import (
	"errors"
	"testing"
	"time"
)

const (
	testCurriculumContentVersion CurriculumVersionID  = "31000000-0000-4000-8000-000000000001"
	testCurriculumWeekOne        CurriculumWeekID     = "32000000-0000-4000-8000-000000000002"
	testCurriculumWeekTwo        CurriculumWeekID     = "33000000-0000-4000-8000-000000000003"
	testCurriculumMaterial       CurriculumMaterialID = "34000000-0000-4000-8000-000000000004"
)

func TestCurriculumContentAcceptsOrderedWeeksAndMaterials(t *testing.T) {
	at := time.Date(2026, time.August, 18, 15, 0, 0, 0, time.UTC)
	material, err := NewCurriculumMaterial(
		testCurriculumMaterial, testCurriculumWeekOne, 1,
		CurriculumMaterialDraft{
			Kind: CurriculumMaterialKindRepository, Title: "Lab repository",
			URL:         "https://github.com/Kybern-Nexus/example-lab",
			Description: "Starter repository for the weekly lab.",
		}, at,
	)
	if err != nil {
		t.Fatalf("NewCurriculumMaterial() error = %v", err)
	}
	first, err := NewCurriculumWeek(
		testCurriculumWeekOne, testCurriculumContentVersion, 1,
		"Linux foundations", "Command-line and operating-system fundamentals.",
		[]CurriculumMaterial{material}, at,
	)
	if err != nil {
		t.Fatalf("NewCurriculumWeek() error = %v", err)
	}
	second, err := NewCurriculumWeek(
		testCurriculumWeekTwo, testCurriculumContentVersion, 2,
		"Networking", "Protocols and troubleshooting.", nil, at,
	)
	if err != nil {
		t.Fatalf("NewCurriculumWeek() error = %v", err)
	}
	content, err := NewCurriculumContent(
		testCurriculumContentVersion, []CurriculumWeek{first, second}, at,
	)
	if err != nil {
		t.Fatalf("NewCurriculumContent() error = %v", err)
	}
	if !content.ReadyForReview() || len(content.Weeks) != 2 ||
		len(content.Weeks[0].Materials) != 1 {
		t.Fatalf("curriculum content = %+v", content)
	}
}

func TestCurriculumContentRequiresContiguousOrdering(t *testing.T) {
	at := time.Date(2026, time.August, 18, 15, 0, 0, 0, time.UTC)
	week, err := NewCurriculumWeek(
		testCurriculumWeekOne, testCurriculumContentVersion, 2,
		"Networking", "", nil, at,
	)
	if err != nil {
		t.Fatalf("NewCurriculumWeek() error = %v", err)
	}
	_, err = NewCurriculumContent(
		testCurriculumContentVersion, []CurriculumWeek{week}, at,
	)
	assertInvalidAcademyField(t, err, "curriculum_week_position")
}

func TestCurriculumMaterialRejectsUnsafeURLs(t *testing.T) {
	at := time.Date(2026, time.August, 18, 15, 0, 0, 0, time.UTC)
	for _, value := range []string{
		"http://example.com/material",
		"https://user:password@example.com/material",
		"https://example.com/material#token",
		"/relative/material",
	} {
		_, err := NewCurriculumMaterial(
			testCurriculumMaterial, testCurriculumWeekOne, 1,
			CurriculumMaterialDraft{
				Kind: CurriculumMaterialKindLink, Title: "Material", URL: value,
			}, at,
		)
		if !errors.Is(err, ErrInvalidModel) {
			t.Errorf("NewCurriculumMaterial(%q) error = %v", value, err)
		}
	}
}

func TestEmptyCurriculumContentIsNotReadyForReview(t *testing.T) {
	content, err := NewCurriculumContent(
		testCurriculumContentVersion, nil,
		time.Date(2026, time.August, 18, 15, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatalf("NewCurriculumContent() error = %v", err)
	}
	if content.ReadyForReview() {
		t.Fatal("empty curriculum content is ready for review")
	}
}
