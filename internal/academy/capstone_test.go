package academy

import (
	"errors"
	"testing"
	"time"
)

func TestCapstoneRevisionAndReviewLifecycle(t *testing.T) {
	base := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	enrollment := activeEnrollmentFixture(base)
	draft := CapstoneDraft{Title: "Secure delivery platform", Description: "A production platform with observable recovery controls.", ArchitectureDiagramURL: "https://assets.example.test/diagram.png", LiveDemoURL: "https://demo.example.test", RepositoryURL: "https://github.com/example/platform", LinkedInURL: "https://linkedin.com/in/example", GitHubURL: "https://github.com/example"}
	value, err := NewCapstone(CapstoneID("81000000-0000-4000-8000-000000000001"), enrollment, draft, base.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	first, err := value.Submit(CapstoneRevisionID("81000000-0000-4000-8000-000000000002"), base.Add(2*time.Minute))
	if err != nil || first.RevisionNumber != 1 || value.Status != CapstoneStatusSubmitted {
		t.Fatalf("first revision = %+v capstone=%+v err=%v", first, value, err)
	}
	if _, err := value.Review(CapstoneReviewID("81000000-0000-4000-8000-000000000003"), UserID("81000000-0000-4000-8000-000000000004"), CapstoneReviewChangesRequested, "", value.UpdatedAt, base.Add(3*time.Minute)); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("empty change feedback error = %v", err)
	}
	review, err := value.Review(CapstoneReviewID("81000000-0000-4000-8000-000000000003"), UserID("81000000-0000-4000-8000-000000000004"), CapstoneReviewChangesRequested, "Add recovery evidence.", value.UpdatedAt, base.Add(3*time.Minute))
	if err != nil || review.RevisionID != first.ID || value.Status != CapstoneStatusChangesRequested {
		t.Fatalf("changes review = %+v capstone=%+v err=%v", review, value, err)
	}
	draft.Description = "A production platform with observable recovery controls and exercise evidence."
	if err := value.SaveDraft(draft, value.UpdatedAt.Add(-time.Second), base.Add(4*time.Minute)); !errors.Is(err, ErrConcurrentCapstoneUpdate) {
		t.Fatalf("stale save error = %v", err)
	}
	if err := value.SaveDraft(draft, value.UpdatedAt, base.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	second, err := value.Submit(CapstoneRevisionID("81000000-0000-4000-8000-000000000005"), base.Add(5*time.Minute))
	if err != nil || second.RevisionNumber != 2 {
		t.Fatalf("second revision = %+v err=%v", second, err)
	}
	_, err = value.Review(CapstoneReviewID("81000000-0000-4000-8000-000000000006"), UserID("81000000-0000-4000-8000-000000000004"), CapstoneReviewApproved, "Verified.", value.UpdatedAt, base.Add(6*time.Minute))
	if err != nil || value.Status != CapstoneStatusApproved {
		t.Fatalf("approval capstone=%+v err=%v", value, err)
	}
	if _, err := value.Submit(CapstoneRevisionID("81000000-0000-4000-8000-000000000007"), base.Add(7*time.Minute)); !errors.Is(err, ErrCapstoneConflict) {
		t.Fatalf("approved resubmit error = %v", err)
	}
}

func TestCapstoneRejectsUnsafeURLsAndUsesCollisionSafeSlug(t *testing.T) {
	base := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	enrollment := activeEnrollmentFixture(base)
	for _, repository := range []string{"http://github.com/example/platform", "https://user:secret@example.test/platform", "https://example.test/platform#token"} {
		_, err := NewCapstone(CapstoneID("82000000-0000-4000-8000-000000000001"), enrollment, CapstoneDraft{Title: "Platform", Description: "Graduation capstone.", RepositoryURL: repository}, base.Add(time.Minute))
		if !errors.Is(err, ErrInvalidModel) {
			t.Fatalf("unsafe repository %q error = %v", repository, err)
		}
	}
	first := alumniSlug("Ada Lovelace", GraduationID("82000000-0000-4000-8000-000000000002"))
	second := alumniSlug("Ada Lovelace", GraduationID("82000000-0000-4000-8000-000000000003"))
	if first == second || first != "ada-lovelace-000000000002" {
		t.Fatalf("slugs = %q %q", first, second)
	}
}

func activeEnrollmentFixture(base time.Time) Enrollment {
	activated := base
	return Enrollment{ID: EnrollmentID("80000000-0000-4000-8000-000000000001"), ApplicationID: ApplicationID("80000000-0000-4000-8000-000000000002"), CohortID: CohortID("80000000-0000-4000-8000-000000000003"), CourseID: CourseID("80000000-0000-4000-8000-000000000004"), UserID: UserID("80000000-0000-4000-8000-000000000005"), Status: EnrollmentStatusActive, StatusChangedAt: base, ActivatedAt: &activated, CreatedAt: base, UpdatedAt: base}
}
