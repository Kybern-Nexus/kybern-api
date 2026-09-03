package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const staffApplicationAccessProjection = `id::text,user_id::text,role_id::text,
    permission_id::text,role_assignment_id::text,status,granted_by::text,
    revoked_by::text,granted_at,revoked_at,version,created_at,updated_at`

const staffApplicationAccessAliasedProjection = `access.id::text,access.user_id::text,access.role_id::text,
    access.permission_id::text,access.role_assignment_id::text,access.status,access.granted_by::text,
    access.revoked_by::text,access.granted_at,access.revoked_at,access.version,access.created_at,access.updated_at`

type PostgreSQLStaffApplicationAccessStore struct{ db SessionDatabase }

func NewPostgreSQLStaffApplicationAccessStore(db SessionDatabase) *PostgreSQLStaffApplicationAccessStore {
	return &PostgreSQLStaffApplicationAccessStore{db: db}
}

func (store *PostgreSQLStaffApplicationAccessStore) GrantStaffApplicationAccess(
	ctx context.Context,
	candidate StaffApplicationAccessGrant,
	assignment RoleAssignment,
	roleKey string,
	permissionKey string,
) (StaffApplicationAccessResult, error) {
	if store == nil || store.db == nil {
		return StaffApplicationAccessResult{}, ErrRepositoryUnavailable
	}
	if !isCanonicalUUID(string(candidate.ID)) {
		return StaffApplicationAccessResult{}, invalidField("staff_application_access_grant_id", "must be a canonical UUID")
	}
	if err := validateUserID(candidate.UserID); err != nil {
		return StaffApplicationAccessResult{}, err
	}
	if err := validateUserID(candidate.GrantedBy); err != nil {
		return StaffApplicationAccessResult{}, err
	}
	if err := validateRoleAssignmentID(assignment.ID); err != nil {
		return StaffApplicationAccessResult{}, err
	}
	if assignment.UserID != candidate.UserID || assignment.GrantedBy == nil ||
		*assignment.GrantedBy != candidate.GrantedBy || !assignment.GrantedAt.Equal(candidate.GrantedAt) {
		return StaffApplicationAccessResult{}, invalidField("staff_application_access", "contains inconsistent assignment state")
	}
	if err := validateKey("role_key", roleKey); err != nil {
		return StaffApplicationAccessResult{}, err
	}
	if err := validateKey("permission_key", permissionKey); err != nil {
		return StaffApplicationAccessResult{}, err
	}

	var result StaffApplicationAccessResult
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var userStatus UserStatus
		if err := tx.QueryRow(ctx, `SELECT status FROM auth.users WHERE id=$1::uuid FOR UPDATE`, candidate.UserID).Scan(&userStatus); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrUserNotFound
			}
			return err
		}
		if userStatus != UserStatusActive {
			return ErrStaffAccessSubjectInactive
		}

		var roleID RoleID
		var permissionID PermissionID
		if err := tx.QueryRow(ctx, `
			SELECT r.id::text,p.id::text
			FROM auth.roles AS r
			JOIN auth.role_permissions AS rp ON rp.role_id=r.id
			JOIN auth.permissions AS p ON p.id=rp.permission_id
			WHERE r.role_key=$1 AND p.permission_key=$2
			FOR SHARE OF r,p`, roleKey, permissionKey).Scan(&roleID, &permissionID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrStaffAccessRoleMismatch
			}
			return err
		}

		existing, err := scanStaffApplicationAccessGrant(tx.QueryRow(ctx, `
			SELECT `+staffApplicationAccessProjection+`
			FROM auth.staff_application_access_grants
			WHERE user_id=$1::uuid AND permission_id=$2::uuid AND status='active'
			FOR UPDATE`, candidate.UserID, permissionID))
		if err == nil {
			if existing.RoleID != roleID {
				return ErrStaffAccessConflict
			}
			result = StaffApplicationAccessResult{Grant: existing, Replayed: true}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		candidate.RoleID = roleID
		candidate.PermissionID = permissionID
		candidate.RoleAssignmentID = assignment.ID
		assignment.RoleID = roleID
		if err := candidate.Validate(); err != nil {
			return err
		}
		if err := assignment.Validate(); err != nil {
			return err
		}
		storedAssignment, err := NewAuthorizationRepository(tx).AssignRole(ctx, assignment)
		if err != nil {
			if errors.Is(err, ErrRoleAlreadyAssigned) {
				return ErrStaffAccessConflict
			}
			return err
		}
		stored, err := scanStaffApplicationAccessGrant(tx.QueryRow(ctx, `
			INSERT INTO auth.staff_application_access_grants (
				id,user_id,role_id,permission_id,role_assignment_id,status,
				granted_by,granted_at,version,created_at,updated_at
			) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6,$7::uuid,$8,$9,$10,$11)
			RETURNING `+staffApplicationAccessProjection,
			candidate.ID, candidate.UserID, candidate.RoleID, candidate.PermissionID,
			candidate.RoleAssignmentID, candidate.Status, candidate.GrantedBy,
			candidate.GrantedAt, candidate.Version, candidate.CreatedAt, candidate.UpdatedAt))
		if err != nil {
			return err
		}
		if err := enqueueStaffAccessEvidence(ctx, tx, stored, storedAssignment, "granted"); err != nil {
			return err
		}
		result = StaffApplicationAccessResult{Grant: stored}
		return nil
	})
	if err != nil {
		return StaffApplicationAccessResult{}, mapStaffApplicationAccessError("grant staff application access", err)
	}
	return result, nil
}

