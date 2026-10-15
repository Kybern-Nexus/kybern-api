package identity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
)

// recoveryCSRF is domain-separated from the opaque session secret. Knowing this
// token cannot recover the cookie. It remains stable until the session rotates.
func recoveryCSRF(secret SessionSecret) CSRFSecret {
	mac := hmac.New(sha256.New, secret.value[:])
	_, _ = mac.Write([]byte("kybern:browser-csrf-recovery:v1"))
	var value [sessionSecretSize]byte
	copy(value[:], mac.Sum(nil))
	return CSRFSecret{value: value}
}

func matchesRecoveryCSRF(session SessionSecret, supplied CSRFSecret) bool {
	expected := recoveryCSRF(session)
	return subtle.ConstantTimeCompare(expected.value[:], supplied.value[:]) == 1
}

// BrowserCSRF verifies the session without rotating it or granting permissions.
func (service *AuthenticationService) BrowserCSRF(ctx context.Context, raw string) (CSRFSecret, error) {
	if err := service.available(); err != nil {
		return CSRFSecret{}, err
	}
	if _, err := service.verifySession(ctx, raw); err != nil {
		return CSRFSecret{}, err
	}
	secret, err := NewSessionSecret(raw)
	if err != nil {
		return CSRFSecret{}, ErrInvalidSession
	}
	return recoveryCSRF(secret), nil
}
