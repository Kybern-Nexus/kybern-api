package identity

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

const PermissionImportLegacyPrincipals = "identity.legacy_import.apply"

var ErrLegacyImportConflict = errors.New("legacy identity import conflicts with stored state")
var ErrLegacyImportUnavailable = errors.New("legacy identity import unavailable")

// LegacyPrincipal is initial historical state, never an instruction to replace
// a current password, email, account status or verification state on replay.
type LegacyPrincipal struct {
	User       User
	Credential *Credential
}

func (principal LegacyPrincipal) validate() error {
	u := principal.User
	if u.Validate() != nil || (u.Status != UserStatusPending && u.Status != UserStatusActive) || (u.Status == UserStatusActive) != (u.EmailVerifiedAt != nil) {
		return ErrLegacyImportConflict
	}
	if c := principal.Credential; c != nil {
		if c.Validate() != nil || c.UserID != u.ID || c.Status != CredentialStatusActive || c.PasswordAlgorithm != PasswordAlgorithmBcrypt || c.LastVerifiedAt != nil || c.RevokedAt != nil || c.CreatedAt.Before(u.CreatedAt) || ValidateLegacyBcryptHash(c.PasswordHash) != nil {
			return ErrLegacyImportConflict
		}
	}
	return nil
}

func (principal LegacyPrincipal) fingerprint() [32]byte {
	u := principal.User
	var credential any
	if c := principal.Credential; c != nil {
		credential = []any{c.ID, c.UserID, c.Kind, c.PasswordAlgorithm, c.PasswordHash.Encoded(), c.Status, c.MustChangeAtNextLogin, c.CreatedAt.UTC(), c.UpdatedAt.UTC()}
	}
	var verified any
	if u.EmailVerifiedAt != nil {
		verified = u.EmailVerifiedAt.UTC()
	}
	raw, _ := json.Marshal([]any{u.ID, u.Email, u.NormalizedEmail, u.Status, u.StatusChangedAt.UTC(), verified, u.CreatedAt.UTC(), u.UpdatedAt.UTC(), credential})
	return sha256.Sum256(append([]byte("kybern/identity/legacy-import/v1\x00"), raw...))
}

// CheckLegacyPrincipal is write-free. A receipt proves the original imported
// state, so live password upgrades, recovery, email changes and suspension are
// preserved rather than compared to (or overwritten by) obsolete V1 state.
// Missing original records or an altered original intent remain conflicts.
func CheckLegacyPrincipal(ctx context.Context, tx database.Transaction, principal LegacyPrincipal) (bool, error) {
	if tx == nil {
		return false, ErrLegacyImportUnavailable
	}
	if err := principal.validate(); err != nil {
		return false, err
	}
	var digest []byte
	var credentialID *string
	err := tx.QueryRow(ctx, `SELECT initial_digest,initial_credential_id::text FROM auth.legacy_import_receipts WHERE user_id=$1::uuid`, principal.User.ID).Scan(&digest, &credentialID)
	users := NewUserRepository(tx)
	credentials := NewCredentialRepository(tx)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := users.FindByID(ctx, principal.User.ID); !errors.Is(err, ErrUserNotFound) {
			if err != nil {
				return false, ErrLegacyImportUnavailable
			}
			return false, ErrLegacyImportConflict
		}
		if _, err := users.FindByEmail(ctx, principal.User.Email); !errors.Is(err, ErrUserNotFound) {
			if err != nil {
				return false, ErrLegacyImportUnavailable
			}
			return false, ErrLegacyImportConflict
		}
		if principal.Credential != nil {
			if _, err := credentials.FindByID(ctx, principal.Credential.ID); !errors.Is(err, ErrCredentialNotFound) {
				if err != nil {
					return false, ErrLegacyImportUnavailable
				}
				return false, ErrLegacyImportConflict
			}
		}
		return false, nil
	}
	if err != nil {
		return false, ErrLegacyImportUnavailable
	}
	expected := principal.fingerprint()
	if subtle.ConstantTimeCompare(digest, expected[:]) != 1 || (credentialID == nil) != (principal.Credential == nil) {
		return false, ErrLegacyImportConflict
	}
	user, err := users.FindByID(ctx, principal.User.ID)
	if errors.Is(err, ErrUserNotFound) {
		return false, ErrLegacyImportConflict
	}
	if err != nil {
		return false, ErrLegacyImportUnavailable
	}
	if !user.CreatedAt.Equal(principal.User.CreatedAt.Truncate(time.Microsecond)) {
		return false, ErrLegacyImportConflict
	}
	if credentialID != nil {
		if *credentialID != string(principal.Credential.ID) {
			return false, ErrLegacyImportConflict
		}
		stored, err := credentials.FindByID(ctx, principal.Credential.ID)
		if errors.Is(err, ErrCredentialNotFound) {
			return false, ErrLegacyImportConflict
		}
		if err != nil {
			return false, ErrLegacyImportUnavailable
		}
		if stored.UserID != user.ID || !stored.CreatedAt.Equal(principal.Credential.CreatedAt.Truncate(time.Microsecond)) {
			return false, ErrLegacyImportConflict
		}
	}
	return true, nil
}

// ImportLegacyPrincipal is called inside the transaction that also commits the
// coordinator's legacy mappings and checkpoint. It emits no live onboarding
// events, sends no messages and grants no roles.
func ImportLegacyPrincipal(ctx context.Context, tx database.Transaction, principal LegacyPrincipal) (bool, error) {
	replayed, err := CheckLegacyPrincipal(ctx, tx, principal)
	if err != nil || replayed {
		return replayed, err
	}
	if _, err := NewUserRepository(tx).Create(ctx, principal.User); err != nil {
		return false, legacyImportWriteError(err)
	}
	var credentialID any
	if c := principal.Credential; c != nil {
		if _, err := NewCredentialRepository(tx).Create(ctx, *c); err != nil {
			return false, legacyImportWriteError(err)
		}
		credentialID = string(c.ID)
	}
	digest := principal.fingerprint()
	if _, err := tx.Exec(ctx, `INSERT INTO auth.legacy_import_receipts(user_id,initial_digest,initial_credential_id) VALUES($1::uuid,$2,$3::uuid)`, principal.User.ID, digest[:], credentialID); err != nil {
		return false, ErrLegacyImportUnavailable
	}
	return false, nil
}

func legacyImportWriteError(err error) error {
	if errors.Is(err, ErrUserAlreadyExists) || errors.Is(err, ErrEmailAlreadyExists) || errors.Is(err, ErrCredentialAlreadyExists) {
		return ErrLegacyImportConflict
	}
	return ErrLegacyImportUnavailable
}
