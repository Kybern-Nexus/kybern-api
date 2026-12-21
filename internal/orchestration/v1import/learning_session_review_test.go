package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/google/uuid"
)

func learningReviewFixture() LearningSessionReview {
	c := LearningSessionReview{Config: validConfig(), TargetSchemaVersion: AcademyApplyTargetVersion, ReviewedAt: time.Now().UTC().Add(-time.Minute)}
	c.Scope = LearningSessionScope
	c.CutoverAt = time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	c.SourceRows = 1
	c.Sessions = []LearningSessionDecision{{SourceID: "1", Disposition: "import", DurationMinutes: 60, EvidenceRef: "learning/session-1", Creator: &LearningActorEvidence{SourceTable: "users", SourceID: "1", UserID: uuid.NewString(), EvidenceRef: "learning/original-author"}}}
	return c
}

func TestLearningReviewRequiresExplicitBoundedDecisions(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	verify := func(c LearningSessionReview) error {
		raw, _ := json.Marshal(c)
		_, err := VerifyLearningSessions(raw, ed25519.Sign(key, raw), pub, time.Now())
		return err
	}
	if err := verify(learningReviewFixture()); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*LearningSessionReview){
		"missing author":     func(c *LearningSessionReview) { c.Sessions[0].Creator = nil },
		"missing duration":   func(c *LearningSessionReview) { c.Sessions[0].DurationMinutes = 0 },
		"long duration":      func(c *LearningSessionReview) { c.Sessions[0].DurationMinutes = 721 },
		"wrong schema":       func(c *LearningSessionReview) { c.TargetSchemaVersion-- },
		"production target":  func(c *LearningSessionReview) { c.TargetDatabase = "kybern_v2" },
		"omitted decision":   func(c *LearningSessionReview) { c.SourceRows++ },
		"duplicate decision": func(c *LearningSessionReview) { c.Sessions = append(c.Sessions, c.Sessions[0]); c.SourceRows++ },
		"hold with import fields": func(c *LearningSessionReview) {
			c.Sessions[0].Disposition = "hold"
			c.Sessions[0].HoldReason = "missing_evidence"
		},
		"invented publication": func(c *LearningSessionReview) {
			c.Sessions[0].Recording = &LearningRecordingDecision{Disposition: "publish"}
		},
		"alias missing session": func(c *LearningSessionReview) {
			c.WeekRecordings = []LearningWeekRecordingDecision{{SourceID: "1", SessionSourceID: "2", Disposition: "alias", EvidenceRef: "learning/alias"}}
			c.SourceRows++
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := learningReviewFixture()
			mutate(&c)
			if verify(c) == nil {
				t.Fatal("accepted unsafe review")
			}
		})
	}
	c := learningReviewFixture()
	raw, _ := json.Marshal(c)
	v, err := VerifyLearningSessions(raw, ed25519.Sign(key, raw), pub, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RunLearningSessions(t.Context(), v, "", "", "apply"); err != ErrConfig {
		t.Fatal("validation review reached writes", err)
	}
	c.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	renewal, _ := json.Marshal(c)
	renewed, err := VerifyLearningSessions(renewal, ed25519.Sign(key, renewal), pub, time.Now())
	if err != nil || renewed.digest != v.digest {
		t.Fatal("expiry renewal changed intent", err)
	}
	if _, err := VerifyLearningSessions(append(raw, ' '), ed25519.Sign(key, raw), pub, time.Now()); err == nil {
		t.Fatal("accepted substituted review bytes")
	}
}

func TestLearningProjectionDoesNotInventHistoryOrPublishLockedMedia(t *testing.T) {
	c := learningReviewFixture()
	at := c.CutoverAt.Add(-2 * time.Hour)
	created := at.Add(-time.Minute)
	str := func(s string) *string { return &s }
	row := learningSessionRow{ID: str("1"), WeekID: str("1"), Title: str(" Original title "), SessionDate: &at, ScheduledAt: &at, CreatedAt: &created, Status: str("archived"), MeetingURL: str(""), RecordingURL: str(""), Visibility: str("published"), ReminderSent: str("false")}
	project := func(c LearningSessionReview, row learningSessionRow) (academy.LegacySessionGraph, int, error) {
		return learningSessionGraph(c, c.Sessions[0], row, academy.CourseID(uuid.NewString()), academy.CurriculumVersionID(uuid.NewString()), academy.CurriculumWeekID(uuid.NewString()))
	}
	g, counts, err := project(c, row)
	if err != nil || counts != 0 || g.Session.MeetingURL != "" || g.Session.Title != "Original title" {
		t.Fatalf("projection: %+v %d %v", g, counts, err)
	}
	for name, mutate := range map[string]func(*LearningSessionReview, *learningSessionRow){
		"future end": func(_ *LearningSessionReview, r *learningSessionRow) {
			now := time.Now().UTC()
			r.ScheduledAt = &now
			r.SessionDate = &now
		},
		"missing original creation": func(_ *LearningSessionReview, r *learningSessionRow) { r.CreatedAt = nil },
		"unsafe meeting URL":        func(_ *LearningSessionReview, r *learningSessionRow) { r.MeetingURL = str("http://unsafe.test") },
		"stale live status":         func(_ *LearningSessionReview, r *learningSessionRow) { r.Status = str("live") },
		"unreviewed media": func(_ *LearningSessionReview, r *learningSessionRow) {
			r.RecordingURL = str("https://recordings.example.test/private")
		},
		"unreviewed schedule conflict": func(_ *LearningSessionReview, r *learningSessionRow) {
			other := at.Add(time.Hour)
			r.SessionDate = &other
		},
		"locked recording": func(c *LearningSessionReview, r *learningSessionRow) {
			r.Visibility = str("locked")
			r.RecordingURL = str("https://recordings.example.test/private")
			c.Sessions[0].Recording = &LearningRecordingDecision{Disposition: "publish", PublishedAt: &at, Publisher: c.Sessions[0].Creator}
		},
	} {
		t.Run(name, func(t *testing.T) {
			review := learningReviewFixture()
			source := row
			mutate(&review, &source)
			if _, _, err := project(review, source); err == nil {
				t.Fatal("accepted unreviewed history")
			}
		})
	}
	c.Sessions[0].UseStartsAtForInvalidCreatedAt = true
	row.CreatedAt = nil
	row.ScheduledAt = nil
	if _, fallbacks, err := project(c, row); err != nil || fallbacks != 2 {
		t.Fatalf("explicit timestamp fallbacks: %d %v", fallbacks, err)
	}
}
