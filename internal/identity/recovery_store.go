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

const supersededRecoverySecretReason = "superseded"

type PostgreSQLRecoveryStore struct {
	db SessionDatabase
}

func NewPostgreSQLRecoveryStore(db SessionDatabase) *PostgreSQLRecoveryStore {
	return &PostgreSQLRecoveryStore{db: db}
}

func (store *PostgreSQLRecoveryStore) available() error {
	if store == nil || store.db == nil {
		return ErrRepositoryUnavailable
	}
	return nil
}

func (store *PostgreSQLRecoveryStore) IssuePasswordReset(
	ctx context.Context,
	normalizedEmail string,
	issue RecoverySecretIssue,
) (User, OneTimeSecret, error) {
	if err := store.available(); err != nil {
		return User{}, OneTimeSecret{}, err
	}
	if normalized, err := NormalizeEmail(normalizedEmail); err != nil {
		return User{}, OneTimeSecret{}, err
	} else if normalized != normalizedEmail {
		return User{}, OneTimeSecret{}, invalidField("normalized_email", "must be normalized")
	}
	if err := issue.Validate(); err != nil {
		return User{}, OneTimeSecret{}, err
	}
	if issue.Purpose != OneTimeSecretPurposePasswordReset {
		return User{}, OneTimeSecret{}, invalidField(
			"one_time_secret_purpose", "must be password_reset",
		)
	}

	var user User
	var secret OneTimeSecret
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		credential, subject, findErr := findLockedPasswordResetSubject(
			ctx, tx, normalizedEmail,
		)
		if findErr != nil {
			return findErr
		}
		user = subject
		if revokeErr := revokeActiveRecoverySecrets(
			ctx, tx, user.ID, issue.Purpose, issue.IssuedAt,
		); revokeErr != nil {
			return revokeErr
		}
		secret = recoveryOneTimeSecret(user.ID, issue)
		var createErr error
		secret, createErr = NewOneTimeSecretRepository(tx).Create(ctx, secret)
		if createErr != nil {
			return createErr
		}
		_, createErr = tx.Exec(ctx, `
			INSERT INTO auth.password_resets (
			    one_time_secret_id, user_id, one_time_secret_purpose,
			    credential_id, credential_updated_at,
			    normalized_email, created_at
			) VALUES (
			    $1::uuid, $2::uuid, 'password_reset',
			    $3::uuid, $4, $5, $6
			)`,
			secret.ID, user.ID, credential.ID, credential.UpdatedAt,
			user.NormalizedEmail, issue.IssuedAt,
		)
		if createErr = mapRecoveryWriteError(
			"create identity password reset binding", createErr,
		); createErr != nil {
			return createErr
		}
		record := SecurityAuditRecord{
			Operation:    SecurityOperationPasswordResetRequest,
			Outcome:      SecurityOutcomeSuccess,
			Reason:       SecurityReasonRecoveryIssued,
			UserID:       &user.ID,
			CredentialID: &credential.ID,
			OccurredAt:   issue.IssuedAt,
		}
		return enqueueSecurityAudit(ctx, tx, record)
	})
	if err != nil {
		return User{}, OneTimeSecret{}, err
	}
	return user, secret, nil
}

func (store *PostgreSQLRecoveryStore) FindPendingPasswordReset(
	ctx context.Context,
	digest SecretDigest,
	at time.Time,
) (PendingPasswordReset, error) {
	if err := store.available(); err != nil {
		return PendingPasswordReset{}, err
	}
	if digest.empty() {
		return PendingPasswordReset{}, invalidField("secret_digest", "is required")
	}
	if err := validateTime("evaluated_at", at); err != nil {
		return PendingPasswordReset{}, err
	}
	digestBytes := digest.Bytes()
	defer clear(digestBytes)
	var secretID, userID, credentialID, normalizedEmail string
	var credentialUpdatedAt, createdAt time.Time
	err := store.db.QueryRow(ctx, `
		SELECT
		    ots.id::text,
		    ots.user_id::text,
		    pr.credential_id::text,
		    pr.credential_updated_at,
		    pr.normalized_email,
		    pr.created_at
		FROM auth.one_time_secrets AS ots
		JOIN auth.password_resets AS pr
		  ON pr.one_time_secret_id = ots.id
		 AND pr.user_id = ots.user_id
		 AND pr.one_time_secret_purpose = ots.purpose
		JOIN auth.users AS u ON u.id = ots.user_id
		JOIN auth.credentials AS c
		  ON c.id = pr.credential_id AND c.user_id = pr.user_id
		WHERE ots.secret_digest = $1
		  AND ots.purpose = 'password_reset'
		  AND ots.status = 'active'
		  AND ots.created_at <= $2
		  AND ots.expires_at > $2
		  AND u.status = 'active'
		  AND u.normalized_email = pr.normalized_email
		  AND c.kind = 'password'
		  AND c.status = 'active'
		  AND c.updated_at = pr.credential_updated_at`,
		digestBytes, at,
	).Scan(
		&secretID, &userID, &credentialID, &credentialUpdatedAt,
		&normalizedEmail, &createdAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return PendingPasswordReset{}, ErrOneTimeSecretNotUsable
	}
	if err != nil {
		return PendingPasswordReset{}, mapSessionReadError(
			"find pending identity password reset", err,
		)
	}
	secret, err := NewOneTimeSecretRepository(store.db).FindByDigest(
		ctx, digest, OneTimeSecretPurposePasswordReset,
	)
	if err != nil {
		return PendingPasswordReset{}, err
	}
	user, err := NewUserRepository(store.db).FindByID(ctx, UserID(userID))
	if err != nil {
		return PendingPasswordReset{}, err
	}
	credential, err := NewCredentialRepository(store.db).FindByID(
		ctx, CredentialID(credentialID),
	)
	if err != nil {
		return PendingPasswordReset{}, err
	}
	binding := PasswordResetBinding{
		OneTimeSecretID: OneTimeSecretID(secretID), UserID: UserID(userID),
		CredentialID:        CredentialID(credentialID),
		CredentialUpdatedAt: credentialUpdatedAt,
		NormalizedEmail:     normalizedEmail, CreatedAt: createdAt,
	}
	if err := binding.Validate(); err != nil {
		return PendingPasswordReset{}, fmt.Errorf("decode password reset binding: %w", err)
	}
	if secret.ID != binding.OneTimeSecretID || secret.UserID != binding.UserID ||
		user.ID != binding.UserID || credential.ID != binding.CredentialID ||
		credential.UserID != binding.UserID ||
		!credential.UpdatedAt.Equal(binding.CredentialUpdatedAt) ||
		user.NormalizedEmail != binding.NormalizedEmail {
		return PendingPasswordReset{}, ErrOneTimeSecretNotUsable
	}
	return PendingPasswordReset{
		Secret: secret, User: user, Credential: credential, Binding: binding,
	}, nil
}

