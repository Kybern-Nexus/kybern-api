package identity

import (
	"context"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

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
