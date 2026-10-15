package identity

import (
	"context"
	"errors"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

// ApplicantAccountEntry exposes no credential material. Callers must first
// authorize the authenticated applicant subject; arbitrary public lookup is forbidden.
type ApplicantAccountEntry struct{ db database.DBTX }

func NewApplicantAccountEntry(db database.DBTX) *ApplicantAccountEntry {
	return &ApplicantAccountEntry{db: db}
}
func (s *ApplicantAccountEntry) HasPassword(ctx context.Context, user UserID) (bool, error) {
	if s == nil || s.db == nil {
		return false, ErrRepositoryUnavailable
	}
	_, err := NewCredentialRepository(s.db).FindActivePasswordByUserID(ctx, user)
	if errors.Is(err, ErrCredentialNotFound) {
		return false, nil
	}
	return err == nil, err
}
