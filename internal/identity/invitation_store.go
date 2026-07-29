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

type PostgreSQLInvitationStore struct {
	db SessionDatabase
}

func NewPostgreSQLInvitationStore(db SessionDatabase) *PostgreSQLInvitationStore {
	return &PostgreSQLInvitationStore{db: db}
}

func (store *PostgreSQLInvitationStore) available() error {
	if store == nil || store.db == nil {
		return ErrRepositoryUnavailable
	}
	return nil
}

func (store *PostgreSQLInvitationStore) FindInvitableRole(
	ctx context.Context,
	key string,
) (Role, error) {
	if err := store.available(); err != nil {
		return Role{}, err
	}
	return NewAuthorizationRepository(store.db).FindRoleByKey(ctx, key)
}

func (store *PostgreSQLInvitationStore) CreateInvitation(
	ctx context.Context,
	user User,
	secret OneTimeSecret,
	invitation Invitation,
) (CreatedInvitation, error) {
	if err := store.available(); err != nil {
		return CreatedInvitation{}, err
	}
	if err := user.Validate(); err != nil {
		return CreatedInvitation{}, err
	}
	if user.Status != UserStatusPending {
		return CreatedInvitation{}, invalidField("user_status", "must be pending")
	}
	if err := secret.Validate(); err != nil {
		return CreatedInvitation{}, err
	}
	if secret.UserID != user.ID || secret.Purpose != OneTimeSecretPurposeInvitation {
		return CreatedInvitation{}, invalidField(
			"invitation_secret",
			"must be invitation-purpose and belong to the invited user",
		)
	}
	if err := invitation.Validate(); err != nil {
		return CreatedInvitation{}, err
	}
	if invitation.OneTimeSecretID != secret.ID ||
		!invitation.CreatedAt.Equal(secret.CreatedAt) {
		return CreatedInvitation{}, invalidField(
			"invitation",
			"must match the one-time secret",
		)
	}

	var result CreatedInvitation
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var createErr error
		result.User, createErr = NewUserRepository(tx).Create(ctx, user)
		if createErr != nil {
			return createErr
		}
		result.Secret, createErr = NewOneTimeSecretRepository(tx).Create(ctx, secret)
		if createErr != nil {
			return createErr
		}
		_, createErr = tx.Exec(ctx, `
			INSERT INTO auth.invitations (
			    one_time_secret_id, one_time_secret_purpose,
			    role_id, invited_by, created_at
			) VALUES ($1::uuid, 'invitation', $2::uuid, $3::uuid, $4)`,
			invitation.OneTimeSecretID,
			invitation.RoleID,
			invitation.InvitedBy,
			invitation.CreatedAt,
		)
		if createErr != nil {
			return mapInvitationWriteError("create identity invitation binding", createErr)
		}
		result.Invitation = invitation
		result.Role, createErr = NewAuthorizationRepository(tx).FindRoleByID(
			ctx, invitation.RoleID,
		)
		if createErr != nil {
			return createErr
		}
		record := SecurityAuditRecord{
			Operation:    SecurityOperationInvitationIssue,
			Outcome:      SecurityOutcomeSuccess,
			Reason:       SecurityReasonInvitationIssued,
			ActorID:      &invitation.InvitedBy,
			UserID:       &user.ID,
			InvitationID: &invitation.OneTimeSecretID,
			RoleID:       &invitation.RoleID,
			OccurredAt:   invitation.CreatedAt,
		}
		return enqueueSecurityAudit(ctx, tx, record)
	})
	if err != nil {
		return CreatedInvitation{}, err
	}
	return result, nil
}

