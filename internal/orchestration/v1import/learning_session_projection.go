package v1import

import (
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/google/uuid"
)

func learningID(c Config, table, source, target string) string {
	return uuid.NewSHA1(uuid.MustParse(c.Namespace), []byte("kybern-v1/learning-sessions/v1\x00"+table+"\x00"+source+"\x00"+target)).String()
}

// Project only ended sessions. V1 has no end time or attributable authors, so
// duration and attribution must come from the signed source-bound review.
func learningSessionGraph(c LearningSessionReview, d LearningSessionDecision, row learningSessionRow, course academy.CourseID, version academy.CurriculumVersionID, week academy.CurriculumWeekID) (academy.LegacySessionGraph, int, error) {
	g := academy.LegacySessionGraph{SourceID: d.SourceID, CutoverAt: c.CutoverAt, ImportedByUserID: academy.UserID(c.ActorID)}
	starts := row.ScheduledAt
	fallbacks := 0
	if starts == nil {
		starts = row.SessionDate
		fallbacks++
	}
	if starts == nil || !projectionDate(*starts) {
		return g, 0, ErrSource
	}
	if row.ScheduledAt != nil && row.SessionDate != nil {
		delta := row.ScheduledAt.Sub(*row.SessionDate)
		if delta < 0 {
			delta = -delta
		}
		if (delta > time.Duration(c.ScheduleToleranceSeconds)*time.Second) != d.AcceptScheduleDifference {
			return g, 0, ErrSource
		}
	} else if d.AcceptScheduleDifference {
		return g, 0, ErrSource
	}
	status := stringValue(row.Status)
	if status != "archived" && status != "scheduled" && status != "live" {
		return g, 0, ErrSource
	}
	if (status != "archived") != d.AcceptDerivedCompleted {
		return g, 0, ErrSource
	}
	created := row.CreatedAt
	invalid := created == nil || !projectionDate(*created) || created.After(*starts)
	if invalid != d.UseStartsAtForInvalidCreatedAt {
		return g, 0, ErrSource
	}
	if invalid {
		created = starts
		fallbacks++
	}
	if row.Visibility == nil || (*row.Visibility != "published" && *row.Visibility != "locked") {
		return g, 0, ErrSource
	}
	if row.ReminderSent != nil && *row.ReminderSent != "true" && *row.ReminderSent != "false" {
		return g, 0, ErrSource
	}
	if d.Creator == nil {
		return g, 0, ErrConfig
	}
	g.Session = academy.ClassSession{ID: academy.ClassSessionID(learningID(c.Config, "class_sessions", d.SourceID, "academy.class_sessions")), CourseID: course, CurriculumVersionID: version, CurriculumWeekID: week, Title: strings.TrimSpace(stringValue(row.Title)), MeetingURL: stringValue(row.MeetingURL), StartsAt: starts.UTC(), EndsAt: starts.Add(time.Duration(d.DurationMinutes) * time.Minute).UTC(), CreatedByUserID: academy.UserID(d.Creator.UserID), CreatedAt: created.UTC(), UpdatedAt: created.UTC()}
	if g.Session.EndsAt.After(c.CutoverAt) {
		return g, 0, ErrSource
	}
	raw := stringValue(row.RecordingURL)
	if (raw != "") != (d.Recording != nil) {
		return g, 0, ErrSource
	}
	if d.Recording != nil && d.Recording.Disposition == "publish" {
		if *row.Visibility != "published" {
			return g, 0, ErrSource
		}
		r, err := learningRecording(c, "class_sessions", d.SourceID, raw, d.Recording, g.Session, 1)
		if err != nil {
			return g, 0, err
		}
		g.Recordings = append(g.Recordings, r)
	}
	if g.Validate() != nil {
		return g, 0, ErrSource
	}
	return g, fallbacks, nil
}

func learningRecording(c LearningSessionReview, table, source, raw string, d *LearningRecordingDecision, s academy.ClassSession, position int) (academy.SessionRecording, error) {
	if d == nil || d.Disposition != "publish" || d.Publisher == nil || d.PublishedAt == nil {
		return academy.SessionRecording{}, ErrConfig
	}
	r := academy.SessionRecording{ID: academy.SessionRecordingID(learningID(c.Config, table, source, "academy.class_session_recordings")), SessionID: s.ID, Position: position, Title: s.Title, URL: strings.TrimSpace(raw), PublishedByUserID: academy.UserID(d.Publisher.UserID), PublishedAt: d.PublishedAt.UTC()}
	if r.Validate() != nil || r.PublishedAt.Before(s.StartsAt) || r.PublishedAt.After(c.CutoverAt) {
		return academy.SessionRecording{}, ErrSource
	}
	return r, nil
}
