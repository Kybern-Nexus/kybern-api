// Package adminnotification coordinates operational event delivery and Identity authorization.
package adminnotification

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/admin"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/google/uuid"
)

var EventTypes = []string{"academy.curriculum.submitted.v1", "academy.session.rescheduled.v1", "academy.session.cancelled.v1", "identity.security.recorded.v1", "workforce.member.status_changed.v1", "consulting.lead.created.v1"}

type Authorizer struct {
	Identity *identity.AuthorizationService
}

func (a Authorizer) HasPermission(ctx context.Context, user, key string) (bool, error) {
	return a.Identity.HasPermission(ctx, identity.UserID(user), key)
}

type Handler struct{ db database.DBTX }

func NewHandler(db database.DBTX) (*Handler, error) {
	if db == nil {
		return nil, admin.ErrInvalid
	}
	return &Handler{db}, nil
}

type payload struct {
	ActorID             string `json:"actorId"`
	ActorUserID         string `json:"actorUserId"`
	CurriculumVersionID string `json:"curriculumVersionId"`
	ClassSessionID      string `json:"classSessionId"`
	MemberID            string `json:"memberId"`
	Operation           string `json:"operation"`
	Outcome             string `json:"outcome"`
	RoleID              string `json:"roleId"`
	UserID              string `json:"userId"`
	To                  string `json:"to"`
}
type delivery struct{ category, kind, subject, permission, source string }

func decode(e outbox.StoredEvent) (delivery, payload, error) {
	var p payload
	if _, err := uuid.Parse(e.ID); err != nil {
		return delivery{}, p, admin.ErrInvalid
	}
	if e.Version != 1 || e.OccurredAt.IsZero() || len(e.Payload) > 65536 || json.Unmarshal(e.Payload, &p) != nil {
		return delivery{}, p, admin.ErrInvalid
	}
	var d delivery
	switch e.Type {
	case EventTypes[0]:
		d = delivery{"academy", "curriculum_submitted", p.CurriculumVersionID, "academy.curriculum.review", "kybern-api/academy"}
	case EventTypes[1]:
		d = delivery{"academy", "session_rescheduled", p.ClassSessionID, "academy.course.administer", "kybern-api/academy"}
	case EventTypes[2]:
		d = delivery{"academy", "session_cancelled", p.ClassSessionID, "academy.course.administer", "kybern-api/academy"}
	case EventTypes[3]:
		if e.Source != "identity" {
			return d, p, admin.ErrInvalid
		}
		if p.Operation != "invitation_accept" || p.Outcome != "success" {
			return d, p, nil
		}
		d = delivery{"people", "instructor_invitation_accepted", p.UserID, "academy.instructor.administer", "identity"}
	case EventTypes[4]:
		if p.To != "active" && p.To != "suspended" && p.To != "ended" {
			return d, p, admin.ErrInvalid
		}
		d = delivery{"people", "staff_status_changed", p.MemberID, "workforce.member.manage", "kybern-api/workforce"}
	case EventTypes[5]:
		d = delivery{"consulting", "consulting_enquiry", e.Subject, "consulting.lead.manage", "kybern-api/consulting"}
	default:
		return d, p, admin.ErrInvalid
	}
	if e.Source != d.source {
		return d, p, admin.ErrInvalid
	}
	if _, err := uuid.Parse(d.subject); err != nil {
		return d, p, admin.ErrInvalid
	}
	return d, p, nil
}
func (h *Handler) Handle(ctx context.Context, e outbox.StoredEvent) error {
	d, p, err := decode(e)
	if err != nil {
		return err
	}
	if d.kind == "" {
		return nil
	}
	if d.kind == "instructor_invitation_accepted" {
		if _, err := uuid.Parse(p.RoleID); err != nil {
			return admin.ErrInvalid
		}
		var instructor bool
		err = h.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.roles WHERE id=$1::uuid AND role_key='academy.instructor')`, p.RoleID).Scan(&instructor)
		if err != nil {
			return err
		}
		if !instructor {
			return nil
		}
	}
	actor := p.ActorID
	if actor == "" {
		actor = p.ActorUserID
	}
	if d.kind == "instructor_invitation_accepted" {
		actor = ""
	}
	// Resolve current recipients here, never by querying Identity tables from Admin.
	rows, err := h.db.Query(ctx, `SELECT u.id::text FROM auth.users u WHERE u.status='active' AND u.id::text<>$4 AND NOT EXISTS(SELECT 1 FROM auth.credentials c WHERE c.user_id=u.id AND c.kind='password' AND c.status='active' AND c.must_change_at_next_login) AND NOT EXISTS(SELECT required FROM unnest($1::text[]) required WHERE NOT EXISTS(SELECT 1 FROM auth.role_assignments ra JOIN auth.role_permissions rp ON rp.role_id=ra.role_id JOIN auth.permissions p ON p.id=rp.permission_id WHERE ra.user_id=u.id AND p.permission_key=required AND ra.granted_at<=$2 AND rp.granted_at<=$2 AND ra.revoked_at IS NULL AND (ra.expires_at IS NULL OR ra.expires_at>$2))) AND $3>$2`, []string{admin.PermissionRead, d.permission}, time.Now().UTC(), e.OccurredAt.Add(180*24*time.Hour), actor)
	if err != nil {
		return err
	}
	users := []string{}
	for rows.Next() {
		var user string
		if err = rows.Scan(&user); err != nil {
			rows.Close()
			return err
		}
		users = append(users, user)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, user := range users {
		if err = admin.Insert(ctx, h.db, e.ID, user, d.category, d.kind, d.subject, d.permission, e.OccurredAt); err != nil {
			return errors.Join(errors.New("project admin notification"), err)
		}
	}
	return nil
}