func (store *PostgreSQLRecoveryStore) RevokePasswordReset(
	ctx context.Context,
	secretID OneTimeSecretID,
	userID UserID,
	digest SecretDigest,
	revokedAt time.Time,
	reason string,
) error {
	if err := store.available(); err != nil {
		return err
	}
	if err := validateOneTimeSecretID(secretID); err != nil {
		return err
	}
	if err := validateUserID(userID); err != nil {
		return err
	}
	if digest.empty() {
		return invalidField("secret_digest", "is required")
	}
	if err := validateTime("revoked_at", revokedAt); err != nil {
		return err
	}
	if err := validateReason("revocation_reason", reason); err != nil {
		return err
	}
	digestBytes := digest.Bytes()
	defer clear(digestBytes)

	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var credentialID CredentialID
		if err := tx.QueryRow(ctx, `
			SELECT reset.credential_id::text
			FROM auth.one_time_secrets AS secret
			JOIN auth.password_resets AS reset
			  ON reset.one_time_secret_id = secret.id
			 AND reset.user_id = secret.user_id
			 AND reset.one_time_secret_purpose = secret.purpose
			WHERE secret.id = $1::uuid
			  AND secret.user_id = $2::uuid
			  AND secret.purpose = 'password_reset'
			  AND secret.secret_digest = $3
			  AND secret.status = 'active'
			FOR UPDATE OF secret`,
			secretID, userID, digestBytes,
		).Scan(&credentialID); errors.Is(err, pgx.ErrNoRows) {
			return ErrOneTimeSecretNotUsable
		} else if err != nil {
			return err
		}
		if _, err := NewOneTimeSecretRepository(tx).Revoke(
			ctx, secretID, OneTimeSecretPurposePasswordReset, revokedAt, reason,
		); err != nil {
			return err
		}
		return enqueueSecurityAudit(ctx, tx, SecurityAuditRecord{
			Operation: SecurityOperationPasswordResetRequest,
			Outcome:   SecurityOutcomeFailure, Reason: SecurityReasonUnavailable,
			UserID: &userID, CredentialID: &credentialID, OccurredAt: revokedAt,
		})
	})
	if err != nil {
		return mapRecoveryWriteError("revoke identity password reset delivery", err)
	}
	return nil
}

func (store *PostgreSQLRecoveryStore) CompletePasswordReset(
	ctx context.Context,
	pending PendingPasswordReset,
	hash PasswordHash,
	completedAt time.Time,
) (PasswordResetCompletion, error) {
	if err := store.available(); err != nil {
		return PasswordResetCompletion{}, err
	}
	if err := validatePendingPasswordReset(pending); err != nil {
		return PasswordResetCompletion{}, err
	}
	if hash.empty() {
		return PasswordResetCompletion{}, invalidField("password_hash", "is required")
	}
	if err := validateTime("completed_at", completedAt); err != nil {
		return PasswordResetCompletion{}, err
	}

	var result PasswordResetCompletion
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		consumed, consumeErr := NewOneTimeSecretRepository(tx).Consume(
			ctx, pending.Secret.Digest,
			OneTimeSecretPurposePasswordReset, completedAt,
		)
		if consumeErr != nil {
			return consumeErr
		}
		if consumed.ID != pending.Secret.ID || consumed.UserID != pending.Secret.UserID {
			return ErrOneTimeSecretNotUsable
		}

		binding, bindingErr := lockPasswordResetBinding(ctx, tx, consumed.ID)
		if bindingErr != nil {
			return bindingErr
		}
		user, userErr := lockRecoveryUser(ctx, tx, consumed.UserID)
		if userErr != nil {
			return userErr
		}
		credential, credentialErr := lockRecoveryCredential(
			ctx, tx, binding.CredentialID,
		)
		if credentialErr != nil {
			return credentialErr
		}
		if binding != pending.Binding || user.ID != binding.UserID ||
			user.Status != UserStatusActive ||
			user.NormalizedEmail != binding.NormalizedEmail ||
			credential.ID != binding.CredentialID ||
			credential.UserID != binding.UserID || !credential.IsActive() ||
			credential.Kind != CredentialKindPassword ||
			!credential.UpdatedAt.Equal(binding.CredentialUpdatedAt) {
			return ErrOneTimeSecretNotUsable
		}

		updated := credential
		updated.PasswordAlgorithm = PasswordAlgorithmArgon2id
		updated.PasswordHash = hash
		updated.MustChangeAtNextLogin = false
		updated.UpdatedAt = completedAt
		updatedCredential, updateErr := NewCredentialRepository(tx).Update(
			ctx, updated, credential.UpdatedAt,
		)
		if updateErr != nil {
			return updateErr
		}
		revoked, revokeErr := revokeAllSessionsForUser(
			ctx, tx, credential.UserID, completedAt,
			SessionRevocationReasonPasswordReset,
		)
		if revokeErr != nil {
			return revokeErr
		}
		result = PasswordResetCompletion{
			Credential: updatedCredential, RevokedSessions: revoked,
		}
		record := SecurityAuditRecord{
			Operation:       SecurityOperationPasswordResetConfirm,
			Outcome:         SecurityOutcomeSuccess,
			Reason:          SecurityReasonPasswordChanged,
			UserID:          &updatedCredential.UserID,
			CredentialID:    &updatedCredential.ID,
			RevokedSessions: revoked,
			OccurredAt:      completedAt,
		}
		if updateErr = enqueueSecurityAudit(ctx, tx, record); updateErr != nil {
			return updateErr
		}
		return enqueueIdentityEvent(
			ctx,
			tx,
			passwordChangedEventType,
			string(updatedCredential.UserID),
			completedAt,
			passwordChangedPayload{
				UserID: updatedCredential.UserID, CredentialID: updatedCredential.ID,
				Reason: "password_reset", RevokedSessions: revoked,
			},
		)
	})
	if err != nil {
		return PasswordResetCompletion{}, err
	}
	return result, nil
}