func (store *PostgreSQLStaffApplicationAccessStore) RevokeStaffApplicationAccess(
	ctx context.Context,
	id StaffApplicationAccessGrantID,
	expectedVersion int64,
	revokedBy UserID,
	revokedAt time.Time,
) (StaffApplicationAccessResult, error) {
	if store == nil || store.db == nil {
		return StaffApplicationAccessResult{}, ErrRepositoryUnavailable
	}
	if !isCanonicalUUID(string(id)) {
		return StaffApplicationAccessResult{}, invalidField("staff_application_access_grant_id", "must be a canonical UUID")
	}
	if err := validateUserID(revokedBy); err != nil {
		return StaffApplicationAccessResult{}, err
	}
	if expectedVersion < 1 {
		return StaffApplicationAccessResult{}, invalidField("expected_version", "must be greater than zero")
	}
	if err := validateTime("revoked_at", revokedAt); err != nil {
		return StaffApplicationAccessResult{}, err
	}

	var result StaffApplicationAccessResult
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := findStaffApplicationAccessGrant(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current.Status == StaffApplicationAccessRevoked {
			if expectedVersion != current.Version && expectedVersion != current.Version-1 {
				return ErrStaffAccessConcurrent
			}
			result = StaffApplicationAccessResult{Grant: current, Replayed: true}
			return nil
		}
		if current.Version != expectedVersion {
			return ErrStaffAccessConcurrent
		}
		updated, err := revokeStaffAccessGrantInTransaction(ctx, tx, current, revokedBy, revokedAt)
		if err != nil {
			return err
		}
		result = StaffApplicationAccessResult{Grant: updated}
		return nil
	})
	if err != nil {
		return StaffApplicationAccessResult{}, mapStaffApplicationAccessError("revoke staff application access", err)
	}
	return result, nil
}

func (store *PostgreSQLStaffApplicationAccessStore) RevokeAllStaffApplicationAccess(
	ctx context.Context,
	userID UserID,
	revokedBy UserID,
	revokedAt time.Time,
) ([]StaffApplicationAccessGrant, error) {
	if store == nil || store.db == nil {
		return nil, ErrRepositoryUnavailable
	}
	if err := validateUserID(userID); err != nil {
		return nil, err
	}
	if err := validateUserID(revokedBy); err != nil {
		return nil, err
	}
	if err := validateTime("revoked_at", revokedAt); err != nil {
		return nil, err
	}

	result := make([]StaffApplicationAccessGrant, 0)
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		rows, err := tx.Query(ctx, `
			SELECT `+staffApplicationAccessProjection+`
			FROM auth.staff_application_access_grants
			WHERE user_id=$1::uuid AND status='active'
			ORDER BY granted_at,id
			FOR UPDATE`, userID)
		if err != nil {
			return err
		}
		current := make([]StaffApplicationAccessGrant, 0)
		for rows.Next() {
			grant, scanErr := scanStaffApplicationAccessGrant(rows)
			if scanErr != nil {
				rows.Close()
				return scanErr
			}
			current = append(current, grant)
		}
		if rowsErr := rows.Err(); rowsErr != nil {
			rows.Close()
			return rowsErr
		}
		rows.Close()
		for _, grant := range current {
			updated, revokeErr := revokeStaffAccessGrantInTransaction(ctx, tx, grant, revokedBy, revokedAt)
			if revokeErr != nil {
				return revokeErr
			}
			result = append(result, updated)
		}
		return nil
	})
	if err != nil {
		return nil, mapStaffApplicationAccessError("revoke all staff application access", err)
	}
	return result, nil
}

