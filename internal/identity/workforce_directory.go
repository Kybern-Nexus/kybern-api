package identity

import (
	"context"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

// WorkforceDirectoryIdentity is the minimal Identity projection for the
// authorized staff directory. It contains no credentials or session data.
type WorkforceDirectoryIdentity struct {
	AccessReady bool                     `json:"accessReady"`
	Email       string                   `json:"email"`
	FirstName   string                   `json:"firstName"`
	LastName    string                   `json:"lastName"`
	DisplayName string                   `json:"displayName"`
	Roles       []WorkforceDirectoryRole `json:"roles"`
}

type WorkforceDirectoryRole struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type WorkforceDirectoryService struct{ db database.DBTX }

func NewWorkforceDirectoryService(db database.DBTX) (*WorkforceDirectoryService, error) {
	if db == nil {
		return nil, ErrRepositoryUnavailable
	}
	return &WorkforceDirectoryService{db: db}, nil
}

// Lookup is internal: callers supply authorized Workforce subjects or the
// authenticated principal for workspace eligibility. No public arbitrary lookup exists.
func (s *WorkforceDirectoryService) Lookup(ctx context.Context, ids []UserID) (map[UserID]WorkforceDirectoryIdentity, error) {
	if s == nil || s.db == nil {
		return nil, ErrRepositoryUnavailable
	}
	if len(ids) > 100 {
		return nil, invalidField("directory_ids", "must be bounded to one directory page")
	}
	result := make(map[UserID]WorkforceDirectoryIdentity, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	values := make([]string, len(ids))
	for i, id := range ids {
		if err := validateUserID(id); err != nil {
			return nil, err
		}
		values[i] = string(id)
	}
	rows, err := s.db.Query(ctx, `SELECT u.id::text,u.email,COALESCE(p.first_name,''),COALESCE(p.last_name,''),COALESCE(p.display_name,''), (u.status='active' AND NOT EXISTS(SELECT 1 FROM auth.credentials c WHERE c.user_id=u.id AND c.status='active' AND c.kind='password' AND c.must_change_at_next_login))
	 FROM auth.users u LEFT JOIN auth.account_profiles p ON p.user_id=u.id WHERE u.id=ANY($1::uuid[])`, values)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id UserID
		var entry WorkforceDirectoryIdentity
		if err := rows.Scan(&id, &entry.Email, &entry.FirstName, &entry.LastName, &entry.DisplayName, &entry.AccessReady); err != nil {
			return nil, err
		}
		entry.Roles = make([]WorkforceDirectoryRole, 0)
		result[id] = entry
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	roles, err := s.db.Query(ctx, `SELECT a.user_id::text,r.role_key,r.name FROM auth.role_assignments a JOIN auth.roles r ON r.id=a.role_id
	 WHERE a.user_id=ANY($1::uuid[]) AND a.revoked_at IS NULL AND a.granted_at<=now() AND (a.expires_at IS NULL OR a.expires_at>now()) ORDER BY r.name,r.role_key`, values)
	if err != nil {
		return nil, err
	}
	defer roles.Close()
	for roles.Next() {
		var id UserID
		var role WorkforceDirectoryRole
		if err := roles.Scan(&id, &role.Key, &role.Name); err != nil {
			return nil, err
		}
		entry := result[id]
		entry.Roles = append(entry.Roles, role)
		result[id] = entry
	}
	return result, roles.Err()
}