func (store *PostgreSQLInvitationStore) FindPendingInvitation(
	ctx context.Context,
	digest SecretDigest,
	at time.Time,
) (PendingInvitation, error) {
	if err := store.available(); err != nil {
		return PendingInvitation{}, err
	}
	if digest.empty() {
		return PendingInvitation{}, invalidField("secret_digest", "is required")
	}
	if err := validateTime("evaluated_at", at); err != nil {
		return PendingInvitation{}, err
	}
	digestBytes := digest.Bytes()
	defer clear(digestBytes)
	var secretID, userID, roleID, roleKey, invitedBy string
	err := store.db.QueryRow(ctx, `
		SELECT
		    ots.id::text,
		    ots.user_id::text,
		    i.role_id::text,
		    r.role_key,
		    i.invited_by::text
		FROM auth.one_time_secrets AS ots
		JOIN auth.invitations AS i
		  ON i.one_time_secret_id = ots.id
		 AND i.one_time_secret_purpose = ots.purpose
		JOIN auth.roles AS r ON r.id = i.role_id
		JOIN auth.users AS u ON u.id = ots.user_id
		WHERE ots.secret_digest = $1
		  AND ots.purpose = 'invitation'
		  AND ots.status = 'active'
		  AND ots.created_at <= $2
		  AND ots.expires_at > $2
		  AND u.status = 'pending'
		  AND r.role_key IN ('platform.admin', 'academy.instructor')`,
		digestBytes, at,
	).Scan(&secretID, &userID, &roleID, &roleKey, &invitedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return PendingInvitation{}, ErrOneTimeSecretNotUsable
	}
	if err != nil {
		return PendingInvitation{}, mapSessionReadError(
			"find pending identity invitation", err,
		)
	}
	secret, err := NewOneTimeSecretRepository(store.db).FindByDigest(
		ctx, digest, OneTimeSecretPurposeInvitation,
	)
	if err != nil {
		return PendingInvitation{}, err
	}
	role, err := NewAuthorizationRepository(store.db).FindRoleByID(ctx, RoleID(roleID))
	if err != nil {
		return PendingInvitation{}, err
	}
	if secret.ID != OneTimeSecretID(secretID) || secret.UserID != UserID(userID) ||
		role.Key != roleKey || !isCanonicalUUID(invitedBy) {
		return PendingInvitation{}, ErrRepositoryFailure
	}
	return PendingInvitation{
		Secret: secret, Role: role, InvitedBy: UserID(invitedBy),
	}, nil
}

func (store *PostgreSQLInvitationStore) AcceptInvitation(
	ctx context.Context,
	pending PendingInvitation,
	credential Credential,
	assignment RoleAssignment,
	acceptedAt time.Time,
) (User, error) {
	if err := store.available(); err != nil {
		return User{}, err
	}
	if err := pending.Secret.Validate(); err != nil {
		return User{}, err
	}
	if err := pending.Role.Validate(); err != nil {
		return User{}, err
	}
	if err := validateUserID(pending.InvitedBy); err != nil {
		return User{}, err
	}
	if err := credential.Validate(); err != nil {
		return User{}, err
	}
	if err := assignment.Validate(); err != nil {
		return User{}, err
	}
	if credential.UserID != pending.Secret.UserID ||
		assignment.UserID != pending.Secret.UserID ||
		assignment.RoleID != pending.Role.ID || assignment.GrantedBy == nil ||
		*assignment.GrantedBy != pending.InvitedBy ||
		!credential.MustChangeAtNextLogin ||
		!credential.CreatedAt.Equal(acceptedAt) ||
		!assignment.GrantedAt.Equal(acceptedAt) {
		return User{}, invalidField("invitation_acceptance", "contains inconsistent state")
	}

	var user User
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		consumed, consumeErr := NewOneTimeSecretRepository(tx).Consume(
			ctx,
			pending.Secret.Digest,
			OneTimeSecretPurposeInvitation,
			acceptedAt,
		)
		if consumeErr != nil {
			return consumeErr
		}
		if consumed.ID != pending.Secret.ID || consumed.UserID != pending.Secret.UserID {
			return ErrOneTimeSecretNotUsable
		}

		var roleID, invitedBy string
		bindingErr := tx.QueryRow(ctx, `
			SELECT role_id::text, invited_by::text
			FROM auth.invitations
			WHERE one_time_secret_id = $1::uuid
			FOR UPDATE`,
			consumed.ID,
		).Scan(&roleID, &invitedBy)
		if errors.Is(bindingErr, pgx.ErrNoRows) {
			return ErrOneTimeSecretNotUsable
		}
		if bindingErr != nil {
			return mapSessionReadError("lock identity invitation binding", bindingErr)
		}
		if RoleID(roleID) != pending.Role.ID || UserID(invitedBy) != pending.InvitedBy {
			return ErrOneTimeSecretNotUsable
		}

		var updateErr error
		user, updateErr = scanUser(tx.QueryRow(ctx, `
			UPDATE auth.users
			SET status = 'active',
			    status_changed_at = $2,
			    email_verified_at = COALESCE(email_verified_at, $2),
			    updated_at = $2
			WHERE id = $1::uuid
			  AND status = 'pending'
			  AND updated_at <= $2
			RETURNING `+userProjection,
			pending.Secret.UserID, acceptedAt,
		))
		if errors.Is(updateErr, pgx.ErrNoRows) {
			return ErrConcurrentRepositoryUpdate
		}
		if updateErr != nil {
			return mapUserWriteError("activate invited identity user", updateErr)
		}
		if _, updateErr = NewCredentialRepository(tx).Create(ctx, credential); updateErr != nil {
			return updateErr
		}
		if _, updateErr = NewAuthorizationRepository(tx).AssignRole(
			ctx, assignment,
		); updateErr != nil {
			return updateErr
		}
		record := SecurityAuditRecord{
			Operation:    SecurityOperationInvitationAccept,
			Outcome:      SecurityOutcomeSuccess,
			Reason:       SecurityReasonInvitationAccepted,
			ActorID:      &pending.InvitedBy,
			UserID:       &user.ID,
			CredentialID: &credential.ID,
			InvitationID: &pending.Secret.ID,
			RoleID:       &pending.Role.ID,
			OccurredAt:   acceptedAt,
		}
		if updateErr = enqueueSecurityAudit(ctx, tx, record); updateErr != nil {
			return updateErr
		}
		if updateErr = enqueueIdentityEvent(
			ctx,
			tx,
			userRoleChangedEventType,
			string(user.ID),
			acceptedAt,
			userRoleChangedPayload{
				UserID: user.ID, RoleID: pending.Role.ID,
				GrantedBy: &pending.InvitedBy, Assignment: assignment.ID,
				Change: "granted",
			},
		); updateErr != nil {
			return updateErr
		}
		return enqueueIdentityEvent(
			ctx,
			tx,
			emailVerifiedEventType,
			string(user.ID),
			acceptedAt,
			emailVerifiedPayload{UserID: user.ID},
		)
	})
	if err != nil {
		return User{}, err
	}
	return user, nil
}

