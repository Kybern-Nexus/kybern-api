package academy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

const NotificationRetention = 180 * 24 * time.Hour

var (
	ErrNotificationNotFound    = errors.New("academy notification not found")
	ErrNotificationConflict    = errors.New("academy notification preference conflict")
	ErrNotificationUnavailable = errors.New("academy notifications are unavailable")
)

type NotificationID string
type NotificationCategory string
type NotificationKind string
type NotificationSubjectType string

const (
	NotificationCategoryCourseUpdates NotificationCategory = "course_updates"
	NotificationCategoryCoursework    NotificationCategory = "coursework"
	NotificationCategoryDiscussions   NotificationCategory = "discussions"
)

type Notification struct {
	ID              NotificationID
	SourceEventID   string
	RecipientUserID UserID
	ActorUserID     *UserID
	Category        NotificationCategory
	Kind            NotificationKind
	CourseID        *CourseID
	SubjectType     NotificationSubjectType
	SubjectID       string
	CreatedAt       time.Time
	ReadAt          *time.Time
	ExpiresAt       time.Time
}

type NotificationPage struct {
	Items  []Notification
	Total  int
	Limit  int
	Offset int
}

type NotificationPreferences struct {
	UserID             UserID
	CourseUpdatesInApp bool
	CourseUpdatesEmail bool
	CourseworkInApp    bool
	CourseworkEmail    bool
	DiscussionsInApp   bool
	DiscussionsEmail   bool
	Version            int
	UpdatedAt          time.Time
}

type ReplaceNotificationPreferencesInput struct {
	UserID             UserID
	ExpectedVersion    int
	CourseUpdatesInApp bool
	CourseUpdatesEmail bool
	CourseworkInApp    bool
	CourseworkEmail    bool
	DiscussionsInApp   bool
	DiscussionsEmail   bool
}

type NotificationService struct{ db database.DBTX }

func NewPostgreSQLNotificationService(db database.DBTX) (*NotificationService, error) {
	if db == nil {
		return nil, ErrNotificationUnavailable
	}
	return &NotificationService{db: db}, nil
}

func (service *NotificationService) List(ctx context.Context, user UserID, unreadOnly bool, limit, offset int, now time.Time) (NotificationPage, error) {
	if err := validateUUID("user_id", string(user)); err != nil {
		return NotificationPage{}, err
	}
	if limit < 1 || limit > 100 || offset < 0 || now.IsZero() {
		return NotificationPage{}, invalidField("notification_page", "is invalid")
	}
	condition := `recipient_user_id=$1::uuid AND expires_at>$2 AND (NOT $3 OR read_at IS NULL)`
	var total int
	if err := service.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.notifications WHERE `+condition, user, now.UTC(), unreadOnly).Scan(&total); err != nil {
		return NotificationPage{}, mapAcademyReadError("count notifications", err)
	}
	rows, err := service.db.Query(ctx, `SELECT id::text,source_event_id::text,recipient_user_id::text,actor_user_id::text,category,kind,course_id::text,subject_type,subject_id::text,created_at,read_at,expires_at FROM academy.notifications WHERE `+condition+` ORDER BY created_at DESC,id DESC LIMIT $4 OFFSET $5`, user, now.UTC(), unreadOnly, limit, offset)
	if err != nil {
		return NotificationPage{}, mapAcademyReadError("list notifications", err)
	}
	defer rows.Close()
	items := make([]Notification, 0, limit)
	for rows.Next() {
		value, scanErr := scanNotification(rows)
		if scanErr != nil {
			return NotificationPage{}, mapAcademyReadError("decode notification", scanErr)
		}
		items = append(items, value)
	}
	if err := rows.Err(); err != nil {
		return NotificationPage{}, mapAcademyReadError("iterate notifications", err)
	}
	return NotificationPage{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func (service *NotificationService) UnreadCount(ctx context.Context, user UserID, now time.Time) (int, error) {
	if err := validateUUID("user_id", string(user)); err != nil {
		return 0, err
	}
	var count int
	err := service.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.notifications WHERE recipient_user_id=$1::uuid AND read_at IS NULL AND expires_at>$2`, user, now.UTC()).Scan(&count)
	return count, mapAcademyReadError("count unread notifications", err)
}

func (service *NotificationService) MarkRead(ctx context.Context, user UserID, id NotificationID, at time.Time) (Notification, error) {
	if err := validateUUID("user_id", string(user)); err != nil {
		return Notification{}, err
	}
	if err := validateUUID("notification_id", string(id)); err != nil {
		return Notification{}, err
	}
	row := service.db.QueryRow(ctx, `WITH updated AS (UPDATE academy.notifications SET read_at=$3 WHERE id=$1::uuid AND recipient_user_id=$2::uuid AND read_at IS NULL AND created_at<=$3 AND expires_at>$3 RETURNING *) SELECT id::text,source_event_id::text,recipient_user_id::text,actor_user_id::text,category,kind,course_id::text,subject_type,subject_id::text,created_at,read_at,expires_at FROM updated UNION ALL SELECT id::text,source_event_id::text,recipient_user_id::text,actor_user_id::text,category,kind,course_id::text,subject_type,subject_id::text,created_at,read_at,expires_at FROM academy.notifications WHERE id=$1::uuid AND recipient_user_id=$2::uuid AND read_at IS NOT NULL AND expires_at>$3 LIMIT 1`, id, user, at.UTC())
	value, err := scanNotification(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Notification{}, ErrNotificationNotFound
	}
	if err != nil {
		return Notification{}, mapAcademyReadError("mark notification read", err)
	}
	return value, nil
}

