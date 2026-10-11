package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

const StudentAccessScope = "academy_student_access"
const PermissionApplyStudentAccess = "identity.legacy_student_access.apply"

type StudentAccessDecision struct {
	SourceStudentID string `json:"source_student_id"`
	Disposition     string `json:"disposition"` // grant or hold
}

// Separate approval binds the exact paid-graph approval, a new journal run and
// the reviewed current student-role permission catalogue. No automatic grants.
type StudentAccessApproval struct {
	Config
	ReviewedAt          time.Time               `json:"reviewed_at"`
	ApplyApprovalSHA256 string                  `json:"apply_approval_sha256"`
	RoleID              string                  `json:"role_id"`
	ExpectedPermissions []string                `json:"expected_permissions"`
	Students            []StudentAccessDecision `json:"students"`
}

type VerifiedStudentAccess struct {
	config   StudentAccessApproval
	graph    VerifiedAcademyApplyApproval
	verified bool
	digest   [32]byte
}

func (StudentAccessApproval) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED STUDENT ACCESS APPROVAL]")
}
func (VerifiedStudentAccess) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED VERIFIED STUDENT ACCESS]")
}

func VerifyStudentAccess(raw, sig []byte, key ed25519.PublicKey, graph VerifiedAcademyApplyApproval, now time.Time) (VerifiedStudentAccess, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, raw, sig) || !uniqueFields(raw) || graph.intent.enrollment.reviewKeySHA256 != sha256.Sum256(key) {
		return VerifiedStudentAccess{}, ErrConfig
	}
	v := VerifiedStudentAccess{graph: graph, verified: true, digest: sha256.Sum256(raw)}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&v.config) != nil || d.Decode(new(any)) != io.EOF || v.validate(now) != nil {
		return VerifiedStudentAccess{}, ErrConfig
	}
	return v, nil
}

