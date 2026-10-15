package identity

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	applicantSessionTTL    = 24 * time.Hour
	applicantAccessLinkTTL = 24 * time.Hour
)

var (
	ErrApplicantAccessUnavailable = errors.New("identity applicant access is unavailable")
	ErrInvalidApplicantSession    = errors.New("identity applicant session is invalid or expired")
)

type CreatedApplicantSession struct {
	ID        string
	UserID    UserID
	Secret    string
	CSRF      string
	CreatedAt time.Time
	ExpiresAt time.Time
}

type ApplicantSessionPrincipal struct {
	SessionID string
	UserID    UserID
}

type ApplicantAccessDelivery struct {
	UserID    UserID
	Email     string
	ExpiresAt time.Time
	Token     OneTimeSecretToken
}

type ApplicantAccessService struct {
	db       SessionDatabase
	users    *UserRepository
	recovery *RecoveryService
	now      func() time.Time
}

func NewPostgreSQLApplicantAccessService(db SessionDatabase, recovery *RecoveryService) (*ApplicantAccessService, error) {
	if db == nil || recovery == nil {
		return nil, ErrApplicantAccessUnavailable
	}
	return &ApplicantAccessService{db: db, users: NewUserRepository(db), recovery: recovery, now: func() time.Time { return time.Now().UTC() }}, nil
}

// RequestVerification creates or reuses the pending Identity subject. A first
// visit uses the normal email-verification primitive; an already-verified
// subject receives a purpose-specific, single-use applicant-access link.
func (service *ApplicantAccessService) RequestVerification(ctx context.Context, email string) (*ApplicantAccessDelivery, error) {
	if service == nil || service.db == nil || service.users == nil || service.recovery == nil || service.now == nil {
		return nil, ErrApplicantAccessUnavailable
	}
	user, err := service.users.FindByEmail(ctx, email)
	if errors.Is(err, ErrUserNotFound) {
		now := service.now().UTC()
		candidate, modelErr := NewUser(UserID(uuid.NewString()), email, now)
		if modelErr != nil {
			return nil, modelErr
		}
		user, err = service.users.Create(ctx, candidate)
		if errors.Is(err, ErrEmailAlreadyExists) {
			user, err = service.users.FindByEmail(ctx, email)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%w: prepare applicant identity", ErrApplicantAccessUnavailable)
	}
	if user.Status == UserStatusSuspended || user.Status == UserStatusDeactivated {
		return nil, nil
	}
	if user.EmailVerifiedAt == nil {
		delivery, requestErr := service.recovery.RequestEmailVerification(ctx, user.Email)
		if delivery == nil || requestErr != nil {
			return nil, requestErr
		}
		return &ApplicantAccessDelivery{UserID: delivery.UserID, Email: delivery.Email, ExpiresAt: delivery.ExpiresAt, Token: delivery.Token}, nil
	}
	if user.Status != UserStatusActive {
		return nil, nil
	}
	return service.issueReturningAccess(ctx, user)
}

func (service *ApplicantAccessService) Confirm(ctx context.Context, token string) (CreatedApplicantSession, error) {
	if service == nil || service.db == nil || service.recovery == nil || service.now == nil {
		return CreatedApplicantSession{}, ErrApplicantAccessUnavailable
	}
	user, returning, err := service.consumeReturningAccess(ctx, token)
	if err != nil {
		return CreatedApplicantSession{}, err
	}
	if !returning {
		user, err = service.recovery.VerifyEmail(ctx, token)
		if err != nil {
			return CreatedApplicantSession{}, err
		}
	}
	if user.Status != UserStatusActive || user.EmailVerifiedAt == nil {
		return CreatedApplicantSession{}, ErrInvalidApplicantSession
	}
	secret, err := newApplicantSecret()
	if err != nil {
		return CreatedApplicantSession{}, ErrApplicantAccessUnavailable
	}
	csrf, err := newApplicantSecret()
	if err != nil {
		return CreatedApplicantSession{}, ErrApplicantAccessUnavailable
	}
	now := service.now().UTC()
	expires := now.Add(applicantSessionTTL)
	id := uuid.NewString()
	_, err = service.db.Exec(ctx, `
		INSERT INTO auth.applicant_sessions (
		    id, user_id, secret_digest, csrf_digest, expires_at, created_at
		) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6)`,
		id, user.ID, applicantDigest(secret), applicantDigest(csrf), expires, now)
	if err != nil {
		return CreatedApplicantSession{}, fmt.Errorf("%w: persist applicant session", ErrApplicantAccessUnavailable)
	}
	return CreatedApplicantSession{ID: id, UserID: user.ID, Secret: secret, CSRF: csrf, CreatedAt: now, ExpiresAt: expires}, nil
}

func (service *ApplicantAccessService) issueReturningAccess(ctx context.Context, user User) (*ApplicantAccessDelivery, error) {
	token, err := NewOneTimeSecretGenerator().Generate()
	if err != nil {
		return nil, ErrApplicantAccessUnavailable
	}
	digest, err := token.Digest()
	if err != nil {
		return nil, ErrApplicantAccessUnavailable
	}
	digestBytes := digest.Bytes()
	defer clear(digestBytes)
	now := service.now().UTC()
	expires := now.Add(applicantAccessLinkTTL)
	err = service.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, updateErr := tx.Exec(ctx, `
			UPDATE auth.applicant_access_tokens
			SET revoked_at = $2
			WHERE user_id = $1::uuid AND consumed_at IS NULL
			  AND revoked_at IS NULL AND expires_at > $2`, user.ID, now); updateErr != nil {
			return updateErr
		}
		_, insertErr := tx.Exec(ctx, `
			INSERT INTO auth.applicant_access_tokens (
			    id, user_id, secret_digest, expires_at, created_at
			) VALUES ($1::uuid, $2::uuid, $3, $4, $5)`,
			uuid.NewString(), user.ID, digestBytes, expires, now)
		return insertErr
	})
	if err != nil {
		return nil, fmt.Errorf("%w: issue returning applicant access", ErrApplicantAccessUnavailable)
	}
	return &ApplicantAccessDelivery{UserID: user.ID, Email: user.Email, ExpiresAt: expires, Token: token}, nil
}

