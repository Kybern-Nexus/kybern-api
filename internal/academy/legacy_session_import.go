package academy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

type LegacyAttendanceEvidence struct {
	SourceID string
	Record   AttendanceRecord
}

// LegacySessionGraph is reviewed historical evidence, never a live scheduling
// command. Unknown authors/dates must be resolved by signed review or held.
type LegacySessionGraph struct {
	SourceID         string
	Session          ClassSession
	Recordings       []SessionRecording
	Attendance       []LegacyAttendanceEvidence
	CutoverAt        time.Time
	ImportedByUserID UserID
}

func (LegacySessionGraph) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEGACY LEARNING GRAPH]")
}

func (g LegacySessionGraph) Validate() error {
	s := g.Session
	if g.SourceID == "" || s.Validate() != nil || g.CutoverAt.IsZero() || s.EndsAt.After(g.CutoverAt) || s.CreatedAt.After(s.StartsAt) || s.CancelledAt != nil || validateUserID("imported_by", g.ImportedByUserID) != nil || len(g.Recordings) > MaximumSessionRecordings || len(g.Attendance) > 1000 {
		return ErrInvalidModel
	}
	urls := map[string]bool{}
	users := map[UserID]bool{}
	ids := map[string]bool{}
	for i, r := range g.Recordings {
		if r.Validate() != nil || r.SessionID != s.ID || r.Position != i+1 || r.PublishedAt.Before(s.StartsAt) || r.PublishedAt.After(g.CutoverAt) || urls[r.URL] || ids[string(r.ID)] {
			return ErrInvalidModel
		}
		urls[r.URL] = true
		ids[string(r.ID)] = true
	}
	for _, a := range g.Attendance {
		r := a.Record
		if a.SourceID == "" || r.Validate() != nil || r.SessionID != s.ID || r.CourseID != s.CourseID || !r.FirstJoinedAt.Equal(r.LastJoinedAt) || r.FirstJoinedAt.Before(s.StartsAt.Add(-AttendanceEarlyJoinWindow)) || !r.LastJoinedAt.Before(s.EndsAt) || r.LastJoinedAt.After(g.CutoverAt) || users[r.UserID] || ids[string(r.ID)] {
			return ErrInvalidModel
		}
		users[r.UserID] = true
		ids[string(r.ID)] = true
	}
	return nil
}

func (g LegacySessionGraph) Digest() [32]byte { raw, _ := json.Marshal(g); return sha256.Sum256(raw) }

// LegacySessionRoute reads the exact approved week/course relationship. It
// allows archived courses for historical records without changing live gates.
func LegacySessionRoute(ctx context.Context, tx database.Transaction, id CurriculumWeekID) (CourseID, CurriculumVersionID, time.Time, time.Time, error) {
	var course, version string
	var starts, ends time.Time
	err := tx.QueryRow(ctx, `SELECT c.id::text,v.id::text,h.starts_at,h.ends_at FROM academy.curriculum_weeks w JOIN academy.curriculum_versions v ON v.id=w.curriculum_version_id JOIN academy.courses c ON c.id=v.course_id JOIN academy.cohorts h ON h.id=c.cohort_id WHERE w.id=$1::uuid AND v.status='approved'`, id).Scan(&course, &version, &starts, &ends)
	return CourseID(course), CurriculumVersionID(version), starts, ends, err
}

