// Package instructoradmin coordinates administrator staffing with Identity access.
package instructoradmin

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/google/uuid"
)

const PermissionManage = "academy.instructor.administer"

type Service struct {
	db academy.AdministrationDatabase
}

func New(db academy.AdministrationDatabase) *Service { return &Service{db: db} }

type Instructor struct {
	UserID       string `json:"userId"`
	Email        string `json:"email"`
	Status       string `json:"status"`
	AccessActive bool   `json:"accessActive"`
	Assignments  int    `json:"assignments"`
}
type Assignment struct {
	ID           string     `json:"id"`
	CourseID     string     `json:"courseId"`
	CourseName   string     `json:"courseName"`
	CourseStatus string     `json:"courseStatus"`
	Role         string     `json:"role"`
	AssignedAt   time.Time  `json:"assignedAt"`
	RevokedAt    *time.Time `json:"revokedAt"`
}
type Page[T any] struct {
	Items  []T
	Total  int
	Limit  int
	Offset int
}

func authorize(ctx context.Context, db database.DBTX, actor academy.UserID) error {
	auth, err := identity.NewPostgreSQLAuthorizationService(db)
	if err != nil {
		return err
	}
	allowed, err := auth.HasPermission(ctx, identity.UserID(actor), PermissionManage)
	if err != nil {
		return err
	}
	if !allowed {
		return academy.ErrAdministrationForbidden
	}
	return nil
}
func validID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id.String() == value
}
func pageValid(limit, offset int) bool { return limit > 0 && limit <= 100 && offset >= 0 }
func (s *Service) List(ctx context.Context, actor academy.UserID, search string, limit, offset int) (Page[Instructor], error) {
	p := Page[Instructor]{Items: []Instructor{}, Limit: limit, Offset: offset}
	if err := authorize(ctx, s.db, actor); err != nil {
		return p, err
	}
	if !pageValid(limit, offset) || len(search) > 200 {
		return p, academy.ErrInvalidModel
	}
	filter := ` FROM auth.users u WHERE EXISTS (SELECT 1 FROM auth.role_assignments ra JOIN auth.roles r ON r.id=ra.role_id WHERE ra.user_id=u.id AND r.role_key='academy.instructor') AND ($1='' OR position(lower($1) in lower(u.email))>0)`
	if err := s.db.QueryRow(ctx, `SELECT count(*)`+filter, search).Scan(&p.Total); err != nil {
		return p, err
	}
	rows, err := s.db.Query(ctx, `SELECT u.id::text,u.email,u.status,
 EXISTS(SELECT 1 FROM auth.role_assignments ra JOIN auth.roles r ON r.id=ra.role_id WHERE ra.user_id=u.id AND r.role_key='academy.instructor' AND ra.revoked_at IS NULL AND ra.granted_at<=now() AND (ra.expires_at IS NULL OR ra.expires_at>now())),
 (SELECT count(*) FROM academy.course_instructor_assignments a WHERE a.instructor_user_id=u.id AND a.revoked_at IS NULL)`+filter+` ORDER BY u.email,u.id LIMIT $2 OFFSET $3`, search, limit, offset)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var i Instructor
		if err := rows.Scan(&i.UserID, &i.Email, &i.Status, &i.AccessActive, &i.Assignments); err != nil {
			return p, err
		}
		p.Items = append(p.Items, i)
	}
	return p, rows.Err()
}
func (s *Service) Assignments(ctx context.Context, actor academy.UserID, user string, limit, offset int) (Page[Assignment], error) {
	p := Page[Assignment]{Items: []Assignment{}, Limit: limit, Offset: offset}
	if err := authorize(ctx, s.db, actor); err != nil {
		return p, err
	}
	if !validID(user) || !pageValid(limit, offset) {
		return p, academy.ErrInvalidModel
	}
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM academy.course_instructor_assignments WHERE instructor_user_id=$1::uuid`, user).Scan(&p.Total); err != nil {
		return p, err
	}
	rows, err := s.db.Query(ctx, `SELECT a.id::text,c.id::text,c.name,c.status,a.role,a.assigned_at,a.revoked_at FROM academy.course_instructor_assignments a JOIN academy.courses c ON c.id=a.course_id WHERE a.instructor_user_id=$1::uuid ORDER BY a.assigned_at DESC,a.id LIMIT $2 OFFSET $3`, user, limit, offset)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Assignment
		if err := rows.Scan(&a.ID, &a.CourseID, &a.CourseName, &a.CourseStatus, &a.Role, &a.AssignedAt, &a.RevokedAt); err != nil {
			return p, err
		}
		p.Items = append(p.Items, a)
	}
	return p, rows.Err()
}

type txStore struct{ database.Transaction }

func (t txStore) WithinTransaction(ctx context.Context, fn func(database.Transaction) error) error {
	return fn(t.Transaction)
}

type authorizer struct{ *identity.AuthorizationService }

func (a authorizer) HasPermission(ctx context.Context, user academy.UserID, key string) (bool, error) {
	return a.AuthorizationService.HasPermission(ctx, identity.UserID(user), key)
}
func audit(ctx context.Context, tx database.Transaction, actor academy.UserID, subject, operation, reason, course, assignment, replacement string) error {
	payload, err := json.Marshal(map[string]any{"actorId": actor, "subjectId": subject, "operation": operation, "reason": reason, "courseId": course, "assignmentId": assignment, "replacementUserId": replacement})
	if err != nil {
		return err
	}
	_, err = outbox.NewRepository(tx).Enqueue(ctx, outbox.Event{Type: "academy.instructor.administration.v1", Version: 1, Source: "kybern-api/instructoradmin", Subject: subject, Payload: payload, OccurredAt: time.Now().UTC()})
	return err
}

// Changes preserve all coursework and assignment history. Role revocation removes
// only Academy instructor authority; unrelated Identity roles remain intact.
func (s *Service) Change(ctx context.Context, actor academy.UserID, user, operation, course, assignment, replacement, reason string) error {
	if !validID(user) || len(strings.TrimSpace(reason)) < 1 || len(reason) > 500 {
		return academy.ErrInvalidModel
	}
	if (operation == "replace-lead" || operation == "assign-assistant") && !validID(course) {
		return academy.ErrInvalidModel
	}
	if operation == "replace-lead" && !validID(replacement) {
		return academy.ErrInvalidModel
	}
	if operation == "remove-assignment" && !validID(assignment) {
		return academy.ErrInvalidModel
	}
	return s.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := authorize(ctx, tx, actor); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.users WHERE id=$1::uuid)`, user).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return academy.ErrInstructorAssignmentNotFound
		}
		// A handover and revocation must serialize on both identities. Otherwise
		// replacement eligibility can become stale before its lead assignment
		// commits. Stable ordering also prevents opposing handovers deadlocking.
		identities := []string{user}
		if operation == "replace-lead" && replacement != user {
			identities = append(identities, replacement)
		}
		sort.Strings(identities)
		for _, target := range identities {
			if _, err := tx.Exec(ctx, `SELECT id FROM auth.users WHERE id=$1::uuid FOR UPDATE`, target); err != nil {
				return err
			}
		}
		if operation != "revoke-access" {
			permissions, e := identity.NewPostgreSQLAuthorizationService(tx)
			if e != nil {
				return e
			}
			allowed, e := permissions.HasPermission(ctx, identity.UserID(actor), academy.PermissionCourseAdminister)
			if e != nil {
				return e
			}
			if !allowed {
				return academy.ErrAdministrationForbidden
			}
		}
		db := txStore{tx}
		auth, err := identity.NewPostgreSQLAuthorizationService(tx)
		if err != nil {
			return err
		}
		admin, err := academy.NewPostgreSQLAdministrationService(db, authorizer{auth})
		if err != nil {
			return err
		}
		switch operation {
		case "replace-lead":
			var current string
			if err := tx.QueryRow(ctx, `SELECT a.instructor_user_id::text FROM academy.courses c JOIN academy.course_instructor_assignments a ON a.id=c.lead_instructor_assignment_id WHERE c.id=$1::uuid FOR UPDATE OF c`, course).Scan(&current); err != nil {
				return academy.ErrInstructorAssignmentNotFound
			}
			if current != user {
				return academy.ErrAdministrationConflict
			}
			_, _, _, err = admin.ReplaceLeadInstructor(ctx, academy.ReplaceLeadInstructorInput{ActorID: actor, CourseID: academy.CourseID(course), Instructor: academy.UserID(replacement), Reason: reason})
		case "assign-assistant":
			_, err = admin.AssignAssistant(ctx, academy.AssignAssistantInput{ActorID: actor, CourseID: academy.CourseID(course), Instructor: academy.UserID(user)})
		case "remove-assignment":
			var role string
			if err := tx.QueryRow(ctx, `SELECT role FROM academy.course_instructor_assignments WHERE id=$1::uuid AND instructor_user_id=$2::uuid AND revoked_at IS NULL FOR UPDATE`, assignment, user).Scan(&role); err != nil {
				return academy.ErrAdministrationConflict
			}
			if role == "lead" {
				return fmt.Errorf("%w: replace the course lead before removing the assignment", academy.ErrAdministrationConflict)
			}
			// now() is the transaction start, possibly before a newly observed
			// assignment. Use evaluation time and preserve stored chronology even
			// when application/database clocks differ by a few milliseconds.
			_, err = tx.Exec(ctx, `UPDATE academy.course_instructor_assignments SET revoked_at=GREATEST(clock_timestamp(),assigned_at),revoked_by_user_id=$3::uuid,revocation_reason=$4 WHERE id=$1::uuid AND instructor_user_id=$2::uuid AND revoked_at IS NULL`, assignment, user, actor, reason)
		case "revoke-access":
			var leads bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.course_instructor_assignments a JOIN academy.courses c ON c.id=a.course_id WHERE a.instructor_user_id=$1::uuid AND a.role='lead' AND a.revoked_at IS NULL AND c.status<>'archived')`, user).Scan(&leads); err != nil {
				return err
			}
			if leads {
				return fmt.Errorf("%w: replace all current course leads before revoking instructor access", academy.ErrAdministrationConflict)
			}
			if string(actor) == user {
				return academy.ErrAdministrationConflict
			}
			// A platform administrator independently retains teaching-management rights.
			// Do not claim complete instructor removal when another role supplies them.
			var otherAuthority bool
			err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.role_assignments ra JOIN auth.roles r ON r.id=ra.role_id JOIN auth.role_permissions rp ON rp.role_id=r.id JOIN auth.permissions p ON p.id=rp.permission_id WHERE ra.user_id=$1::uuid AND r.role_key<>'academy.instructor' AND ra.revoked_at IS NULL AND ra.granted_at<=now() AND (ra.expires_at IS NULL OR ra.expires_at>now()) AND p.permission_key IN ('academy.curriculum.manage','academy.course.administer','academy.session.manage','academy.assignment.manage','academy.lab.manage','academy.discussion.moderate'))`, user).Scan(&otherAuthority)
			if err != nil {
				return err
			}
			if otherAuthority {
				return fmt.Errorf("%w: this identity has separate administrative teaching authority", academy.ErrAdministrationConflict)
			}
			result, e := tx.Exec(ctx, `UPDATE auth.role_assignments ra SET revoked_at=now() FROM auth.roles r WHERE ra.role_id=r.id AND r.role_key='academy.instructor' AND ra.user_id=$1::uuid AND ra.revoked_at IS NULL`, user)
			err = e
			if err == nil && result.RowsAffected() == 0 {
				return academy.ErrAdministrationConflict
			}
			if err == nil {
				_, err = tx.Exec(ctx, `UPDATE auth.one_time_secrets ots SET status='revoked',revoked_at=now(),updated_at=now(),revocation_reason='Instructor access removed' FROM auth.invitations i JOIN auth.roles r ON r.id=i.role_id WHERE ots.id=i.one_time_secret_id AND ots.user_id=$1::uuid AND ots.status='active' AND r.role_key='academy.instructor'`, user)
			}
			if err == nil {
				_, err = tx.Exec(ctx, `UPDATE academy.course_instructor_assignments SET revoked_at=GREATEST(clock_timestamp(),assigned_at),revoked_by_user_id=$2::uuid,revocation_reason=$3 WHERE instructor_user_id=$1::uuid AND role='assistant' AND revoked_at IS NULL`, user, actor, reason)
			}
		default:
			return academy.ErrInvalidModel
		}
		if err != nil {
			return err
		}
		return audit(ctx, tx, actor, user, operation, reason, course, assignment, replacement)
	})
}