func (service *ApplicantAccessService) consumeReturningAccess(ctx context.Context, encoded string) (User, bool, error) {
	token, err := NewOneTimeSecretToken(encoded)
	if err != nil {
		return User{}, false, nil
	}
	digest, err := token.Digest()
	if err != nil {
		return User{}, false, nil
	}
	digestBytes := digest.Bytes()
	defer clear(digestBytes)
	now := service.now().UTC()
	var userID UserID
	err = service.db.QueryRow(ctx, `
		UPDATE auth.applicant_access_tokens
		SET consumed_at = $2
		WHERE secret_digest = $1 AND consumed_at IS NULL
		  AND revoked_at IS NULL AND created_at <= $2 AND expires_at > $2
		RETURNING user_id::text`, digestBytes, now).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, false, nil
	}
	if err != nil {
		return User{}, false, ErrApplicantAccessUnavailable
	}
	user, err := service.users.FindByID(ctx, userID)
	if err != nil {
		return User{}, true, ErrInvalidApplicantSession
	}
	return user, true, nil
}

func (service *ApplicantAccessService) Verify(ctx context.Context, secret, csrf string, mutation bool) (ApplicantSessionPrincipal, error) {
	if service == nil || service.db == nil || service.now == nil || !validApplicantSecret(secret) || (mutation && !validApplicantSecret(csrf)) {
		return ApplicantSessionPrincipal{}, ErrInvalidApplicantSession
	}
	var sessionID, userID, status string
	var expectedCSRF []byte
	var verifiedAt *time.Time
	err := service.db.QueryRow(ctx, `
		SELECT session.id::text, session.user_id::text, session.csrf_digest,
		       users.status, users.email_verified_at
		FROM auth.applicant_sessions session
		JOIN auth.users users ON users.id = session.user_id
		WHERE session.secret_digest = $1
		  AND session.revoked_at IS NULL AND session.expires_at > $2`, applicantDigest(secret), service.now().UTC()).Scan(&sessionID, &userID, &expectedCSRF, &status, &verifiedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ApplicantSessionPrincipal{}, ErrInvalidApplicantSession
	}
	if err != nil {
		return ApplicantSessionPrincipal{}, ErrApplicantAccessUnavailable
	}
	if UserStatus(status) != UserStatusActive || verifiedAt == nil {
		return ApplicantSessionPrincipal{}, ErrInvalidApplicantSession
	}
	if mutation && subtle.ConstantTimeCompare(expectedCSRF, applicantDigest(csrf)) != 1 && !hmac.Equal([]byte(applicantRecoveryCSRF(secret)), []byte(csrf)) {
		return ApplicantSessionPrincipal{}, ErrInvalidApplicantSession
	}
	return ApplicantSessionPrincipal{SessionID: sessionID, UserID: UserID(userID)}, nil
}

func (service *ApplicantAccessService) Revoke(ctx context.Context, secret string) error {
	if service == nil || service.db == nil || service.now == nil || !validApplicantSecret(secret) {
		return ErrInvalidApplicantSession
	}
	result, err := service.db.Exec(ctx, `
		UPDATE auth.applicant_sessions
		SET revoked_at = $2
		WHERE secret_digest = $1 AND revoked_at IS NULL AND expires_at > $2`,
		applicantDigest(secret), service.now().UTC())
	if err != nil {
		return ErrApplicantAccessUnavailable
	}
	if result.RowsAffected() != 1 {
		return ErrInvalidApplicantSession
	}
	return nil
}

func newApplicantSecret() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
func applicantDigest(value string) []byte { digest := sha256.Sum256([]byte(value)); return digest[:] }
func validApplicantSecret(value string) bool {
	if len(value) != 43 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(raw) == 32
}

func applicantRecoveryCSRF(secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("kybern:applicant-csrf-recovery:v1"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func (service *ApplicantAccessService) BrowserCSRF(ctx context.Context, secret string) (string, error) {
	if _, err := service.Verify(ctx, secret, "", false); err != nil {
		return "", err
	}
	return applicantRecoveryCSRF(secret), nil
}
