package admin

import (
	"context"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const PermissionRead = "admin.notification.read"

var (
	ErrForbidden = errors.New("admin notifications forbidden")
	ErrNotFound  = errors.New("admin notification not found")
	ErrInvalid   = errors.New("invalid admin notification request")
)
var DomainPermissions = []string{"academy.curriculum.review", "academy.course.administer", "academy.instructor.administer", "workforce.member.manage", "consulting.lead.manage"}

type Authorizer interface {
	HasPermission(context.Context, string, string) (bool, error)
}
type Notification struct {
	ID        string     `json:"id"`
	Category  string     `json:"category"`
	Kind      string     `json:"kind"`
	SubjectID string     `json:"subjectId"`
	CreatedAt time.Time  `json:"createdAt"`
	ReadAt    *time.Time `json:"readAt"`
}
type Page struct {
	Items                []Notification
	Total, Limit, Offset int
}
type Service struct {
	db   database.DBTX
	auth Authorizer
}

func NewService(db database.DBTX, auth Authorizer) (*Service, error) {
	if db == nil || auth == nil {
		return nil, ErrInvalid
	}
	return &Service{db, auth}, nil
}
func (s *Service) scope(ctx context.Context, user string) ([]string, error) {
	if _, err := uuid.Parse(user); err != nil {
		return nil, ErrInvalid
	}
	ok, err := s.auth.HasPermission(ctx, user, PermissionRead)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrForbidden
	}
	allowed := []string{}
	for _, key := range DomainPermissions {
		ok, err = s.auth.HasPermission(ctx, user, key)
		if err != nil {
			return nil, err
		}
		if ok {
			allowed = append(allowed, key)
		}
	}
	return allowed, nil
}

const projection = `id::text,category,kind,subject_id::text,created_at,read_at`
const scopeSQL = `recipient_user_id=$1::uuid AND required_permission=ANY($2::text[]) AND created_at<=$3 AND expires_at>$3`

func scan(row pgx.Row) (Notification, error) {
	var n Notification
	err := row.Scan(&n.ID, &n.Category, &n.Kind, &n.SubjectID, &n.CreatedAt, &n.ReadAt)
	return n, err
}
func (s *Service) List(ctx context.Context, user, category string, unread bool, limit, offset int, now time.Time) (Page, error) {
	if limit < 1 || limit > 100 || offset < 0 || now.IsZero() || (category != "" && category != "academy" && category != "people" && category != "consulting") {
		return Page{}, ErrInvalid
	}
	keys, err := s.scope(ctx, user)
	if err != nil {
		return Page{}, err
	}
	condition := scopeSQL + ` AND ($4='' OR category=$4) AND (NOT $5 OR read_at IS NULL)`
	var total int
	if err = s.db.QueryRow(ctx, `SELECT COUNT(*) FROM admin.notifications WHERE `+condition, user, keys, now, category, unread).Scan(&total); err != nil {
		return Page{}, err
	}
	rows, err := s.db.Query(ctx, `SELECT `+projection+` FROM admin.notifications WHERE `+condition+` ORDER BY created_at DESC,id DESC LIMIT $6 OFFSET $7`, user, keys, now, category, unread, limit, offset)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	items := make([]Notification, 0, limit)
	for rows.Next() {
		n, err := scan(rows)
		if err != nil {
			return Page{}, err
		}
		items = append(items, n)
	}
	return Page{items, total, limit, offset}, rows.Err()
}
func (s *Service) Count(ctx context.Context, user string, now time.Time) (int, error) {
	keys, err := s.scope(ctx, user)
	if err != nil {
		return 0, err
	}
	var count int
	err = s.db.QueryRow(ctx, `SELECT COUNT(*) FROM admin.notifications WHERE `+scopeSQL+` AND read_at IS NULL`, user, keys, now).Scan(&count)
	return count, err
}
func (s *Service) MarkRead(ctx context.Context, user, id string, now time.Time) (Notification, error) {
	if _, err := uuid.Parse(id); err != nil {
		return Notification{}, ErrInvalid
	}
	keys, err := s.scope(ctx, user)
	if err != nil {
		return Notification{}, err
	}
	n, err := scan(s.db.QueryRow(ctx, `UPDATE admin.notifications SET read_at=COALESCE(read_at,$3) WHERE `+scopeSQL+` AND id=$4::uuid RETURNING `+projection, user, keys, now, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return n, ErrNotFound
	}
	return n, err
}
func (s *Service) MarkAllRead(ctx context.Context, user string, now time.Time) (int64, error) {
	keys, err := s.scope(ctx, user)
	if err != nil {
		return 0, err
	}
	tag, err := s.db.Exec(ctx, `UPDATE admin.notifications SET read_at=$3 WHERE `+scopeSQL+` AND read_at IS NULL`, user, keys, now)
	return tag.RowsAffected(), err
}

// Insert is a durable idempotent projection port. Recipient policy belongs to orchestration.
func Insert(ctx context.Context, db database.DBTX, eventID, user, category, kind, subject, permission string, at time.Time) error {
	_, err := db.Exec(ctx, `INSERT INTO admin.notifications(source_event_id,recipient_user_id,category,kind,subject_id,required_permission,created_at,expires_at) VALUES($1::uuid,$2::uuid,$3,$4,$5::uuid,$6,$7,$8) ON CONFLICT(source_event_id,recipient_user_id,kind,subject_id) DO NOTHING`, eventID, user, category, kind, subject, permission, at, at.Add(180*24*time.Hour))
	return err
}