func (v VerifiedStudentAccess) validate(now time.Time) error {
	c, g := v.config, v.graph.config
	b := c.Config
	b.Scope = Scope
	if !v.verified || b.validate(now) != nil || v.graph.validate(now) != nil || c.Version != 1 || c.BatchSize != 0 || c.Scope != StudentAccessScope || !sameFinancialSnapshot(c.Config, g.Config) || c.Namespace != g.Namespace || c.RunID == g.RunID || c.ApplyApprovalSHA256 != v.graph.reviewSHA256 || !canonicalUUID(c.RoleID) || c.ReviewedAt.Before(g.ReviewedAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || c.ExpiresAt.After(g.ExpiresAt) || c.ExpectedPermissions == nil || len(c.ExpectedPermissions) > 128 {
		return ErrConfig
	}
	for i, p := range c.ExpectedPermissions {
		if p == "" || i > 0 && c.ExpectedPermissions[i-1] >= p {
			return ErrConfig
		}
	}
	selected := map[string]bool{}
	for _, s := range v.graph.intent.config.Students {
		if s.Disposition == "propose_write" {
			selected[s.SourceStudentID] = true
		}
	}
	if len(selected) == 0 || len(selected) > 1000 || len(c.Students) != len(selected) {
		return ErrConfig
	}
	for _, s := range c.Students {
		if !selected[s.SourceStudentID] || s.Disposition != "grant" && s.Disposition != "hold" {
			return ErrConfig
		}
		delete(selected, s.SourceStudentID)
	}
	return nil
}

type StudentAccessReport struct {
	Status                string `json:"status"`
	Granted               int    `json:"granted"`
	Replayed              int    `json:"replayed"`
	Held                  int    `json:"held"`
	PasswordSetupRequired int    `json:"password_setup_required"`
	ExistingPassword      int    `json:"existing_password"`
	TargetWritten         bool   `json:"target_written"`
	NotificationsSent     bool   `json:"notifications_sent"`
	FullMigrationComplete bool   `json:"full_migration_complete"`
}

func ApplyStudentAccess(ctx context.Context, v VerifiedStudentAccess, sourceURL, targetURL string) (StudentAccessReport, error) {
	op := studentAccessOperation{approval: v, report: StudentAccessReport{Status: "blocked"}}
	if v.validate(time.Now()) != nil {
		return op.report, ErrConfig
	}
	_, err := applyAcademyEnrollments(ctx, v.graph, sourceURL, targetURL, &op)
	if err != nil {
		return StudentAccessReport{Status: "blocked"}, err
	}
	op.report.Status = "student_access_imported"
	if !op.report.TargetWritten {
		op.report.Status = "student_access_replayed"
	}
	return op.report, nil
}

type studentAccessOperation struct {
	approval VerifiedStudentAccess
	report   StudentAccessReport
}

func (op *studentAccessOperation) apply(ctx context.Context, tx database.Transaction, graphs []AcademyEnrollmentProjection) error {
	c := op.approval.config
	journal := migration.NewImportJournal(tx)
	digest := sha256.Sum256(append([]byte("kybern/student-access/v1\x00"), op.approval.digest[:]...))
	progress, err := journal.Start(ctx, migration.ImportIntent{RunID: c.RunID, Scope: StudentAccessScope, Digest: digest, SourceRows: int64(len(c.Students)), BatchSize: len(c.Students)})
	if err != nil {
		return journalError(err)
	}
	if progress.Processed != 0 && !progress.Completed {
		return ErrConflict
	}
	var grantedAt time.Time
	if tx.QueryRow(ctx, `SELECT created_at FROM shared.import_runs WHERE id=$1::uuid`, c.RunID).Scan(&grantedAt) != nil {
		return ErrUnavailable
	}
	bySource := map[string]AcademyEnrollmentProjection{}
	for _, g := range graphs {
		bySource[g.SourceStudentID] = g
	}
	registry := migration.NewLegacyIDRepository(tx)
	// The Identity helper independently pins the catalogue for grants. Check it
	// here too, including all-held runs, so a substituted role never passes.
	var roleKey string
	if tx.QueryRow(ctx, `SELECT role_key FROM auth.roles WHERE id=$1::uuid`, c.RoleID).Scan(&roleKey) != nil || roleKey != identity.StudentRoleKey {
		return ErrConflict
	}
	rows, err := tx.Query(ctx, `SELECT p.permission_key FROM auth.permissions p JOIN auth.role_permissions rp ON p.id=rp.permission_id WHERE rp.role_id=$1::uuid ORDER BY p.permission_key COLLATE "C"`, c.RoleID)
	if err != nil {
		return ErrUnavailable
	}
	permissions := []string{}
	for rows.Next() {
		var p string
		if rows.Scan(&p) != nil {
			rows.Close()
			return ErrUnavailable
		}
		permissions = append(permissions, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return ErrUnavailable
	}
	if !slices.Equal(permissions, c.ExpectedPermissions) {
		return ErrConflict
	}
	for _, s := range c.Students {
		g, ok := bySource[s.SourceStudentID]
		if !ok {
			return ErrConflict
		}
		if s.Disposition == "hold" {
			op.report.Held++
			continue
		}
		user := identity.UserID(g.Enrollment.Application.ApplicantUserID)
		actor := identity.UserID(c.ActorID)
		id := financialEntityID(c.Config, "student-role", "students", s.SourceStudentID)
		grant := identity.LegacyRoleGrant{Assignment: identity.RoleAssignment{ID: identity.RoleAssignmentID(id), UserID: user, RoleID: identity.RoleID(c.RoleID), GrantedBy: &actor, GrantedAt: grantedAt}, RoleKey: identity.StudentRoleKey, ExpectedPermissions: c.ExpectedPermissions, EvidenceDigest: op.approval.digest}
		m := migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: "student_access_reviews", SourceID: s.SourceStudentID, TargetEntity: "auth.role_assignments"}, TargetID: id, Method: migration.LegacyIDMappingSynthetic, CreatedByRunID: c.RunID}
		if progress.Completed {
			replay, e := identity.CheckLegacyStudentRoleGrant(ctx, tx, grant)
			stored, me := registry.Lookup(ctx, m.Key)
			if e != nil || !replay || me != nil || stored.LegacyIDMappingRequest != m {
				return ErrConflict
			}
			op.report.Replayed++
		} else {
			replay, e := identity.ImportLegacyStudentRoleGrant(ctx, tx, grant)
			if e != nil || replay {
				return ErrConflict
			}
			mapped, e := registry.Resolve(ctx, m)
			if e != nil || mapped.Replayed {
				return ErrConflict
			}
			op.report.Granted++
		}
		var password bool
		if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.credentials WHERE user_id=$1::uuid AND kind='password' AND status='active')`, user).Scan(&password) != nil {
			return ErrUnavailable
		}
		if password {
			op.report.ExistingPassword++
		} else {
			op.report.PasswordSetupRequired++
		}
	}
	if !progress.Completed {
		if _, err := journal.Advance(ctx, c.RunID, progress, int64(op.report.Granted), int64(op.report.Held)); err != nil {
			return journalError(err)
		}
		if err := journal.Complete(ctx, c.RunID); err != nil {
			return journalError(err)
		}
		op.report.TargetWritten = true
	}
	return nil
}
