package identity

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

const PermissionImportLegacyRoles = "identity.legacy_roles.apply"

// LegacyRoleGrant binds explicit historical approval, never a V1 role label.
type LegacyRoleGrant struct {
	Assignment          RoleAssignment
	RoleKey             string
	ExpectedPermissions []string
	EvidenceDigest      [32]byte
}

func (g LegacyRoleGrant) Validate() error {
	return g.validate(false)
}

func (g LegacyRoleGrant) validate(student bool) error {
	a := g.Assignment
	if a.Validate() != nil || a.GrantedBy == nil || *a.GrantedBy == a.UserID || a.RevokedAt != nil ||
		(!student && g.RoleKey != PrivilegedRoleAdministrator && g.RoleKey != PrivilegedRoleInstructor || student && g.RoleKey != StudentRoleKey) ||
		g.ExpectedPermissions == nil || len(g.ExpectedPermissions) > 128 || g.EvidenceDigest == ([32]byte{}) {
		return ErrLegacyImportConflict
	}
	for i, k := range g.ExpectedPermissions {
		if validateKey("permission", k) != nil || (i > 0 && g.ExpectedPermissions[i-1] >= k) {
			return ErrLegacyImportConflict
		}
	}
	return nil
}

func (g LegacyRoleGrant) fingerprint() [32]byte {
	a := g.Assignment
	var expires any
	if a.ExpiresAt != nil {
		expires = a.ExpiresAt.UTC()
	}
	raw, _ := json.Marshal([]any{a.ID, a.UserID, a.RoleID, a.GrantedBy, a.GrantedAt.UTC(), expires, g.RoleKey, g.ExpectedPermissions, g.EvidenceDigest})
	return sha256.Sum256(append([]byte("kybern/identity/legacy-role-import/v1\x00"), raw...))
}

// CheckLegacyRoleGrant verifies original provenance, retaining current expiry
// and revocation. New grants require an active, verified imported subject.
func CheckLegacyRoleGrant(ctx context.Context, tx database.Transaction, g LegacyRoleGrant) (bool, error) {
	return checkLegacyRoleGrant(ctx, tx, g, false)
}