func (store *PostgreSQLRecoveryStore) IssuePasswordSetup(
	ctx context.Context,
	normalizedEmail string,
	issue RecoverySecretIssue,
) (User, OneTimeSecret, error) {
	if err := store.available(); err != nil {
		return User{}, OneTimeSecret{}, err
	}
	if normalized, err := NormalizeEmail(normalizedEmail); err != nil {
		return User{}, OneTimeSecret{}, err
	} else if normalized != normalizedEmail {
		return User{}, OneTimeSecret{}, invalidField("normalized_email", "must be normalized")
	}
	if err := issue.Validate(); err != nil {
		return User{}, OneTimeSecret{}, err
	}
	if issue.Purpose != OneTimeSecretPurposePasswordSetup {
		return User{}, OneTimeSecret{}, invalidField(
			"one_time_secret_purpose", "must be password_setup",
		)
	}

	var user User
	var secret OneTimeSecret
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var findErr error
		user, findErr = findLockedPasswordSetupSubject(ctx, tx, normalizedEmail)
		if findErr != nil {
			return findErr
		}
		if revokeErr := revokeActiveRecoverySecrets(
			ctx, tx, user.ID, issue.Purpose, issue.IssuedAt,
		); revokeErr != nil {
			return revokeErr
		}
		secret = recoveryOneTimeSecret(user.ID, issue)
		var createErr error
		secret, createErr = NewOneTimeSecretRepository(tx).Create(ctx, secret)
		if createErr != nil {
			return createErr
		}
		_, createErr = tx.Exec(ctx, `
			INSERT INTO auth.password_setups (
			    one_time_secret_id, user_id, one_time_secret_purpose,
			    normalized_email, created_at
			) VALUES ($1::uuid, $2::uuid, 'password_setup', $3, $4)`,
			secret.ID, user.ID, user.NormalizedEmail, issue.IssuedAt,
		)
		if createErr = mapRecoveryWriteError(
			"create identity password setup binding", createErr,
		); createErr != nil {
			return createErr
		}
		return enqueueSecurityAudit(ctx, tx, SecurityAuditRecord{
			Operation: SecurityOperationPasswordSetupIssue,
			Outcome:   SecurityOutcomeSuccess, Reason: SecurityReasonRecoveryIssued,
			UserID: &user.ID, OccurredAt: issue.IssuedAt,
		})
	})
	if err != nil {
		return User{}, OneTimeSecret{}, err
	}
	return user, secret, nil
}

func (store *PostgreSQLRecoveryStore) FindPendingPasswordSetup(
	ctx context.Context,
	digest SecretDigest,
	at time.Time,
) (PendingPasswordSetup, error) {
	if err := store.available(); err != nil {
		return PendingPasswordSetup{}, err
	}
	if digest.empty() {
		return PendingPasswordSetup{}, invalidField("secret_digest", "is required")
	}
	if err := validateTime("evaluated_at", at); err != nil {
		return PendingPasswordSetup{}, err
	}
	digestBytes := digest.Bytes()
	defer clear(digestBytes)
	var secretID, userID, normalizedEmail string
	var createdAt time.Time
	err := store.db.QueryRow(ctx, `
		SELECT secret.id::text, secret.user_id::text,
		       setup.normalized_email, setup.created_at
		FROM auth.one_time_secrets AS secret
		JOIN auth.password_setups AS setup
		  ON setup.one_time_secret_id = secret.id
		 AND setup.user_id = secret.user_id
		 AND setup.one_time_secret_purpose = secret.purpose
		JOIN auth.users AS users ON users.id = secret.user_id
		WHERE secret.secret_digest = $1
		  AND secret.purpose = 'password_setup'
		  AND secret.status = 'active'
		  AND secret.created_at <= $2 AND secret.expires_at > $2
		  AND users.status = 'active' AND users.email_verified_at IS NOT NULL
		  AND users.normalized_email = setup.normalized_email
		  AND NOT EXISTS (
		      SELECT 1 FROM auth.credentials AS credential
		      WHERE credential.user_id = users.id
		        AND credential.kind = 'password' AND credential.status = 'active'
		  )`, digestBytes, at,
	).Scan(&secretID, &userID, &normalizedEmail, &createdAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PendingPasswordSetup{}, ErrOneTimeSecretNotUsable
	}
	if err != nil {
		return PendingPasswordSetup{}, mapSessionReadError("find pending identity password setup", err)
	}
	secret, err := NewOneTimeSecretRepository(store.db).FindByDigest(
		ctx, digest, OneTimeSecretPurposePasswordSetup,
	)
	if err != nil {
		return PendingPasswordSetup{}, err
	}
	user, err := NewUserRepository(store.db).FindByID(ctx, UserID(userID))
	if err != nil {
		return PendingPasswordSetup{}, err
	}
	binding := PasswordSetupBinding{
		OneTimeSecretID: OneTimeSecretID(secretID), UserID: UserID(userID),
		NormalizedEmail: normalizedEmail, CreatedAt: createdAt,
	}
	pending := PendingPasswordSetup{Secret: secret, User: user, Binding: binding}
	if err := validatePendingPasswordSetup(pending); err != nil {
		return PendingPasswordSetup{}, err
	}
	return pending, nil
}