func (service *NotificationService) MarkAllRead(ctx context.Context, user UserID, at time.Time) (int64, error) {
	if err := validateUUID("user_id", string(user)); err != nil {
		return 0, err
	}
	tag, err := service.db.Exec(ctx, `UPDATE academy.notifications SET read_at=$2 WHERE recipient_user_id=$1::uuid AND read_at IS NULL AND created_at<=$2 AND expires_at>$2`, user, at.UTC())
	if err != nil {
		return 0, mapAcademyReadError("mark all notifications read", err)
	}
	return tag.RowsAffected(), nil
}

func (service *NotificationService) Preferences(ctx context.Context, user UserID, now time.Time) (NotificationPreferences, error) {
	if err := validateUUID("user_id", string(user)); err != nil {
		return NotificationPreferences{}, err
	}
	value, err := scanNotificationPreferences(service.db.QueryRow(ctx, `SELECT user_id::text,course_updates_in_app,course_updates_email,coursework_in_app,coursework_email,discussions_in_app,discussions_email,version,updated_at FROM academy.notification_preferences WHERE user_id=$1::uuid`, user))
	if errors.Is(err, pgx.ErrNoRows) {
		return NotificationPreferences{UserID: user, CourseUpdatesInApp: true, CourseworkInApp: true, DiscussionsInApp: true, Version: 0, UpdatedAt: now.UTC()}, nil
	}
	if err != nil {
		return NotificationPreferences{}, mapAcademyReadError("get notification preferences", err)
	}
	return value, nil
}

func (service *NotificationService) ReplacePreferences(ctx context.Context, input ReplaceNotificationPreferencesInput, at time.Time) (NotificationPreferences, error) {
	if err := validateUUID("user_id", string(input.UserID)); err != nil {
		return NotificationPreferences{}, err
	}
	if input.ExpectedVersion < 0 || at.IsZero() {
		return NotificationPreferences{}, invalidField("expected_version", "must not be negative")
	}
	var row pgx.Row
	if input.ExpectedVersion == 0 {
		row = service.db.QueryRow(ctx, `INSERT INTO academy.notification_preferences (user_id,course_updates_in_app,course_updates_email,coursework_in_app,coursework_email,discussions_in_app,discussions_email,version,updated_at) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,1,$8) ON CONFLICT DO NOTHING RETURNING user_id::text,course_updates_in_app,course_updates_email,coursework_in_app,coursework_email,discussions_in_app,discussions_email,version,updated_at`, input.UserID, input.CourseUpdatesInApp, input.CourseUpdatesEmail, input.CourseworkInApp, input.CourseworkEmail, input.DiscussionsInApp, input.DiscussionsEmail, at.UTC())
	} else {
		row = service.db.QueryRow(ctx, `UPDATE academy.notification_preferences SET course_updates_in_app=$2,course_updates_email=$3,coursework_in_app=$4,coursework_email=$5,discussions_in_app=$6,discussions_email=$7,version=version+1,updated_at=$8 WHERE user_id=$1::uuid AND version=$9 AND updated_at<$8 RETURNING user_id::text,course_updates_in_app,course_updates_email,coursework_in_app,coursework_email,discussions_in_app,discussions_email,version,updated_at`, input.UserID, input.CourseUpdatesInApp, input.CourseUpdatesEmail, input.CourseworkInApp, input.CourseworkEmail, input.DiscussionsInApp, input.DiscussionsEmail, at.UTC(), input.ExpectedVersion)
	}
	value, err := scanNotificationPreferences(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return NotificationPreferences{}, ErrNotificationConflict
	}
	if err != nil {
		return NotificationPreferences{}, mapAcademyReadError("replace notification preferences", err)
	}
	return value, nil
}

type rowScanner interface{ Scan(...any) error }

func scanNotification(row rowScanner) (Notification, error) {
	var value Notification
	var recipient string
	var actor, course *string
	if err := row.Scan(&value.ID, &value.SourceEventID, &recipient, &actor, &value.Category, &value.Kind, &course, &value.SubjectType, &value.SubjectID, &value.CreatedAt, &value.ReadAt, &value.ExpiresAt); err != nil {
		return Notification{}, err
	}
	value.RecipientUserID = UserID(recipient)
	if actor != nil {
		converted := UserID(*actor)
		value.ActorUserID = &converted
	}
	if course != nil {
		converted := CourseID(*course)
		value.CourseID = &converted
	}
	return value, nil
}

func scanNotificationPreferences(row rowScanner) (NotificationPreferences, error) {
	var value NotificationPreferences
	var user string
	err := row.Scan(&user, &value.CourseUpdatesInApp, &value.CourseUpdatesEmail, &value.CourseworkInApp, &value.CourseworkEmail, &value.DiscussionsInApp, &value.DiscussionsEmail, &value.Version, &value.UpdatedAt)
	value.UserID = UserID(user)
	return value, err
}

func (value NotificationPreferences) Validate() error {
	if err := validateUUID("user_id", string(value.UserID)); err != nil {
		return err
	}
	if value.Version < 0 {
		return fmt.Errorf("%w: invalid notification preference version", ErrInvalidModel)
	}
	return nil
}
