package workforce

import (
	"context"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

// LegacyRelationshipExists rejects adoption of both current and historical
// staff records. The first roster format supports one relationship per user.
func LegacyRelationshipExists(ctx context.Context, tx database.Transaction, userID UserID, memberID MemberID) (bool, error) {
	if tx == nil {
		return false, ErrUnavailable
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workforce.members WHERE identity_user_id=$1::uuid OR id=$2::uuid)`, userID, memberID).Scan(&exists); err != nil {
		return false, ErrUnavailable
	}
	return exists, nil
}
