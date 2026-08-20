package academy

import (
	"errors"
	"strings"
	"testing"
)

func TestDiscussionDraftAcceptsBoundedExplicitArtifacts(t *testing.T) {
	actor := UserID("10000000-0000-4000-8000-000000000001")
	draft := DiscussionThreadDraft{
		Title: "Readiness probe debugging", Content: "How should I diagnose this failure?", Category: DiscussionCategoryDebugging,
		Media: []DiscussionMediaInput{{
			ObjectKey: "discussions/" + string(actor) + "/opaque-object", Filename: "probe.log",
			ContentType: "text/plain", SizeBytes: MaximumDiscussionMediaBytes, SHA256: strings.Repeat("a", 64),
		}},
		MentionUserIDs: []UserID{"20000000-0000-4000-8000-000000000002"},
	}
	if err := validateDiscussionThreadDraft(draft, actor); err != nil {
		t.Fatalf("valid discussion draft: %v", err)
	}
}

func TestDiscussionDraftRejectsUnsafeOrAmbiguousArtifacts(t *testing.T) {
	actor := UserID("10000000-0000-4000-8000-000000000001")
	valid := DiscussionMediaInput{
		ObjectKey: "discussions/" + string(actor) + "/opaque-object", Filename: "probe.log",
		ContentType: "text/plain", SizeBytes: 1, SHA256: strings.Repeat("a", 64),
	}
	tests := []struct {
		name     string
		media    DiscussionMediaInput
		mentions []UserID
	}{
		{name: "foreign object", media: func() DiscussionMediaInput {
			value := valid
			value.ObjectKey = "discussions/20000000-0000-4000-8000-000000000002/object"
			return value
		}()},
		{name: "traversal", media: func() DiscussionMediaInput { value := valid; value.ObjectKey += "/../secret"; return value }()},
		{name: "path filename", media: func() DiscussionMediaInput { value := valid; value.Filename = "logs/probe.log"; return value }()},
		{name: "mixed-case type", media: func() DiscussionMediaInput { value := valid; value.ContentType = "Text/Plain"; return value }()},
		{name: "oversized", media: func() DiscussionMediaInput {
			value := valid
			value.SizeBytes = MaximumDiscussionMediaBytes + 1
			return value
		}()},
		{name: "bad digest", media: func() DiscussionMediaInput { value := valid; value.SHA256 = strings.Repeat("A", 64); return value }()},
		{name: "self mention", media: valid, mentions: []UserID{actor}},
		{name: "duplicate mention", media: valid, mentions: []UserID{"20000000-0000-4000-8000-000000000002", "20000000-0000-4000-8000-000000000002"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			draft := DiscussionReplyDraft{Content: "A bounded reply.", Media: []DiscussionMediaInput{test.media}, MentionUserIDs: test.mentions}
			if err := validateDiscussionReplyDraft(draft, actor); !errors.Is(err, ErrInvalidModel) {
				t.Fatalf("invalid discussion artifacts error = %v", err)
			}
		})
	}
}

func TestDiscussionEnumsAndRemovalReasonAreClosedAndBounded(t *testing.T) {
	actor := UserID("10000000-0000-4000-8000-000000000001")
	if err := validateDiscussionThreadDraft(DiscussionThreadDraft{Title: "Question", Content: "Content", Category: "announcement"}, actor); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("unknown category error = %v", err)
	}
	if DiscussionReactionType("fire").valid() {
		t.Fatal("unknown reaction type is valid")
	}
	if err := validateDiscussionRemoval(strings.Repeat("x", maximumDiscussionRemoval+1)); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("oversized removal reason error = %v", err)
	}
}
