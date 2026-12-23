package v1import

import (
	"context"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/google/uuid"
)

type IdentityReviewReport struct {
	RunID                  string           `json:"run_id"`
	Scope                  string           `json:"scope"`
	Status                 string           `json:"status"`
	FullMigrationComplete  bool             `json:"full_migration_complete"`
	Imported               int64            `json:"imported"`
	Replayed               int64            `json:"replayed"`
	Resumed                int64            `json:"resumed"`
	Processed              int64            `json:"processed"`
	CommittedBatches       int64            `json:"committed_batches"`
	Extracted              int64            `json:"extracted"`
	Principals             int64            `json:"principals"`
	Aliases                int64            `json:"aliases"`
	BcryptSelected         int64            `json:"bcrypt_selected"`
	PasswordSetupRequired  int64            `json:"password_setup_required"`
	MustChangePassword     int64            `json:"must_change_password"`
	FirstLoginFallbacks    int64            `json:"first_login_fallbacks"`
	CredentialsExcluded    int64            `json:"credentials_excluded"`
	AddressControlReviewed int64            `json:"address_control_reviewed"`
	VerificationRequired   int64            `json:"verification_required"`
	TimestampFallbacks     int64            `json:"timestamp_fallbacks"`
	Reasons                map[string]int64 `json:"reasons"`
}

