package v1import

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/jackc/pgx/v5"
)

var ErrIdentityReview = errors.New("identity principal review contains unresolved blockers")
var ErrIdentityReviewLimit = errors.New("identity review exceeds the supported source row limit")

type sourceAccount struct {
	ref                      SourcePrincipalRef
	email, encodedHash, role *string
	firstLogin               *bool
	createdAt                *time.Time
}

// Prevent accidental diagnostic formatting from leaking source credentials or
// personal data. Only the explicit internal checksum encoder accesses values.
func (sourceAccount) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, "[REDACTED SOURCE ACCOUNT]")
}

type IdentityInspection struct {
	Snapshot
	Users                  int64 `json:"users"`
	Students               int64 `json:"students"`
	InvalidEmails          int64 `json:"invalid_emails"`
	DuplicateEmailRows     int64 `json:"duplicate_email_rows"`
	SupportedBcrypt        int64 `json:"supported_bcrypt"`
	UnsupportedCredentials int64 `json:"unsupported_credentials"`
}

// InspectIdentity reads only the six explicitly selected identity fields from
// users/students. No tokens, pending emails, profiles or sessions are queried.
func InspectIdentity(ctx context.Context, sourceURL string) (IdentityInspection, error) {
	connection, tx, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return IdentityInspection{}, err
	}
	defer connection.Close(context.Background())
	defer tx.Rollback(context.Background())
	_, result, err := readIdentityAccounts(ctx, tx)
	result.Database = name
	return result, err
}

func readIdentityAccounts(ctx context.Context, tx pgx.Tx) (map[SourcePrincipalRef]sourceAccount, IdentityInspection, error) {
	pinned := sourceManifest()
	result := IdentityInspection{Snapshot: Snapshot{Scope: IdentityScope, SourceCommit: pinned.Commit, MigrationTree: pinned.MigrationTree}}
	rows, err := tx.Query(ctx, `SELECT source_table,source_id,email,password_hash,is_first_login,created_at,role FROM (
		SELECT 'students'::text AS source_table,id::text AS source_id,email,password_hash,is_first_login,created_at,role FROM public.students
		UNION ALL
		SELECT 'users'::text,id::text,email,password_hash,is_first_login,created_at,role FROM public.users
		) accounts ORDER BY source_table COLLATE "C",source_id COLLATE "C" LIMIT $1`, MaxIdentitySourceRows+1)
	if err != nil {
		return nil, result, ErrSource
	}
	defer rows.Close()
	accounts := make(map[SourcePrincipalRef]sourceAccount)
	emails := map[string]bool{}
	digest := sha256.New()
	_, _ = digest.Write([]byte("kybern-v1/identity-principals-snapshot/v1\n"))
	encoder := json.NewEncoder(digest)
	for rows.Next() {
		var account sourceAccount
		if err := rows.Scan(&account.ref.Table, &account.ref.ID, &account.email, &account.encodedHash, &account.firstLogin, &account.createdAt, &account.role); err != nil {
			return nil, result, ErrSource
		}
		result.Rows++
		if result.Rows > MaxIdentitySourceRows {
			return nil, result, ErrIdentityReviewLimit
		}
		if account.createdAt != nil {
			at := account.createdAt.UTC()
			account.createdAt = &at
		}
		if !account.ref.valid() {
			return nil, result, ErrSource
		}
		if _, exists := accounts[account.ref]; exists {
			return nil, result, ErrSource
		}
		// Tuple format and order are versioned. Values flow into SHA-256 only,
		// never into the public inspection/report encoder.
		if err := encoder.Encode([]any{account.ref.Table, account.ref.ID, account.email, account.encodedHash, account.firstLogin, account.createdAt, account.role}); err != nil {
			return nil, result, ErrSource
		}
		accounts[account.ref] = account
		if account.ref.Table == "users" {
			result.Users++
		} else {
			result.Students++
		}
		email, err := identity.NormalizeEmail(stringValue(account.email))
		if err != nil {
			result.InvalidEmails++
		} else {
			if emails[email] {
				result.DuplicateEmailRows++
			}
			emails[email] = true
		}
		if validAccountHash(account) {
			result.SupportedBcrypt++
		} else {
			result.UnsupportedCredentials++
		}
	}
	if rows.Err() != nil {
		return nil, result, ErrSource
	}
	result.SHA256 = hex.EncodeToString(digest.Sum(nil))
	return accounts, result, nil
}

func validAccountHash(account sourceAccount) bool {
	hash, err := identity.NewPasswordHash(stringValue(account.encodedHash))
	return err == nil && identity.ValidateLegacyBcryptHash(hash) == nil
}