func (store *PostgreSQLRecoveryStore) CompletePasswordSetup(
	ctx context.Context,
	pending PendingPasswordSetup,
	credentialID CredentialID,
	hash PasswordHash,
	completedAt time.Time,
) (PasswordSetupCompletion, error) {
	if err := store.available(); err != nil {
		return PasswordSetupCompletion{}, err
	}
	if err := validatePendingPasswordSetup(pending); err != nil {
		return PasswordSetupCompletion{}, err
	}
	if err := validateCredentialID(credentialID); err != nil {
		return PasswordSetupCompletion{}, err
	}
	if hash.empty() {
		return PasswordSetupCompletion{}, invalidField("password_hash", "is required")
	}
	if err := validateTime("completed_at", completedAt); err != nil {
		return PasswordSetupCompletion{}, err
	}

	var result PasswordSetupCompletion
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		consumed, err := NewOneTimeSecretRepository(tx).Consume(
			ctx, pending.Secret.Digest, OneTimeSecretPurposePasswordSetup, completedAt,
		)
		if err != nil {
			return err
		}
		if consumed.ID != pending.Secret.ID || consumed.UserID != pending.Secret.UserID {
			return ErrOneTimeSecretNotUsable
		}
		binding, err := lockPasswordSetupBinding(ctx, tx, consumed.ID)
		if err != nil {
			return err
		}
		user, err := lockRecoveryUser(ctx, tx, consumed.UserID)
		if err != nil {
			return err
		}
		if binding != pending.Binding || user.ID != binding.UserID ||
			user.Status != UserStatusActive || user.EmailVerifiedAt == nil ||
			user.NormalizedEmail != binding.NormalizedEmail {
			return ErrOneTimeSecretNotUsable
		}
		var activeCredential bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
			    SELECT 1 FROM auth.credentials
			    WHERE user_id = $1::uuid AND kind = 'password' AND status = 'active'
			)`, user.ID).Scan(&activeCredential); err != nil {
			return err
		}
		if activeCredential {
			return ErrOneTimeSecretNotUsable
		}
		credential, err := NewPasswordCredential(NewPasswordCredentialParams{
			ID: credentialID, UserID: user.ID, Algorithm: PasswordAlgorithmArgon2id,
			EncodedHash: hash.Encoded(), CreatedAt: completedAt,
		})
		if err != nil {
			return err
		}
		credential, err = NewCredentialRepository(tx).Create(ctx, credential)
		if err != nil {
			return err
		}
		result = PasswordSetupCompletion{Credential: credential}
		if err := enqueueSecurityAudit(ctx, tx, SecurityAuditRecord{
			Operation: SecurityOperationPasswordSetupConfirm,
			Outcome:   SecurityOutcomeSuccess, Reason: SecurityReasonPasswordChanged,
			UserID: &user.ID, CredentialID: &credential.ID, OccurredAt: completedAt,
		}); err != nil {
			return err
		}
		return enqueueIdentityEvent(ctx, tx, passwordChangedEventType, string(user.ID), completedAt,
			passwordChangedPayload{UserID: user.ID, CredentialID: credential.ID, Reason: "password_setup"})
	})
	if err != nil {
		return PasswordSetupCompletion{}, err
	}
	return result, nil
}

func (store *PostgreSQLRecoveryStore) RevokePasswordSetup(
	ctx context.Context,
	secretID OneTimeSecretID,
	userID UserID,
	digest SecretDigest,
	revokedAt time.Time,
	reason string,
) error {
	if err := store.available(); err != nil {
		return err
	}
	if err := validateOneTimeSecretID(secretID); err != nil {
		return err
	}
	if err := validateUserID(userID); err != nil {
		return err
	}
	if digest.empty() {
		return invalidField("secret_digest", "is required")
	}
	if err := validateTime("revoked_at", revokedAt); err != nil {
		return err
	}
	if err := validateReason("revocation_reason", reason); err != nil {
		return err
	}
	digestBytes := digest.Bytes()
	defer clear(digestBytes)
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var boundUser UserID
		if err := tx.QueryRow(ctx, `
			SELECT setup.user_id::text
			FROM auth.one_time_secrets AS secret
			JOIN auth.password_setups AS setup
			  ON setup.one_time_secret_id = secret.id
			 AND setup.user_id = secret.user_id
			 AND setup.one_time_secret_purpose = secret.purpose
			WHERE secret.id = $1::uuid AND secret.user_id = $2::uuid
			  AND secret.purpose = 'password_setup'
			  AND secret.secret_digest = $3 AND secret.status = 'active'
			FOR UPDATE OF secret`, secretID, userID, digestBytes,
		).Scan(&boundUser); errors.Is(err, pgx.ErrNoRows) {
			return ErrOneTimeSecretNotUsable
		} else if err != nil {
			return err
		}
		if boundUser != userID {
			return ErrOneTimeSecretNotUsable
		}
		if _, err := NewOneTimeSecretRepository(tx).Revoke(
			ctx, secretID, OneTimeSecretPurposePasswordSetup, revokedAt, reason,
		); err != nil {
			return err
		}
		return enqueueSecurityAudit(ctx, tx, SecurityAuditRecord{
			Operation: SecurityOperationPasswordSetupIssue,
			Outcome:   SecurityOutcomeFailure, Reason: SecurityReasonUnavailable,
			UserID: &userID, OccurredAt: revokedAt,
		})
	})
	return mapRecoveryWriteError("revoke identity password setup delivery", err)
}

func (store *PostgreSQLRecoveryStore) IssueEmailVerification(
	ctx context.Context,
	normalizedEmail string,
	issue RecoverySecretIssue,
) (User, OneTimeSecret, error) {
	if err := store.available(); err != nil {
		return User{}, OneTimeSecret{}, err
	}
	if normalized, err := NormalizeEmail(normalizedEmail); err != nil {
		return User{}, OneTimeSecret{}, err
	} else if normalized != normalizedEmail {
		return User{}, OneTimeSecret{}, invalidField("normalized_email", "must be normalized")
	}
	if err := issue.Validate(); err != nil {
		return User{}, OneTimeSecret{}, err
	}
	if issue.Purpose != OneTimeSecretPurposeEmailVerification {
		return User{}, OneTimeSecret{}, invalidField(
			"one_time_secret_purpose", "must be email_verification",
		)
	}

	var user User
	var secret OneTimeSecret
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var findErr error
		user, findErr = findLockedEmailVerificationSubject(ctx, tx, normalizedEmail)
		if findErr != nil {
			return findErr
		}
		if revokeErr := revokeActiveRecoverySecrets(
			ctx, tx, user.ID, issue.Purpose, issue.IssuedAt,
		); revokeErr != nil {
			return revokeErr
		}
		secret = recoveryOneTimeSecret(user.ID, issue)
		var createErr error
		secret, createErr = NewOneTimeSecretRepository(tx).Create(ctx, secret)
		if createErr != nil {
			return createErr
		}
		_, createErr = tx.Exec(ctx, `
			INSERT INTO auth.email_verifications (
			    one_time_secret_id, user_id, one_time_secret_purpose,
			    normalized_email, created_at
			) VALUES (
			    $1::uuid, $2::uuid, 'email_verification', $3, $4
			)`,
			secret.ID, user.ID, user.NormalizedEmail, issue.IssuedAt,
		)
		if createErr = mapRecoveryWriteError(
			"create identity email verification binding", createErr,
		); createErr != nil {
			return createErr
		}
		record := SecurityAuditRecord{
			Operation:  SecurityOperationEmailVerificationRequest,
			Outcome:    SecurityOutcomeSuccess,
			Reason:     SecurityReasonRecoveryIssued,
			UserID:     &user.ID,
			OccurredAt: issue.IssuedAt,
		}
		return enqueueSecurityAudit(ctx, tx, record)
	})
	if err != nil {
		return User{}, OneTimeSecret{}, err
	}
	return user, secret, nil
}

func (store *PostgreSQLRecoveryStore) FindPendingEmailVerification(
	ctx context.Context,
	digest SecretDigest,
	at time.Time,
) (PendingEmailVerification, error) {
	if err := store.available(); err != nil {
		return PendingEmailVerification{}, err
	}
	if digest.empty() {
		return PendingEmailVerification{}, invalidField("secret_digest", "is required")
	}
	if err := validateTime("evaluated_at", at); err != nil {
		return PendingEmailVerification{}, err
	}
	digestBytes := digest.Bytes()
	defer clear(digestBytes)
	var secretID, userID, normalizedEmail string
	var createdAt time.Time
	err := store.db.QueryRow(ctx, `
		SELECT
		    ots.id::text,
		    ots.user_id::text,
		    ev.normalized_email,
		    ev.created_at
		FROM auth.one_time_secrets AS ots
		JOIN auth.email_verifications AS ev
		  ON ev.one_time_secret_id = ots.id
		 AND ev.user_id = ots.user_id
		 AND ev.one_time_secret_purpose = ots.purpose
		JOIN auth.users AS u ON u.id = ots.user_id
		WHERE ots.secret_digest = $1
		  AND ots.purpose = 'email_verification'
		  AND ots.status = 'active'
		  AND ots.created_at <= $2
		  AND ots.expires_at > $2
		  AND u.status IN ('pending', 'active')
		  AND u.email_verified_at IS NULL
		  AND u.normalized_email = ev.normalized_email
		  AND (
		      u.status = 'active'
		      OR NOT EXISTS (
		          SELECT 1
		          FROM auth.invitations AS invitation
		          JOIN auth.one_time_secrets AS invitation_secret
		            ON invitation_secret.id = invitation.one_time_secret_id
		           AND invitation_secret.purpose = invitation.one_time_secret_purpose
		          WHERE invitation_secret.user_id = u.id
		      )
		  )`,
		digestBytes, at,
	).Scan(&secretID, &userID, &normalizedEmail, &createdAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PendingEmailVerification{}, ErrOneTimeSecretNotUsable
	}
	if err != nil {
		return PendingEmailVerification{}, mapSessionReadError(
			"find pending identity email verification", err,
		)
	}
	secret, err := NewOneTimeSecretRepository(store.db).FindByDigest(
		ctx, digest, OneTimeSecretPurposeEmailVerification,
	)
	if err != nil {
		return PendingEmailVerification{}, err
	}
	user, err := NewUserRepository(store.db).FindByID(ctx, UserID(userID))
	if err != nil {
		return PendingEmailVerification{}, err
	}
	binding := EmailVerificationBinding{
		OneTimeSecretID: OneTimeSecretID(secretID), UserID: UserID(userID),
		NormalizedEmail: normalizedEmail, CreatedAt: createdAt,
	}
	if err := binding.Validate(); err != nil {
		return PendingEmailVerification{}, fmt.Errorf(
			"decode email verification binding: %w", err,
		)
	}
	if secret.ID != binding.OneTimeSecretID || secret.UserID != binding.UserID ||
		user.ID != binding.UserID || user.NormalizedEmail != binding.NormalizedEmail {
		return PendingEmailVerification{}, ErrOneTimeSecretNotUsable
	}
	return PendingEmailVerification{Secret: secret, User: user, Binding: binding}, nil
}

func (store *PostgreSQLRecoveryStore) CompleteEmailVerification(
	ctx context.Context,
	pending PendingEmailVerification,
	completedAt time.Time,
) (User, error) {
	if err := store.available(); err != nil {
		return User{}, err
	}
	if err := validatePendingEmailVerification(pending); err != nil {
		return User{}, err
	}
	if err := validateTime("completed_at", completedAt); err != nil {
		return User{}, err
	}

	var verified User
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		consumed, consumeErr := NewOneTimeSecretRepository(tx).Consume(
			ctx, pending.Secret.Digest,
			OneTimeSecretPurposeEmailVerification, completedAt,
		)
		if consumeErr != nil {
			return consumeErr
		}
		if consumed.ID != pending.Secret.ID || consumed.UserID != pending.Secret.UserID {
			return ErrOneTimeSecretNotUsable
		}
		binding, bindingErr := lockEmailVerificationBinding(ctx, tx, consumed.ID)
		if bindingErr != nil {
			return bindingErr
		}
		user, userErr := lockRecoveryUser(ctx, tx, consumed.UserID)
		if userErr != nil {
			return userErr
		}
		if binding != pending.Binding || user.ID != binding.UserID ||
			(user.Status != UserStatusPending && user.Status != UserStatusActive) ||
			user.EmailVerifiedAt != nil ||
			user.NormalizedEmail != binding.NormalizedEmail {
			return ErrOneTimeSecretNotUsable
		}
		if user.Status == UserStatusPending {
			hasInvitation, invitationErr := hasInvitationBinding(ctx, tx, user.ID)
			if invitationErr != nil {
				return invitationErr
			}
			if hasInvitation {
				return ErrOneTimeSecretNotUsable
			}
		}
		updated := user
		if updated.Status == UserStatusPending {
			updated.Status = UserStatusActive
			updated.StatusChangedAt = completedAt
		}
		updated.EmailVerifiedAt = &completedAt
		updated.UpdatedAt = completedAt
		var updateErr error
		verified, updateErr = NewUserRepository(tx).Update(
			ctx, updated, user.UpdatedAt,
		)
		if updateErr != nil {
			return updateErr
		}
		record := SecurityAuditRecord{
			Operation:  SecurityOperationEmailVerificationConfirm,
			Outcome:    SecurityOutcomeSuccess,
			Reason:     SecurityReasonEmailVerified,
			UserID:     &verified.ID,
			OccurredAt: completedAt,
		}
		if updateErr = enqueueSecurityAudit(ctx, tx, record); updateErr != nil {
			return updateErr
		}
		return enqueueIdentityEvent(
			ctx,
			tx,
			emailVerifiedEventType,
			string(verified.ID),
			completedAt,
			emailVerifiedPayload{UserID: verified.ID},
		)
	})
	if err != nil {
		return User{}, err
	}
	return verified, nil
}

func findLockedPasswordResetSubject(
	ctx context.Context,
	tx database.Transaction,
	normalizedEmail string,
) (Credential, User, error) {
	user, credential, err := scanLoginIdentity(tx.QueryRow(ctx, `
		SELECT
		    u.id::text,
		    u.email,
		    u.normalized_email,
		    u.status,
		    u.status_changed_at,
		    u.email_verified_at,
		    u.created_at,
		    u.updated_at,
		    c.id::text,
		    c.user_id::text,
		    c.kind,
		    c.password_algorithm,
		    c.password_hash,
		    c.status,
		    c.must_change_at_next_login,
		    c.last_verified_at,
		    c.revoked_at,
		    c.created_at,
		    c.updated_at
		FROM auth.users AS u
		JOIN auth.credentials AS c ON c.user_id = u.id
		WHERE u.normalized_email = $1
		  AND u.status = 'active'
		  AND c.kind = 'password'
		  AND c.status = 'active'
		FOR UPDATE OF u, c`,
		normalizedEmail,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Credential{}, User{}, errRecoverySubjectNotEligible
	}
	if err != nil {
		return Credential{}, User{}, mapSessionReadError(
			"find password reset subject", err,
		)
	}
	return credential, user, nil
}

func findLockedEmailVerificationSubject(
	ctx context.Context,
	tx database.Transaction,
	normalizedEmail string,
) (User, error) {
	user, err := scanUser(tx.QueryRow(ctx, `
		SELECT
		    id::text, email, normalized_email, status, status_changed_at,
		    email_verified_at, created_at, updated_at
		FROM auth.users
		WHERE normalized_email = $1
		  AND status IN ('pending', 'active')
		  AND email_verified_at IS NULL
		  AND (
		      status = 'active'
		      OR NOT EXISTS (
		          SELECT 1
		          FROM auth.invitations AS invitation
		          JOIN auth.one_time_secrets AS invitation_secret
		            ON invitation_secret.id = invitation.one_time_secret_id
		           AND invitation_secret.purpose = invitation.one_time_secret_purpose
		          WHERE invitation_secret.user_id = auth.users.id
		      )
		  )
		FOR UPDATE`,
		normalizedEmail,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, errRecoverySubjectNotEligible
	}
	if err != nil {
		return User{}, mapSessionReadError("find email verification subject", err)
	}
	return user, nil
}

func findLockedPasswordSetupSubject(
	ctx context.Context,
	tx database.Transaction,
	normalizedEmail string,
) (User, error) {
	user, err := scanUser(tx.QueryRow(ctx, `
		SELECT `+userProjection+`
		FROM auth.users
		WHERE normalized_email = $1
		  AND status = 'active'
		  AND email_verified_at IS NOT NULL
		  AND NOT EXISTS (
		      SELECT 1 FROM auth.credentials AS credential
		      WHERE credential.user_id = auth.users.id
		        AND credential.kind = 'password' AND credential.status = 'active'
		  )
		FOR UPDATE`, normalizedEmail,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, errRecoverySubjectNotEligible
	}
	if err != nil {
		return User{}, mapSessionReadError("find password setup subject", err)
	}
	return user, nil
}

func hasInvitationBinding(
	ctx context.Context,
	tx database.Transaction,
	userID UserID,
) (bool, error) {
	var exists bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1
		    FROM auth.invitations AS invitation
		    JOIN auth.one_time_secrets AS invitation_secret
		      ON invitation_secret.id = invitation.one_time_secret_id
		     AND invitation_secret.purpose = invitation.one_time_secret_purpose
		    WHERE invitation_secret.user_id = $1::uuid
		)`,
		userID,
	).Scan(&exists)
	if err != nil {
		return false, mapSessionReadError(
			"check identity invitation binding during email verification", err,
		)
	}
	return exists, nil
}