// ValidateIdentity performs a read-only review preflight, NOT an import. A
// successful review creates no credentials, roles, mappings, events or tokens.
func ValidateIdentity(ctx context.Context, verified VerifiedIdentityReview, sourceURL, targetURL string) (IdentityReviewReport, error) {
	report := IdentityReviewReport{Scope: IdentityScope, Status: "blocked", Reasons: map[string]int64{}}
	config := verified.config
	if !verified.verified || config.validateReview(time.Now()) != nil {
		return report, ErrConfig
	}
	report.RunID = config.RunID
	connection, source, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return report, err
	}
	defer connection.Close(context.Background())
	defer source.Rollback(context.Background())
	if name != config.SourceDatabase {
		return report, ErrSource
	}
	accounts, snapshot, err := readIdentityAccounts(ctx, source)
	report.Extracted = snapshot.Rows
	if err != nil {
		return report, err
	}
	if !snapshot.matchesPin(config) || snapshot.Rows != config.SourceRows || snapshot.SHA256 != config.SourceSHA256 {
		return report, ErrSource
	}
	// Retain only the bounded prepared principals and their selected hashes.
	// The GC, not this function, controls string erasure.
	principals := preparePrincipals(config, accounts, &report)
	clear(accounts)
	if len(report.Reasons) > 0 {
		return report, ErrIdentityReview
	}
	if targetURL == "" {
		return report, ErrTarget
	}
	target, err := database.Open(ctx, targetURL)
	if err != nil {
		return report, ErrUnavailable
	}
	defer target.Close()
	err = target.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY`); err != nil {
			return ErrUnavailable
		}
		// Version 1 retains its read-only onboarding gate; version 2 requires
		// explicit import authority even for preflight. Neither grants roles.
		if err := checkTargetPermission(ctx, tx, config.Config, identityReviewPermission(config)); err != nil {
			return err
		}
		repository := identity.NewUserRepository(tx)
		for _, principal := range principals {
			if config.Version == 2 {
				replayed, err := identity.CheckLegacyPrincipal(ctx, tx, principal.model)
				if err != nil {
					return identityImportError(err)
				}
				if err := checkIdentityMappings(ctx, tx, config, principal, replayed, false); err != nil {
					return err
				}
				continue
			}
			user := principal.model.User
			_, err := repository.FindByEmail(ctx, user.Email)
			if err == nil {
				report.Reasons["target_email_exists"]++
				continue
			}
			if !errors.Is(err, identity.ErrUserNotFound) {
				return ErrUnavailable
			}
			_, err = repository.FindByID(ctx, user.ID)
			if err == nil {
				report.Reasons["target_id_exists"]++
			} else if !errors.Is(err, identity.ErrUserNotFound) {
				return ErrUnavailable
			}
		}
		return checkTargetPermission(ctx, tx, config.Config, identityReviewPermission(config))
	})
	if err != nil {
		return report, safeError(ctx, err)
	}
	if len(report.Reasons) > 0 {
		return report, ErrIdentityReview
	}
	report.Status = "review_validated"
	return report, nil
}

func previewPrincipals(config IdentityReviewConfig, accounts map[SourcePrincipalRef]sourceAccount, report *IdentityReviewReport) []identity.User {
	prepared := preparePrincipals(config, accounts, report)
	users := make([]identity.User, 0, len(prepared))
	for _, p := range prepared {
		users = append(users, p.model.User)
	}
	return users
}

type preparedPrincipal struct {
	model  identity.LegacyPrincipal
	review PrincipalReview
}

func preparePrincipals(config IdentityReviewConfig, accounts map[SourcePrincipalRef]sourceAccount, report *IdentityReviewReport) []preparedPrincipal {
	users := make([]preparedPrincipal, 0, len(config.Principals))
	seenEmails := map[string]bool{}
	for _, reviewed := range config.Principals {
		canonical, exists := accounts[reviewed.Canonical]
		if !exists {
			report.Reasons["missing_source"]++
			continue
		}
		normalized, err := identity.NormalizeEmail(stringValue(canonical.email))
		if err != nil {
			report.Reasons["invalid_email"]++
			continue
		}
		if seenEmails[normalized] {
			report.Reasons["unreviewed_email_collision"]++
		}
		seenEmails[normalized] = true
		created := config.CutoverAt
		hasTimestamp := false
		valid := true
		for _, ref := range reviewed.Sources {
			account, exists := accounts[ref]
			if !exists {
				report.Reasons["missing_source"]++
				valid = false
				continue
			}
			email, err := identity.NormalizeEmail(stringValue(account.email))
			if err != nil || email != normalized {
				report.Reasons["merge_email_mismatch"]++
				valid = false
			}
			if account.createdAt != nil {
				if account.createdAt.IsZero() || account.createdAt.After(config.CutoverAt) {
					report.Reasons["invalid_timestamp"]++
					valid = false
					continue
				}
				if !hasTimestamp || account.createdAt.Before(created) {
					created = *account.createdAt
				}
				hasTimestamp = true
			}
		}
		if !valid {
			continue
		}
		if !hasTimestamp {
			report.TimestampFallbacks++
		}
		id := uuid.NewSHA1(uuid.MustParse(config.Namespace), []byte("kybern-v1/identity/principal/v1\x00"+canonical.ref.Table+"\x00"+canonical.ref.ID))
		user, err := identity.NewUser(identity.UserID(id.String()), stringValue(canonical.email), created)
		if err != nil {
			report.Reasons["invalid_user"]++
			continue
		}
		if proof := reviewed.AddressControl; proof != nil {
			if proof.VerifiedAt.Before(created) {
				report.Reasons["invalid_address_control_time"]++
				continue
			}
			user.Status = identity.UserStatusActive
			user.EmailVerifiedAt = &proof.VerifiedAt
			user.StatusChangedAt = proof.VerifiedAt
			user.UpdatedAt = proof.VerifiedAt
			report.AddressControlReviewed++
		} else {
			report.VerificationRequired++
		}
		var credential *identity.Credential
		if reviewed.RequirePasswordSetup {
			report.PasswordSetupRequired++
			report.CredentialsExcluded += int64(len(reviewed.Sources))
		} else {
			selected := accounts[*reviewed.CredentialSource]
			if !validAccountHash(selected) {
				report.Reasons["unsupported_selected_credential"]++
				continue
			}
			mustChange := selected.firstLogin == nil || *selected.firstLogin
			if selected.firstLogin == nil {
				report.FirstLoginFallbacks++
			}
			credentialAt := created
			if selected.createdAt != nil {
				credentialAt = *selected.createdAt
			} else {
				report.TimestampFallbacks++
			}
			value, err := identity.NewPasswordCredential(identity.NewPasswordCredentialParams{ID: identity.CredentialID(uuid.NewSHA1(id, []byte("legacy-password/v1")).String()), UserID: user.ID, Algorithm: identity.PasswordAlgorithmBcrypt, EncodedHash: stringValue(selected.encodedHash), MustChangeAtNextLogin: mustChange, CreatedAt: credentialAt})
			if err != nil {
				report.Reasons["invalid_credential"]++
				continue
			}
			credential = &value
			report.BcryptSelected++
			report.CredentialsExcluded += int64(len(reviewed.Sources) - 1)
			if mustChange {
				report.MustChangePassword++
			}
		}
		if user.Validate() != nil {
			report.Reasons["invalid_user"]++
			continue
		}
		report.Principals++
		report.Aliases += int64(len(reviewed.Sources) - 1)
		users = append(users, preparedPrincipal{model: identity.LegacyPrincipal{User: user, Credential: credential}, review: reviewed})
	}
	return users
}
