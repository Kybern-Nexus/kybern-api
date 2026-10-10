package identity

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

var ErrProfileConflict = errors.New("account profile changed")
var ErrProfileForbidden = errors.New("account profile unavailable to this identity")

type AccountProfile struct {
	FirstName   string     `json:"firstName"`
	LastName    string     `json:"lastName"`
	DisplayName string     `json:"displayName"`
	Version     int        `json:"version"`
	UpdatedAt   *time.Time `json:"updatedAt"`
}
type ReplaceAccountProfileInput struct {
	FirstName       string `json:"firstName"`
	LastName        string `json:"lastName"`
	DisplayName     string `json:"displayName"`
	ExpectedVersion int    `json:"expectedVersion"`
}

func normalizeProfile(input ReplaceAccountProfileInput) (ReplaceAccountProfileInput, error) {
	input.FirstName = strings.TrimSpace(input.FirstName)
	input.LastName = strings.TrimSpace(input.LastName)
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	for _, field := range []struct {
		name, value string
		max         int
	}{{"firstName", input.FirstName, 100}, {"lastName", input.LastName, 100}, {"displayName", input.DisplayName, 160}} {
		if !utf8.ValidString(field.value) || utf8.RuneCountInString(field.value) < 1 || utf8.RuneCountInString(field.value) > field.max {
			return input, invalidField(field.name, "must contain a name within the allowed length")
		}
		for _, r := range field.value {
			if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
				return input, invalidField(field.name, "must be a single-line name")
			}
		}
	}
	if input.ExpectedVersion < 0 {
		return input, invalidField("expectedVersion", "must not be negative")
	}
	return input, nil
}

type AccountProfileService struct{ db database.DBTX }

func NewAccountProfileService(db database.DBTX) (*AccountProfileService, error) {
	if db == nil {
		return nil, ErrRepositoryUnavailable
	}
	return &AccountProfileService{db}, nil
}
func (s *AccountProfileService) eligible(ctx context.Context, user UserID) error {
	if err := validateUserID(user); err != nil {
		return err
	}
	var allowed bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.users u WHERE u.id=$1::uuid AND u.status='active' AND NOT EXISTS(SELECT 1 FROM auth.credentials c WHERE c.user_id=u.id AND c.kind='password' AND c.status='active' AND c.must_change_at_next_login))`, user).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrProfileForbidden
	}
	return nil
}
func (s *AccountProfileService) Get(ctx context.Context, user UserID) (AccountProfile, error) {
	if err := s.eligible(ctx, user); err != nil {
		return AccountProfile{}, err
	}
	var p AccountProfile
	err := s.db.QueryRow(ctx, `SELECT first_name,last_name,display_name,version,updated_at FROM auth.account_profiles WHERE user_id=$1::uuid`, user).Scan(&p.FirstName, &p.LastName, &p.DisplayName, &p.Version, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AccountProfile{}, nil
	}
	return p, err
}
func (s *AccountProfileService) Replace(ctx context.Context, user UserID, input ReplaceAccountProfileInput) (AccountProfile, error) {
	if err := s.eligible(ctx, user); err != nil {
		return AccountProfile{}, err
	}
	input, err := normalizeProfile(input)
	if err != nil {
		return AccountProfile{}, err
	}
	var p AccountProfile
	err = s.db.QueryRow(ctx, `INSERT INTO auth.account_profiles(user_id,first_name,last_name,display_name,version,updated_at)
 SELECT $1::uuid,$2,$3,$4,1,clock_timestamp() WHERE ($5=0 OR EXISTS(SELECT 1 FROM auth.account_profiles WHERE user_id=$1::uuid)) AND EXISTS(SELECT 1 FROM auth.users u WHERE u.id=$1::uuid AND u.status='active' AND NOT EXISTS(SELECT 1 FROM auth.credentials c WHERE c.user_id=u.id AND c.kind='password' AND c.status='active' AND c.must_change_at_next_login))
 ON CONFLICT(user_id) DO UPDATE SET first_name=$2,last_name=$3,display_name=$4,version=auth.account_profiles.version+1,updated_at=clock_timestamp() WHERE auth.account_profiles.version=$5
 RETURNING first_name,last_name,display_name,version,updated_at`, user, input.FirstName, input.LastName, input.DisplayName, input.ExpectedVersion).Scan(&p.FirstName, &p.LastName, &p.DisplayName, &p.Version, &p.UpdatedAt)
	// The version check makes simultaneous creates/updates fail as conflicts.
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrProfileConflict
	}
	return p, err
}