func recoveryOneTimeSecret(userID UserID, issue RecoverySecretIssue) OneTimeSecret {
	return OneTimeSecret{
		ID: issue.ID, UserID: userID, Purpose: issue.Purpose,
		Digest: issue.Digest, Status: OneTimeSecretStatusActive,
		ExpiresAt: issue.ExpiresAt, CreatedAt: issue.IssuedAt, UpdatedAt: issue.IssuedAt,
	}
}

func revokeActiveRecoverySecrets(
	ctx context.Context,
	tx database.Transaction,
	userID UserID,
	purpose OneTimeSecretPurpose,
	revokedAt time.Time,
) error {
	_, err := tx.Exec(ctx, `
		UPDATE auth.one_time_secrets
		SET status = 'revoked',
		    revoked_at = GREATEST($3, created_at),
		    revocation_reason = $4,
		    updated_at = GREATEST($3, created_at)
		WHERE user_id = $1::uuid
		  AND purpose = $2
		  AND status = 'active'`,
		userID, purpose, revokedAt, supersededRecoverySecretReason,
	)
	return mapOneTimeSecretWriteError("supersede identity recovery secret", err)
}

func validatePendingPasswordReset(pending PendingPasswordReset) error {
	if err := pending.Secret.Validate(); err != nil {
		return err
	}
	if err := pending.User.Validate(); err != nil {
		return err
	}
	if err := pending.Credential.Validate(); err != nil {
		return err
	}
	if err := pending.Binding.Validate(); err != nil {
		return err
	}
	if pending.Secret.Purpose != OneTimeSecretPurposePasswordReset ||
		pending.Secret.ID != pending.Binding.OneTimeSecretID ||
		pending.Secret.UserID != pending.Binding.UserID ||
		pending.User.ID != pending.Binding.UserID ||
		pending.User.NormalizedEmail != pending.Binding.NormalizedEmail ||
		pending.Credential.ID != pending.Binding.CredentialID ||
		pending.Credential.UserID != pending.Binding.UserID ||
		!pending.Credential.UpdatedAt.Equal(pending.Binding.CredentialUpdatedAt) {
		return invalidField("pending_password_reset", "contains inconsistent state")
	}
	return nil
}

