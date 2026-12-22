package academy

import (
	"context"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/media"
)

// HistoricalLearning is a private read-only snapshot, not permission to join,
// submit work, or participate in a completed course.
type HistoricalLearning struct {
	Items  []HistoricalSession `json:"items"`
	Limit  int                 `json:"limit"`
	Offset int                 `json:"offset"`
}
type HistoricalSession struct {
	ID              string                `json:"id"`
	Title           string                `json:"title"`
	StartsAt        time.Time             `json:"startsAt"`
	EndsAt          time.Time             `json:"endsAt"`
	SourceCutoverAt time.Time             `json:"sourceCutoverAt"`
	Recordings      []HistoricalRecording `json:"recordings"`
	FirstJoinedAt   *time.Time            `json:"firstJoinedAt,omitempty"`
}
type HistoricalRecording struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
}
type LearningHistoryService struct {
	db            AdministrationDatabase
	media         media.Storage
	mediaBucket   string
	downloadSlots chan struct{}
}

func (s *LearningHistoryService) ConfigureMedia(storage media.Storage, bucket string) {
	s.media = storage
	s.mediaBucket = bucket
}

func NewLearningHistoryService(db AdministrationDatabase) *LearningHistoryService {
	return &LearningHistoryService{db: db, downloadSlots: make(chan struct{}, 2)}
}

func (s *LearningHistoryService) Mine(ctx context.Context, actor UserID, enrollment EnrollmentID, limit, offset int) (HistoricalLearning, error) {
	r := HistoricalLearning{Items: []HistoricalSession{}, Limit: limit, Offset: offset}
	if validateUserID("actor_id", actor) != nil || validateEnrollmentID(enrollment) != nil || limit < 1 || limit > 100 || offset < 0 || offset > 100000 {
		return r, ErrInvalidModel
	}
	if s == nil || s.db == nil {
		return r, ErrClassSessionUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err := s.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY`); err != nil {
			return err
		}
		var eligible bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.enrollments WHERE id=$1::uuid AND user_id=$2::uuid AND status IN('active','completed') AND payment_lock_id IS NULL)`, enrollment, actor).Scan(&eligible); err != nil {
			return err
		}
		if !eligible {
			return ErrEnrollmentNotFound
		}
		rows, err := tx.Query(ctx, `SELECT s.id::text,s.title,s.starts_at,s.ends_at,r.cutover_at,a.first_joined_at FROM academy.class_sessions s JOIN academy.legacy_session_receipts r ON r.session_id=s.id JOIN academy.enrollments e ON e.course_id=s.course_id LEFT JOIN academy.attendance_records a ON a.session_id=s.id AND a.enrollment_id=e.id AND a.user_id=e.user_id WHERE e.id=$1::uuid AND e.user_id=$2::uuid AND s.cancelled_at IS NULL ORDER BY s.starts_at,s.id LIMIT $3 OFFSET $4`, enrollment, actor, limit, offset)
		if err != nil {
			return err
		}
		for rows.Next() {
			var item HistoricalSession
			item.Recordings = []HistoricalRecording{}
			if err := rows.Scan(&item.ID, &item.Title, &item.StartsAt, &item.EndsAt, &item.SourceCutoverAt, &item.FirstJoinedAt); err != nil {
				rows.Close()
				return err
			}
			r.Items = append(r.Items, item)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		// One bounded page query and one recording query; no N+1 per-session reads.
		ids := make([]string, 0, len(r.Items))
		indexes := map[string]int{}
		for i, item := range r.Items {
			ids = append(ids, item.ID)
			indexes[item.ID] = i
		}
		if len(ids) == 0 {
			return nil
		}
		rows, err = tx.Query(ctx, `SELECT session_id::text,id::text,title,url FROM academy.class_session_recordings WHERE session_id=ANY($1::uuid[]) ORDER BY session_id,position`, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var session string
			var rec HistoricalRecording
			if err := rows.Scan(&session, &rec.ID, &rec.Title, &rec.URL); err != nil {
				return err
			}
			i := indexes[session]
			r.Items[i].Recordings = append(r.Items[i].Recordings, rec)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return HistoricalLearning{}, err
	}
	return r, nil
}
