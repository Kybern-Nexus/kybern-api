package identity

import (
	"context"
	"errors"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

// LockMigrationAuthorization stabilizes authorization during a short operator
// write transaction. The caller must bound lock waits.
func LockMigrationAuthorization(ctx context.Context, tx database.Transaction) error {
	if tx == nil {
		return ErrRepositoryUnavailable
	}
	_, err := tx.Exec(ctx, `LOCK TABLE auth.users,auth.roles,auth.role_permissions,auth.role_assignments,auth.permissions IN SHARE MODE`)
	if err != nil {
		return ErrRepositoryUnavailable
	}
	return nil
}

// InspectLegacySubject exposes only migration provenance and current activation
// eligibility. A receipt is not a role, credential, or proof of authentication.
func InspectLegacySubject(ctx context.Context, tx database.Transaction, id UserID) (imported, activationEligible bool, err error) {
	if tx == nil {
		return false, false, ErrRepositoryUnavailable
	}
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.legacy_import_receipts r JOIN auth.users u ON u.id=r.user_id WHERE u.id=$1::uuid), EXISTS(SELECT 1 FROM auth.users WHERE id=$1::uuid AND status='active' AND email_verified_at IS NOT NULL)`, id).Scan(&imported, &activationEligible)
	if err != nil {
		return false, false, ErrRepositoryUnavailable
	}
	return imported, activationEligible, nil
}

// LockLegacySubject holds account state stable while an importing transaction
// decides whether to activate a staff relationship. It writes no Identity data.
func LockLegacySubject(ctx context.Context, tx database.Transaction, id UserID) (bool, bool, error) {
	if tx == nil {
		return false, false, ErrRepositoryUnavailable
	}
	var locked string
	err := tx.QueryRow(ctx, `SELECT id::text FROM auth.users WHERE id=$1::uuid FOR UPDATE`, id).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, ErrRepositoryUnavailable
	}
	return InspectLegacySubject(ctx, tx, id)
}