func validatePendingPasswordSetup(pending PendingPasswordSetup) error {
	if err := pending.Secret.Validate(); err != nil {
		return err
	}
	if err := pending.User.Validate(); err != nil {
		return err
	}
	if err := pending.Binding.Validate(); err != nil {
		return err
	}
	if pending.Secret.Purpose != OneTimeSecretPurposePasswordSetup ||
		pending.Secret.ID != pending.Binding.OneTimeSecretID ||
		pending.Secret.UserID != pending.Binding.UserID ||
		pending.User.ID != pending.Binding.UserID ||
		pending.User.NormalizedEmail != pending.Binding.NormalizedEmail {
		return invalidField("pending_password_setup", "contains inconsistent state")
	}
	return nil
}

func validatePendingEmailVerification(pending PendingEmailVerification) error {
	if err := pending.Secret.Validate(); err != nil {
		return err
	}
	if err := pending.User.Validate(); err != nil {
		return err
	}
	if err := pending.Binding.Validate(); err != nil {
		return err
	}
	if pending.Secret.Purpose != OneTimeSecretPurposeEmailVerification ||
		pending.Secret.ID != pending.Binding.OneTimeSecretID ||
		pending.Secret.UserID != pending.Binding.UserID ||
		pending.User.ID != pending.Binding.UserID ||
		pending.User.NormalizedEmail != pending.Binding.NormalizedEmail {
		return invalidField("pending_email_verification", "contains inconsistent state")
	}
	return nil
}