func ImportLegacySession(ctx context.Context, tx database.Transaction, g LegacySessionGraph) error {
	if tx == nil || g.Validate() != nil {
		return ErrInvalidModel
	}
	s := g.Session
	digest := g.Digest()
	if _, err := tx.Exec(ctx, `INSERT INTO academy.class_sessions(id,course_id,curriculum_version_id,curriculum_week_id,title,meeting_url,starts_at,ends_at,created_by_user_id,cancelled_at,cancellation_reason,created_at,updated_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7,$8,$9::uuid,NULL,'',$10,$11)`, s.ID, s.CourseID, s.CurriculumVersionID, s.CurriculumWeekID, s.Title, s.MeetingURL, s.StartsAt, s.EndsAt, s.CreatedByUserID, s.CreatedAt, s.UpdatedAt); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO academy.legacy_session_receipts(session_id,source_id,initial_digest,cutover_at,imported_by_user_id,course_id,curriculum_version_id,curriculum_week_id,title,meeting_url,starts_at,ends_at,created_by_user_id,source_created_at) VALUES($1::uuid,$2,$3,$4,$5::uuid,$6::uuid,$7::uuid,$8::uuid,$9,$10,$11,$12,$13::uuid,$14)`, s.ID, g.SourceID, digest[:], g.CutoverAt, g.ImportedByUserID, s.CourseID, s.CurriculumVersionID, s.CurriculumWeekID, s.Title, s.MeetingURL, s.StartsAt, s.EndsAt, s.CreatedByUserID, s.CreatedAt); err != nil {
		return err
	}
	for _, r := range g.Recordings {
		if _, err := tx.Exec(ctx, `INSERT INTO academy.class_session_recordings(id,session_id,position,title,url,published_by_user_id,published_at) VALUES($1::uuid,$2::uuid,$3,$4,$5,$6::uuid,$7)`, r.ID, r.SessionID, r.Position, r.Title, r.URL, r.PublishedByUserID, r.PublishedAt); err != nil {
			return err
		}
	}
	for _, a := range g.Attendance {
		r := a.Record
		if _, err := tx.Exec(ctx, `INSERT INTO academy.attendance_records(id,session_id,enrollment_id,course_id,user_id,first_joined_at,last_joined_at,created_at,updated_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6,$6,$6,$6)`, r.ID, r.SessionID, r.EnrollmentID, r.CourseID, r.UserID, r.FirstJoinedAt); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO academy.legacy_attendance_receipts(attendance_id,source_id,initial_digest,cutover_at,imported_by_user_id,session_id,enrollment_id,course_id,user_id,joined_at) VALUES($1::uuid,$2,$3,$4,$5::uuid,$6::uuid,$7::uuid,$8::uuid,$9::uuid,$10)`, r.ID, a.SourceID, digest[:], g.CutoverAt, g.ImportedByUserID, r.SessionID, r.EnrollmentID, r.CourseID, r.UserID, r.FirstJoinedAt); err != nil {
			return err
		}
	}
	return nil
}

func InspectLegacySession(ctx context.Context, tx database.Transaction, g LegacySessionGraph) (bool, error) {
	if tx == nil || g.Validate() != nil {
		return false, ErrInvalidModel
	}
	s := g.Session
	digest := g.Digest()
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.legacy_session_receipts r JOIN academy.class_sessions s ON s.id=r.session_id WHERE r.session_id=$1::uuid AND r.source_id=$2 AND r.initial_digest=$3 AND s.course_id=$4::uuid AND s.curriculum_version_id=$5::uuid AND s.curriculum_week_id=$6::uuid AND s.title=$7 AND s.meeting_url=$8 AND s.starts_at=$9 AND s.ends_at=$10 AND s.created_by_user_id=$11::uuid AND s.created_at=$12 AND s.cancelled_at IS NULL)`, s.ID, g.SourceID, digest[:], s.CourseID, s.CurriculumVersionID, s.CurriculumWeekID, s.Title, s.MeetingURL, s.StartsAt, s.EndsAt, s.CreatedByUserID, s.CreatedAt).Scan(&ok)
	if err != nil || !ok {
		return false, err
	}
	for _, r := range g.Recordings {
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.class_session_recordings WHERE id=$1::uuid AND session_id=$2::uuid AND position=$3 AND title=$4 AND url=$5 AND published_by_user_id=$6::uuid AND published_at=$7)`, r.ID, r.SessionID, r.Position, r.Title, r.URL, r.PublishedByUserID, r.PublishedAt).Scan(&ok)
		if err != nil || !ok {
			return false, err
		}
	}
	for _, a := range g.Attendance {
		r := a.Record
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.legacy_attendance_receipts p JOIN academy.attendance_records a ON a.id=p.attendance_id WHERE p.attendance_id=$1::uuid AND p.source_id=$2 AND p.initial_digest=$3 AND a.session_id=$4::uuid AND a.enrollment_id=$5::uuid AND a.course_id=$6::uuid AND a.user_id=$7::uuid AND a.first_joined_at=$8 AND a.last_joined_at>=$8 AND a.created_at=$8)`, r.ID, a.SourceID, digest[:], r.SessionID, r.EnrollmentID, r.CourseID, r.UserID, r.FirstJoinedAt).Scan(&ok)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}
