package academy

import (
	"net/url"
	"time"
)

const (
	maximumClassSessionTitle     = 200
	maximumSessionURL            = 2048
	maximumSessionRecordingTitle = 200
	MaximumSessionRecordings     = 20
	minimumClassSessionDuration  = 15 * time.Minute
	maximumClassSessionDuration  = 12 * time.Hour
)

type ClassSessionStatus string

const (
	ClassSessionStatusScheduled ClassSessionStatus = "scheduled"
	ClassSessionStatusLive      ClassSessionStatus = "live"
	ClassSessionStatusCompleted ClassSessionStatus = "completed"
	ClassSessionStatusCancelled ClassSessionStatus = "cancelled"
)

type ClassSession struct {
	ID                  ClassSessionID
	CourseID            CourseID
	CurriculumVersionID CurriculumVersionID
	CurriculumWeekID    CurriculumWeekID
	Title               string
	MeetingURL          string
	StartsAt            time.Time
	EndsAt              time.Time
	CreatedByUserID     UserID
	CancelledAt         *time.Time
	CancellationReason  string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type ClassSessionReschedule struct {
	ID               ClassSessionRescheduleID
	SessionID        ClassSessionID
	ActorID          UserID
	PreviousStartsAt time.Time
	PreviousEndsAt   time.Time
	NewStartsAt      time.Time
	NewEndsAt        time.Time
	Reason           string
	CreatedAt        time.Time
}

type SessionRecording struct {
	ID                SessionRecordingID
	SessionID         ClassSessionID
	Position          int
	Title             string
	URL               string
	PublishedByUserID UserID
	PublishedAt       time.Time
}

func NewClassSession(
	id ClassSessionID,
	courseID CourseID,
	versionID CurriculumVersionID,
	weekID CurriculumWeekID,
	title string,
	meetingURL string,
	startsAt time.Time,
	endsAt time.Time,
	createdBy UserID,
	createdAt time.Time,
) (ClassSession, error) {
	// Live scheduling always requires a usable meeting link. Structural reads
	// may represent unknown links in receipt-backed historical sessions.
	if err := validateSecureSessionURL("meeting_url", meetingURL); err != nil {
		return ClassSession{}, err
	}
	session := ClassSession{
		ID: id, CourseID: courseID, CurriculumVersionID: versionID,
		CurriculumWeekID: weekID, Title: title, MeetingURL: meetingURL,
		StartsAt: startsAt.UTC(), EndsAt: endsAt.UTC(),
		CreatedByUserID: createdBy, CreatedAt: createdAt.UTC(), UpdatedAt: createdAt.UTC(),
	}
	if err := session.Validate(); err != nil {
		return ClassSession{}, err
	}
	return session, nil
}

func (session ClassSession) Validate() error {
	if err := validateClassSessionID(session.ID); err != nil {
		return err
	}
	if err := validateCourseID(session.CourseID); err != nil {
		return err
	}
	if err := validateCurriculumVersionID(session.CurriculumVersionID); err != nil {
		return err
	}
	if err := validateCurriculumWeekID(session.CurriculumWeekID); err != nil {
		return err
	}
	if err := validateUserID("created_by_user_id", session.CreatedByUserID); err != nil {
		return err
	}
	if err := validateText("class_session_title", session.Title, true, maximumClassSessionTitle); err != nil {
		return err
	}
	if err := validateSecureSessionURL("meeting_url", session.MeetingURL); session.MeetingURL != "" && err != nil {
		return err
	}
	if session.StartsAt.IsZero() {
		return invalidField("starts_at", "is required")
	}
	if session.EndsAt.IsZero() || !session.EndsAt.After(session.StartsAt) {
		return invalidField("ends_at", "must follow starts_at")
	}
	duration := session.EndsAt.Sub(session.StartsAt)
	if duration < minimumClassSessionDuration || duration > maximumClassSessionDuration {
		return invalidField("class_session_duration", "must be between 15 minutes and 12 hours")
	}
	if err := validateTimeline(session.CreatedAt, session.UpdatedAt); err != nil {
		return err
	}
	if session.CancelledAt == nil {
		if session.CancellationReason != "" {
			return invalidField("cancellation_reason", "requires cancelled_at")
		}
		return nil
	}
	if err := validateWithinTimeline("cancelled_at", *session.CancelledAt, session.CreatedAt, session.UpdatedAt); err != nil {
		return err
	}
	if !session.CancelledAt.Before(session.EndsAt) {
		return invalidField("cancelled_at", "must precede ends_at")
	}
	return validateReason("cancellation_reason", session.CancellationReason)
}

func (session ClassSession) Status(at time.Time) ClassSessionStatus {
	if session.CancelledAt != nil {
		return ClassSessionStatusCancelled
	}
	at = at.UTC()
	if at.Before(session.StartsAt) {
		return ClassSessionStatusScheduled
	}
	if at.Before(session.EndsAt) {
		return ClassSessionStatusLive
	}
	return ClassSessionStatusCompleted
}

func (session ClassSession) Reschedule(startsAt, endsAt, at time.Time) (ClassSession, error) {
	if session.Status(at) != ClassSessionStatusScheduled {
		return ClassSession{}, ErrClassSessionConflict
	}
	session.StartsAt, session.EndsAt, session.UpdatedAt = startsAt.UTC(), endsAt.UTC(), at.UTC()
	if err := session.Validate(); err != nil {
		return ClassSession{}, err
	}
	return session, nil
}

func (session ClassSession) Cancel(reason string, at time.Time) (ClassSession, error) {
	if session.Status(at) == ClassSessionStatusCancelled || session.Status(at) == ClassSessionStatusCompleted {
		return ClassSession{}, ErrClassSessionConflict
	}
	cancelledAt := at.UTC()
	session.CancelledAt, session.CancellationReason, session.UpdatedAt = &cancelledAt, reason, cancelledAt
	if err := session.Validate(); err != nil {
		return ClassSession{}, err
	}
	return session, nil
}

func (recording SessionRecording) Validate() error {
	if err := validateSessionRecordingID(recording.ID); err != nil {
		return err
	}
	if err := validateClassSessionID(recording.SessionID); err != nil {
		return err
	}
	if recording.Position < 1 || recording.Position > MaximumSessionRecordings {
		return invalidField("session_recording_position", "must be between 1 and 20")
	}
	if err := validateText("session_recording_title", recording.Title, true, maximumSessionRecordingTitle); err != nil {
		return err
	}
	if err := validateSecureSessionURL("session_recording_url", recording.URL); err != nil {
		return err
	}
	if err := validateUserID("published_by_user_id", recording.PublishedByUserID); err != nil {
		return err
	}
	if recording.PublishedAt.IsZero() {
		return invalidField("published_at", "is required")
	}
	return nil
}

func (change ClassSessionReschedule) Validate() error {
	if err := validateClassSessionRescheduleID(change.ID); err != nil {
		return err
	}
	if err := validateClassSessionID(change.SessionID); err != nil {
		return err
	}
	if err := validateUserID("actor_id", change.ActorID); err != nil {
		return err
	}
	if change.PreviousStartsAt.IsZero() || change.PreviousEndsAt.IsZero() || !change.PreviousEndsAt.After(change.PreviousStartsAt) {
		return invalidField("previous_schedule", "must contain a valid window")
	}
	if change.NewStartsAt.IsZero() || change.NewEndsAt.IsZero() || !change.NewEndsAt.After(change.NewStartsAt) {
		return invalidField("new_schedule", "must contain a valid window")
	}
	if change.PreviousStartsAt.Equal(change.NewStartsAt) && change.PreviousEndsAt.Equal(change.NewEndsAt) {
		return invalidField("new_schedule", "must differ from the previous window")
	}
	if err := validateReason("reschedule_reason", change.Reason); err != nil {
		return err
	}
	if change.CreatedAt.IsZero() {
		return invalidField("created_at", "is required")
	}
	return nil
}

func validateSecureSessionURL(field, value string) error {
	if err := validateText(field, value, true, maximumSessionURL); err != nil {
		return err
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return invalidField(field, "must be an absolute HTTPS URL without credentials or a fragment")
	}
	return nil
}