func lockPasswordResetBinding(
	ctx context.Context,
	tx database.Transaction,
	secretID OneTimeSecretID,
) (PasswordResetBinding, error) {
	var binding PasswordResetBinding
	var id, userID, credentialID string
	err := tx.QueryRow(ctx, `
		SELECT
		    one_time_secret_id::text,
		    user_id::text,
		    credential_id::text,
		    credential_updated_at,
		    normalized_email,
		    created_at
		FROM auth.password_resets
		WHERE one_time_secret_id = $1::uuid
		FOR UPDATE`,
		secretID,
	).Scan(
		&id, &userID, &credentialID, &binding.CredentialUpdatedAt,
		&binding.NormalizedEmail, &binding.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return PasswordResetBinding{}, ErrOneTimeSecretNotUsable
	}
	if err != nil {
		return PasswordResetBinding{}, mapSessionReadError(
			"lock identity password reset binding", err,
		)
	}
	binding.OneTimeSecretID = OneTimeSecretID(id)
	binding.UserID = UserID(userID)
	binding.CredentialID = CredentialID(credentialID)
	if err := binding.Validate(); err != nil {
		return PasswordResetBinding{}, fmt.Errorf("decode password reset binding: %w", err)
	}
	return binding, nil
}

func lockPasswordSetupBinding(
	ctx context.Context,
	tx database.Transaction,
	secretID OneTimeSecretID,
) (PasswordSetupBinding, error) {
	var binding PasswordSetupBinding
	var id, userID string
	err := tx.QueryRow(ctx, `
		SELECT one_time_secret_id::text, user_id::text,
		       normalized_email, created_at
		FROM auth.password_setups
		WHERE one_time_secret_id = $1::uuid
		FOR UPDATE`, secretID,
	).Scan(&id, &userID, &binding.NormalizedEmail, &binding.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PasswordSetupBinding{}, ErrOneTimeSecretNotUsable
	}
	if err != nil {
		return PasswordSetupBinding{}, mapSessionReadError("lock identity password setup binding", err)
	}
	binding.OneTimeSecretID = OneTimeSecretID(id)
	binding.UserID = UserID(userID)
	if err := binding.Validate(); err != nil {
		return PasswordSetupBinding{}, fmt.Errorf("decode password setup binding: %w", err)
	}
	return binding, nil
}