func checkLegacyRoleGrant(ctx context.Context, tx database.Transaction, g LegacyRoleGrant, student bool) (bool, error) {
	if tx == nil {
		return false, ErrLegacyImportUnavailable
	}
	if g.validate(student) != nil {
		return false, ErrLegacyImportConflict
	}
	a := g.Assignment
	repo := NewAuthorizationRepository(tx)
	role, err := repo.FindRoleByID(ctx, a.RoleID)
	if errors.Is(err, ErrRoleNotFound) {
		return false, ErrLegacyImportConflict
	}
	if err != nil {
		return false, ErrLegacyImportUnavailable
	}
	if role.Key != g.RoleKey {
		return false, ErrLegacyImportConflict
	}
	rows, err := tx.Query(ctx, `SELECT p.permission_key FROM auth.role_permissions rp JOIN auth.permissions p ON p.id=rp.permission_id WHERE rp.role_id=$1::uuid ORDER BY p.permission_key COLLATE "C"`, a.RoleID)
	if err != nil {
		return false, ErrLegacyImportUnavailable
	}
	permissions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return false, ErrLegacyImportUnavailable
	}
	if !slices.Equal(permissions, g.ExpectedPermissions) {
		return false, ErrLegacyImportConflict
	}
	var receiptUser string
	var digest []byte
	err = tx.QueryRow(ctx, `SELECT user_id::text,initial_digest FROM auth.legacy_role_import_receipts WHERE assignment_id=$1::uuid`, a.ID).Scan(&receiptUser, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		var imported, conflict bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.legacy_import_receipts WHERE user_id=$1::uuid),EXISTS(SELECT 1 FROM auth.role_assignments WHERE id=$2::uuid OR (user_id=$1::uuid AND role_id=$3::uuid AND revoked_at IS NULL))`, a.UserID, a.ID, a.RoleID).Scan(&imported, &conflict); err != nil {
			return false, ErrLegacyImportUnavailable
		}
		if !imported || conflict {
			return false, ErrLegacyImportConflict
		}
		user, err := NewUserRepository(tx).FindByID(ctx, a.UserID)
		if err != nil {
			return false, ErrLegacyImportUnavailable
		}
		if !user.CanAuthenticate() || user.EmailVerifiedAt == nil || a.GrantedAt.Before(user.CreatedAt) {
			return false, ErrLegacyImportConflict
		}
		return false, nil
	}
	if err != nil {
		return false, ErrLegacyImportUnavailable
	}
	expected := g.fingerprint()
	if receiptUser != string(a.UserID) || subtle.ConstantTimeCompare(digest, expected[:]) != 1 {
		return false, ErrLegacyImportConflict
	}
	stored, err := repo.FindRoleAssignmentByID(ctx, a.ID)
	if errors.Is(err, ErrRoleAssignmentNotFound) {
		return false, ErrLegacyImportConflict
	}
	if err != nil {
		return false, ErrLegacyImportUnavailable
	}
	if stored.UserID != a.UserID || stored.RoleID != a.RoleID || stored.GrantedBy == nil || *stored.GrantedBy != *a.GrantedBy || !stored.GrantedAt.Equal(a.GrantedAt.Truncate(time.Microsecond)) {
		return false, ErrLegacyImportConflict
	}
	return true, nil
}

// ImportLegacyRoleGrant must share a transaction with its mapping/checkpoint.
// Catalogue locks keep a reviewed permission set stable until batch commit.
func ImportLegacyRoleGrant(ctx context.Context, tx database.Transaction, g LegacyRoleGrant) (bool, error) {
	return importLegacyRoleGrant(ctx, tx, g, false)
}

// ImportLegacyStudentRoleGrant is silent migration persistence. The coordinator
// must prove a paid imported enrollment and separate student-access approval.
// It never activates an account, issues credentials or regrants a revoked role.
func ImportLegacyStudentRoleGrant(ctx context.Context, tx database.Transaction, g LegacyRoleGrant) (bool, error) {
	return importLegacyRoleGrant(ctx, tx, g, true)
}

func CheckLegacyStudentRoleGrant(ctx context.Context, tx database.Transaction, g LegacyRoleGrant) (bool, error) {
	return checkLegacyRoleGrant(ctx, tx, g, true)
}

func importLegacyRoleGrant(ctx context.Context, tx database.Transaction, g LegacyRoleGrant, student bool) (bool, error) {
	if tx == nil {
		return false, ErrLegacyImportUnavailable
	}
	if g.validate(student) != nil {
		return false, ErrLegacyImportConflict
	}
	if _, err := tx.Exec(ctx, `LOCK TABLE auth.roles,auth.role_permissions IN SHARE MODE`); err != nil {
		return false, ErrLegacyImportUnavailable
	}
	if _, err := tx.Exec(ctx, `SELECT id FROM auth.users WHERE id=$1::uuid FOR SHARE`, g.Assignment.UserID); err != nil {
		return false, ErrLegacyImportUnavailable
	}
	replay, err := checkLegacyRoleGrant(ctx, tx, g, student)
	if err != nil || replay {
		return replay, err
	}
	if _, err := NewAuthorizationRepository(tx).AssignRole(ctx, g.Assignment); err != nil {
		if errors.Is(err, ErrRoleAlreadyAssigned) || errors.Is(err, ErrRoleAssignmentAlreadyExists) {
			return false, ErrLegacyImportConflict
		}
		return false, ErrLegacyImportUnavailable
	}
	digest := g.fingerprint()
	if _, err := tx.Exec(ctx, `INSERT INTO auth.legacy_role_import_receipts(assignment_id,user_id,initial_digest) VALUES($1::uuid,$2::uuid,$3)`, g.Assignment.ID, g.Assignment.UserID, digest[:]); err != nil {
		return false, ErrLegacyImportUnavailable
	}
	return false, nil
}
