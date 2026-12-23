package v1import

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

const LearningSessionScope = "academy_learning_sessions"

type learningSessionRow struct {
	ID           *string    `json:"id"`
	WeekID       *string    `json:"cohort_week_id"`
	Title        *string    `json:"title"`
	RecordingURL *string    `json:"recording_url"`
	SessionDate  *time.Time `json:"session_date"`
	CreatedAt    *time.Time `json:"created_at"`
	Status       *string    `json:"status"`
	MeetingURL   *string    `json:"meeting_url"`
	ScheduledAt  *time.Time `json:"scheduled_at"`
	Visibility   *string    `json:"visibility_status"`
	ReminderSent *string    `json:"reminder_sent"`
}
type learningAttendanceRow struct {
	ID        *string    `json:"id"`
	SessionID *string    `json:"session_id"`
	StudentID *string    `json:"student_id"`
	JoinedAt  *time.Time `json:"joined_at"`
}
type learningWeekRow struct {
	ID           *string `json:"id"`
	CohortID     *string `json:"cohort_id"`
	RecordingURL *string `json:"recording_url"`
}
type learningStudentRow struct {
	ID       *string `json:"id"`
	CohortID *string `json:"cohort_id"`
}
type learningSessionSource struct {
	Snapshot   Snapshot
	Sessions   map[string]learningSessionRow
	Attendance map[string]learningAttendanceRow
	Weeks      map[string]learningWeekRow
	Students   map[string]learningStudentRow
}
type LearningSessionInspection struct {
	Snapshot              Snapshot `json:"snapshot"`
	Sessions              int      `json:"sessions"`
	Attendance            int      `json:"attendance"`
	WeekRecordings        int      `json:"week_recordings"`
	TargetWritten         bool     `json:"target_written"`
	FullMigrationComplete bool     `json:"full_migration_complete"`
}

func InspectLearningSessions(ctx context.Context, sourceURL string) (LearningSessionInspection, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, tx, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return LearningSessionInspection{}, err
	}
	defer conn.Close(context.Background())
	defer tx.Rollback(context.Background())
	s, err := readLearningSessions(ctx, tx, name)
	if err != nil {
		return LearningSessionInspection{}, err
	}
	return LearningSessionInspection{Snapshot: s.Snapshot, Sessions: len(s.Sessions), Attendance: len(s.Attendance), WeekRecordings: learningWeekRecordingCount(s)}, nil
}

func learningWeekRecordingCount(s learningSessionSource) int {
	n := 0
	for _, w := range s.Weeks {
		if w.RecordingURL != nil && *w.RecordingURL != "" {
			n++
		}
	}
	return n
}

func readLearningSessions(ctx context.Context, tx pgx.Tx, name string) (learningSessionSource, error) {
	s := learningSessionSource{Sessions: map[string]learningSessionRow{}, Attendance: map[string]learningAttendanceRow{}, Weeks: map[string]learningWeekRow{}, Students: map[string]learningStudentRow{}}
	pin := pinForSource(tx)
	s.Snapshot = Snapshot{Scope: LearningSessionScope, SourceCommit: pin.Commit, MigrationTree: pin.MigrationTree, Database: name}
	if _, err := tx.Exec(ctx, `SET LOCAL TIME ZONE 'UTC'; SET LOCAL statement_timeout='10s'`); err != nil {
		return s, ErrSource
	}
	queries := []string{
		`SELECT id::text,cohort_week_id::text,title,recording_url,session_date,created_at,status,meeting_url,scheduled_at,visibility_status,reminder_sent::text FROM public.class_sessions`,
		`SELECT id::text,session_id::text,student_id::text,joined_at FROM public.session_attendance`,
		`SELECT id::text,cohort_id::text,recording_url FROM public.cohort_weeks`,
		`SELECT id::text,cohort_id::text FROM public.students WHERE id IN(SELECT student_id FROM public.session_attendance)`,
	}
	h := sha256.New()
	h.Write([]byte("kybern-v1/learning-session-source/v1\n"))
	var total int64
	for i, q := range queries {
		var count, largest, size int64
		if err := tx.QueryRow(ctx, `SELECT count(*),COALESCE(max(octet_length(row_to_json(s)::text)),0),COALESCE(sum(octet_length(row_to_json(s)::text)),0) FROM (`+q+`) s`).Scan(&count, &largest, &size); err != nil || count > 1000 || largest > 1048576 || size > 16777216-total {
			return s, ErrSource
		}
		total += size
		rows, err := tx.Query(ctx, `SELECT row_to_json(s)::text FROM (`+q+`) s ORDER BY row_to_json(s)::text COLLATE "C"`)
		if err != nil {
			return s, ErrSource
		}
		h.Write([]byte{byte('0' + i), '\n'})
		for rows.Next() {
			var raw string
			if rows.Scan(&raw) != nil {
				rows.Close()
				return s, ErrSource
			}
			h.Write([]byte(raw + "\n"))
			switch i {
			case 0:
				var v learningSessionRow
				if json.Unmarshal([]byte(raw), &v) != nil || !canonicalLegacyInteger(v.ID) {
					rows.Close()
					return s, ErrSource
				}
				if _, ok := s.Sessions[*v.ID]; ok {
					rows.Close()
					return s, ErrSource
				}
				s.Sessions[*v.ID] = v
				s.Snapshot.Rows++
			case 1:
				var v learningAttendanceRow
				if json.Unmarshal([]byte(raw), &v) != nil || !canonicalLegacyInteger(v.ID) {
					rows.Close()
					return s, ErrSource
				}
				if _, ok := s.Attendance[*v.ID]; ok {
					rows.Close()
					return s, ErrSource
				}
				s.Attendance[*v.ID] = v
				s.Snapshot.Rows++
			case 2:
				var v learningWeekRow
				if json.Unmarshal([]byte(raw), &v) != nil || !canonicalLegacyInteger(v.ID) {
					rows.Close()
					return s, ErrSource
				}
				if _, ok := s.Weeks[*v.ID]; ok {
					rows.Close()
					return s, ErrSource
				}
				s.Weeks[*v.ID] = v
				if v.RecordingURL != nil && *v.RecordingURL != "" {
					s.Snapshot.Rows++
				}
			case 3:
				var v learningStudentRow
				if json.Unmarshal([]byte(raw), &v) != nil || !canonicalUUID(stringValue(v.ID)) {
					rows.Close()
					return s, ErrSource
				}
				s.Students[*v.ID] = v
			}
		}
		if rows.Err() != nil {
			rows.Close()
			return s, ErrSource
		}
		rows.Close()
	}
	s.Snapshot.SHA256 = hex.EncodeToString(h.Sum(nil))
	return s, nil
}
