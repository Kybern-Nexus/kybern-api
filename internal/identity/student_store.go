package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/jackc/pgx/v5"
)

type PostgreSQLStudentProvisioningStore struct {
	db SessionDatabase
}

func (store *PostgreSQLStudentProvisioningStore) ProvisionStudent(
	ctx context.Context,
	candidate RoleAssignment,
	causationID string,
) (StudentProvisioning, error) {
	if store == nil || store.db == nil {
		return StudentProvisioning{}, ErrRepositoryUnavailable
	}
	if err := validateUserID(candidate.UserID); err != nil {
		return StudentProvisioning{}, err
	}
	if err := validateRoleAssignmentID(candidate.ID); err != nil {
		return StudentProvisioning{}, err
	}
	if err := validateTime("granted_at", candidate.GrantedAt); err != nil {
		return StudentProvisioning{}, err
	}
	if !isCanonicalUUID(causationID) {
		return StudentProvisioning{}, invalidField("causation_id", "must be a canonical UUID")
	}

	var result StudentProvisioning
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		user, err := scanUser(tx.QueryRow(ctx, `
			SELECT `+userProjection+`
			FROM auth.users
			WHERE id = $1::uuid
			FOR UPDATE`, candidate.UserID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		if err != nil {
			return err
		}
		if user.Status != UserStatusActive {
			return ErrStudentSubjectNotActive
		}
		role, err := scanRole(tx.QueryRow(ctx, `
			SELECT `+roleProjection+`
			FROM auth.roles
			WHERE role_key = $1
			FOR SHARE`, StudentRoleKey))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRoleNotFound
		}
		if err != nil {
			return err
		}
		existing, err := scanRoleAssignment(tx.QueryRow(ctx, `
			SELECT `+roleAssignmentProjection+`
			FROM auth.role_assignments
			WHERE user_id = $1::uuid AND role_id = $2::uuid AND revoked_at IS NULL
			FOR UPDATE`, user.ID, role.ID))
		if err == nil {
			result = StudentProvisioning{
				User: user, Role: role, Assignment: existing, Created: false,
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		candidate.RoleID = role.ID
		assignment, err := NewAuthorizationRepository(tx).AssignRole(ctx, candidate)
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(userRoleChangedPayload{
			UserID: user.ID, RoleID: role.ID,
			Assignment: assignment.ID, Change: "granted",
		})
		if err != nil {
			return fmt.Errorf("encode student role event: %w", err)
		}
		if _, err := outbox.NewRepository(tx).Enqueue(ctx, outbox.Event{
			Type: userRoleChangedEventType, Version: securityAuditEventVersion,
			Source: securityEventSource, Subject: string(user.ID),
			Payload: encoded, OccurredAt: assignment.GrantedAt,
			CausationID: &causationID,
		}); err != nil {
			return fmt.Errorf("enqueue student role event: %w", err)
		}
		result = StudentProvisioning{
			User: user, Role: role, Assignment: assignment, Created: true,
		}
		return nil
	})
	if err != nil {
		return StudentProvisioning{}, err
	}
	return result, nil
}