func (store *PostgreSQLInvitationStore) FindInvitationRole(
	ctx context.Context,
	invitationID OneTimeSecretID,
) (Role, error) {
	if err := store.available(); err != nil {
		return Role{}, err
	}
	if err := validateOneTimeSecretID(invitationID); err != nil {
		return Role{}, err
	}
	role, err := scanRole(store.db.QueryRow(ctx, `
		SELECT
		    r.id::text,
		    r.role_key,
		    r.name,
		    r.description,
		    r.system,
		    r.created_at,
		    r.updated_at
		FROM auth.invitations AS i
		JOIN auth.roles AS r ON r.id = i.role_id
		WHERE i.one_time_secret_id = $1::uuid`,
		invitationID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Role{}, ErrOneTimeSecretNotFound
	}
	if err != nil {
		return Role{}, mapSessionReadError("find identity invitation role", err)
	}
	return role, nil
}

func (store *PostgreSQLInvitationStore) RevokeInvitation(
	ctx context.Context,
	invitationID OneTimeSecretID,
	revokedBy UserID,
	revokedAt time.Time,
	reason string,
) (OneTimeSecret, error) {
	if err := store.available(); err != nil {
		return OneTimeSecret{}, err
	}
	if err := validateUserID(revokedBy); err != nil {
		return OneTimeSecret{}, err
	}
	var revoked OneTimeSecret
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var revokeErr error
		revoked, revokeErr = NewOneTimeSecretRepository(tx).Revoke(
			ctx,
			invitationID,
			OneTimeSecretPurposeInvitation,
			revokedAt,
			reason,
		)
		if revokeErr != nil {
			return revokeErr
		}
		record := SecurityAuditRecord{
			Operation:    SecurityOperationInvitationRevoke,
			Outcome:      SecurityOutcomeSuccess,
			Reason:       SecurityReasonInvitationRevoked,
			ActorID:      &revokedBy,
			UserID:       &revoked.UserID,
			InvitationID: &revoked.ID,
			OccurredAt:   revokedAt,
		}
		return enqueueSecurityAudit(ctx, tx, record)
	})
	if err != nil {
		return OneTimeSecret{}, err
	}
	return revoked, nil
}

func mapInvitationWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) {
		return fmt.Errorf("%s: %w", operation, err)
	}
	if pgError.Code == "23503" {
		switch pgError.ConstraintName {
		case "invitations_secret_fk":
			return fmt.Errorf("%s: %w", operation, ErrOneTimeSecretNotFound)
		case "invitations_role_fk":
			return fmt.Errorf("%s: %w", operation, ErrRoleNotFound)
		case "invitations_invited_by_fk":
			return fmt.Errorf("%s: %w", operation, ErrUserNotFound)
		}
	}
	return sanitizedPostgreSQLError(operation, pgError)
}
