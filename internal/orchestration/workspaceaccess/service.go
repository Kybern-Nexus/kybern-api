package workspaceaccess

import (
	"context"
	"errors"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
)

type Access struct {
	Learner    bool `json:"learner"`
	Instructor bool `json:"instructor"`
	Admin      bool `json:"admin"`
}

type Service struct{ db *database.Pool }

func New(db *database.Pool) *Service { return &Service{db: db} }
func (s *Service) Get(ctx context.Context, actor identity.UserID) (Access, error) {
	if s == nil || s.db == nil {
		return Access{}, identity.ErrRepositoryUnavailable
	}
	directory, err := identity.NewWorkforceDirectoryService(s.db)
	if err != nil {
		return Access{}, err
	}
	people, err := directory.Lookup(ctx, []identity.UserID{actor})
	if err != nil {
		return Access{}, err
	}
	person, exists := people[actor]
	if !exists || !person.AccessReady {
		return Access{}, nil
	}
	enrollments, err := academy.NewPostgreSQLApplicationEnrollmentStore(s.db).ListLearnerEnrollments(ctx, academy.UserID(actor), 1)
	if err != nil {
		return Access{}, err
	}
	access := Access{Learner: len(enrollments) > 0}
	member, err := workforce.NewPostgreSQLStore(s.db).CurrentMemberByUser(ctx, workforce.UserID(actor))
	if errors.Is(err, workforce.ErrMemberNotFound) {
		return access, nil
	}
	if err != nil {
		return Access{}, err
	}
	if member.Status != workforce.MemberStatusActive {
		return access, nil
	}
	for _, role := range person.Roles {
		if role.Key == "academy.instructor" {
			access.Instructor = true
		}
		if role.Key == "platform.admin" {
			access.Admin = true
		}
	}
	return access, nil
}