func lockEmailVerificationBinding(
	ctx context.Context,
	tx database.Transaction,
	secretID OneTimeSecretID,
) (EmailVerificationBinding, error) {
	var binding EmailVerificationBinding
	var id, userID string
	err := tx.QueryRow(ctx, `
		SELECT
		    one_time_secret_id::text,
		    user_id::text,
		    normalized_email,
		    created_at
		FROM auth.email_verifications
		WHERE one_time_secret_id = $1::uuid
		FOR UPDATE`,
		secretID,
	).Scan(&id, &userID, &binding.NormalizedEmail, &binding.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return EmailVerificationBinding{}, ErrOneTimeSecretNotUsable
	}
	if err != nil {
		return EmailVerificationBinding{}, mapSessionReadError(
			"lock identity email verification binding", err,
		)
	}
	binding.OneTimeSecretID = OneTimeSecretID(id)
	binding.UserID = UserID(userID)
	if err := binding.Validate(); err != nil {
		return EmailVerificationBinding{}, fmt.Errorf(
			"decode email verification binding: %w", err,
		)
	}
	return binding, nil
}

func lockRecoveryUser(
	ctx context.Context,
	tx database.Transaction,
	userID UserID,
) (User, error) {
	user, err := scanUser(tx.QueryRow(ctx, `
		SELECT
		    id::text, email, normalized_email, status, status_changed_at,
		    email_verified_at, created_at, updated_at
		FROM auth.users
		WHERE id = $1::uuid
		FOR UPDATE`,
		userID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrOneTimeSecretNotUsable
	}
	if err != nil {
		return User{}, mapSessionReadError("lock identity recovery user", err)
	}
	return user, nil
}

func lockRecoveryCredential(
	ctx context.Context,
	tx database.Transaction,
	credentialID CredentialID,
) (Credential, error) {
	credential, err := scanCredential(tx.QueryRow(ctx, `
		SELECT `+credentialProjection+`
		FROM auth.credentials
		WHERE id = $1::uuid
		FOR UPDATE`,
		credentialID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Credential{}, ErrOneTimeSecretNotUsable
	}
	if err != nil {
		return Credential{}, mapSessionReadError(
			"lock identity recovery credential", err,
		)
	}
	return credential, nil
}

func mapRecoveryWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) {
		return fmt.Errorf("%s: %w", operation, err)
	}
	if pgError.Code == "23505" {
		switch pgError.ConstraintName {
		case "password_resets_pkey", "password_setups_pkey", "email_verifications_pkey",
			"uq_one_time_secrets_active_user_purpose":
			return fmt.Errorf("%s: %w", operation, ErrOneTimeSecretAlreadyExists)
		}
	}
	if pgError.Code == "23503" {
		return fmt.Errorf("%s: %w", operation, ErrOneTimeSecretNotUsable)
	}
	return sanitizedPostgreSQLError(operation, pgError)
}