func (store *PostgreSQLStaffApplicationAccessStore) ListStaffApplicationAccess(
	ctx context.Context,
	userID UserID,
	status *StaffApplicationAccessStatus,
	limit int,
	offset int,
) (StaffApplicationAccessPage, error) {
	if store == nil || store.db == nil {
		return StaffApplicationAccessPage{}, ErrRepositoryUnavailable
	}
	statusValue := ""
	if status != nil {
		statusValue = string(*status)
	}
	page := StaffApplicationAccessPage{
		Items: make([]StaffApplicationAccessView, 0), Limit: limit, Offset: offset,
	}
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*)
		FROM auth.staff_application_access_grants
		WHERE user_id=$1::uuid AND ($2='' OR status=$2)`, userID, statusValue,
	).Scan(&page.Total); err != nil {
		return StaffApplicationAccessPage{}, mapStaffApplicationAccessError("count staff application access", err)
	}
	rows, err := store.db.Query(ctx, `SELECT `+staffApplicationAccessAliasedProjection+`,r.role_key,p.permission_key
		FROM auth.staff_application_access_grants AS access
		JOIN auth.roles AS r ON r.id=access.role_id
		JOIN auth.permissions AS p ON p.id=access.permission_id
		WHERE access.user_id=$1::uuid AND ($2='' OR access.status=$2)
		ORDER BY access.granted_at DESC,access.id LIMIT $3 OFFSET $4`,
		userID, statusValue, limit, offset,
	)
	if err != nil {
		return StaffApplicationAccessPage{}, mapStaffApplicationAccessError("list staff application access", err)
	}
	defer rows.Close()
	for rows.Next() {
		view, scanErr := scanStaffApplicationAccessView(rows)
		if scanErr != nil {
			return StaffApplicationAccessPage{}, mapStaffApplicationAccessError("list staff application access", scanErr)
		}
		page.Items = append(page.Items, view)
	}
	if err := rows.Err(); err != nil {
		return StaffApplicationAccessPage{}, mapStaffApplicationAccessError("list staff application access", err)
	}
	return page, nil
}

func revokeStaffAccessGrantInTransaction(
	ctx context.Context,
	tx database.Transaction,
	current StaffApplicationAccessGrant,
	revokedBy UserID,
	revokedAt time.Time,
) (StaffApplicationAccessGrant, error) {
	assignment, err := NewAuthorizationRepository(tx).RevokeRoleAssignment(
		ctx, current.RoleAssignmentID, revokedAt,
	)
	if err != nil {
		if errors.Is(err, ErrRoleAssignmentNotActive) {
			return StaffApplicationAccessGrant{}, ErrStaffAccessConflict
		}
		return StaffApplicationAccessGrant{}, err
	}
	stored, err := scanStaffApplicationAccessGrant(tx.QueryRow(ctx, `
		UPDATE auth.staff_application_access_grants SET
			status='revoked',revoked_by=$2::uuid,revoked_at=$3,
			version=version+1,updated_at=$3
		WHERE id=$1::uuid AND status='active' AND version=$4
		RETURNING `+staffApplicationAccessProjection,
		current.ID, revokedBy, revokedAt, current.Version))
	if errors.Is(err, pgx.ErrNoRows) {
		return StaffApplicationAccessGrant{}, ErrStaffAccessConcurrent
	}
	if err != nil {
		return StaffApplicationAccessGrant{}, err
	}
	if err := enqueueStaffAccessEvidence(ctx, tx, stored, assignment, "revoked"); err != nil {
		return StaffApplicationAccessGrant{}, err
	}
	return stored, nil
}

func enqueueStaffAccessEvidence(
	ctx context.Context,
	tx database.Transaction,
	grant StaffApplicationAccessGrant,
	assignment RoleAssignment,
	change string,
) error {
	operation := SecurityOperationStaffAccessGrant
	reason := SecurityReasonStaffAccessGranted
	actor := grant.GrantedBy
	if change == "revoked" {
		operation = SecurityOperationStaffAccessRevoke
		reason = SecurityReasonStaffAccessRevoked
		actor = *grant.RevokedBy
	}
	if err := enqueueSecurityAudit(ctx, tx, SecurityAuditRecord{
		Operation: operation, Outcome: SecurityOutcomeSuccess, Reason: reason,
		ActorID: &actor, UserID: &grant.UserID, RoleID: &grant.RoleID,
		PermissionID: &grant.PermissionID, RoleAssignmentID: &grant.RoleAssignmentID,
		OccurredAt: grant.UpdatedAt,
	}); err != nil {
		return err
	}
	return enqueueIdentityEvent(
		ctx, tx, userRoleChangedEventType, string(grant.UserID), grant.UpdatedAt,
		userRoleChangedPayload{
			UserID: grant.UserID, RoleID: grant.RoleID,
			GrantedBy: assignment.GrantedBy, Assignment: grant.RoleAssignmentID,
			Change: change,
		},
	)
}

func findStaffApplicationAccessGrant(
	ctx context.Context,
	db database.DBTX,
	id StaffApplicationAccessGrantID,
	lock bool,
) (StaffApplicationAccessGrant, error) {
	query := `SELECT ` + staffApplicationAccessProjection + `
        FROM auth.staff_application_access_grants WHERE id=$1::uuid`
	if lock {
		query += ` FOR UPDATE`
	}
	grant, err := scanStaffApplicationAccessGrant(db.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return StaffApplicationAccessGrant{}, ErrStaffAccessGrantNotFound
	}
	return grant, err
}

func scanStaffApplicationAccessGrant(row pgx.Row) (StaffApplicationAccessGrant, error) {
	var grant StaffApplicationAccessGrant
	err := row.Scan(
		&grant.ID, &grant.UserID, &grant.RoleID, &grant.PermissionID,
		&grant.RoleAssignmentID, &grant.Status, &grant.GrantedBy,
		&grant.RevokedBy, &grant.GrantedAt, &grant.RevokedAt,
		&grant.Version, &grant.CreatedAt, &grant.UpdatedAt,
	)
	if err != nil {
		return StaffApplicationAccessGrant{}, err
	}
	if err := grant.Validate(); err != nil {
		return StaffApplicationAccessGrant{}, err
	}
	return grant, nil
}

func scanStaffApplicationAccessView(row pgx.Row) (StaffApplicationAccessView, error) {
	var view StaffApplicationAccessView
	err := row.Scan(
		&view.Grant.ID, &view.Grant.UserID, &view.Grant.RoleID, &view.Grant.PermissionID,
		&view.Grant.RoleAssignmentID, &view.Grant.Status, &view.Grant.GrantedBy,
		&view.Grant.RevokedBy, &view.Grant.GrantedAt, &view.Grant.RevokedAt,
		&view.Grant.Version, &view.Grant.CreatedAt, &view.Grant.UpdatedAt,
		&view.RoleKey, &view.PermissionKey,
	)
	if err != nil {
		return StaffApplicationAccessView{}, err
	}
	if err := view.Grant.Validate(); err != nil {
		return StaffApplicationAccessView{}, err
	}
	if err := validateKey("role_key", view.RoleKey); err != nil {
		return StaffApplicationAccessView{}, err
	}
	if err := validateKey("permission_key", view.PermissionKey); err != nil {
		return StaffApplicationAccessView{}, err
	}
	return view, nil
}

func mapStaffApplicationAccessError(operation string, err error) error {
	for _, known := range []error{
		ErrUserNotFound, ErrStaffAccessSubjectInactive, ErrStaffAccessRoleMismatch,
		ErrStaffAccessConflict, ErrStaffAccessGrantNotFound, ErrStaffAccessConcurrent,
		ErrInvalidModel,
	} {
		if errors.Is(err, known) {
			return err
		}
	}
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) {
		switch postgresError.Code {
		case "23505":
			return ErrStaffAccessConflict
		case "23503":
			return ErrStaffAccessConflict
		case "23514", "22P02":
			return ErrInvalidModel
		}
	}
	return fmt.Errorf("%w: %s", ErrStaffAccessUnavailable, operation)
}
