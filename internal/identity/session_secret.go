package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
)

const sessionSecretSize = 32

var (
	ErrSessionSecretGeneratorUnavailable = errors.New(
		"identity session secret generator is unavailable",
	)
	ErrSessionSecretGenerationFailed = errors.New(
		"identity session secret generation failed",
	)
)

type SessionSecret struct {
	value [sessionSecretSize]byte
}

type CSRFSecret struct {
	value [sessionSecretSize]byte
}

type SessionSecretGenerator struct {
	random io.Reader
}

func NewSessionSecretGenerator() *SessionSecretGenerator {
	return &SessionSecretGenerator{random: rand.Reader}
}

func NewSessionSecret(encoded string) (SessionSecret, error) {
	value, err := decodeSessionSecret("session_secret", encoded)
	if err != nil {
		return SessionSecret{}, err
	}
	return SessionSecret{value: value}, nil
}

func NewCSRFSecret(encoded string) (CSRFSecret, error) {
	value, err := decodeSessionSecret("csrf_secret", encoded)
	if err != nil {
		return CSRFSecret{}, err
	}
	return CSRFSecret{value: value}, nil
}

func (generator *SessionSecretGenerator) Generate() (
	SessionSecret,
	CSRFSecret,
	error,
) {
	if generator == nil || generator.random == nil {
		return SessionSecret{}, CSRFSecret{}, ErrSessionSecretGeneratorUnavailable
	}

	var sessionValue [sessionSecretSize]byte
	defer clear(sessionValue[:])
	if _, err := io.ReadFull(generator.random, sessionValue[:]); err != nil {
		return SessionSecret{}, CSRFSecret{}, fmt.Errorf(
			"%w: generate session secret",
			ErrSessionSecretGenerationFailed,
		)
	}
	var csrfValue [sessionSecretSize]byte
	defer clear(csrfValue[:])
	if _, err := io.ReadFull(generator.random, csrfValue[:]); err != nil {
		return SessionSecret{}, CSRFSecret{}, fmt.Errorf(
			"%w: generate CSRF secret",
			ErrSessionSecretGenerationFailed,
		)
	}
	if sessionValue == csrfValue {
		return SessionSecret{}, CSRFSecret{}, fmt.Errorf(
			"%w: generated secrets were not distinct",
			ErrSessionSecretGenerationFailed,
		)
	}
	return SessionSecret{value: sessionValue}, CSRFSecret{value: csrfValue}, nil
}

func (secret SessionSecret) Encoded() string {
	return base64.RawURLEncoding.EncodeToString(secret.value[:])
}

func (secret CSRFSecret) Encoded() string {
	return base64.RawURLEncoding.EncodeToString(secret.value[:])
}

func (secret SessionSecret) Digest() (SecretDigest, error) {
	if secret.empty() {
		return SecretDigest{}, invalidField("session_secret", "is required")
	}
	digest := sha256.Sum256(secret.value[:])
	return NewSecretDigest(digest[:])
}

func (secret CSRFSecret) Digest() (SecretDigest, error) {
	if secret.empty() {
		return SecretDigest{}, invalidField("csrf_secret", "is required")
	}
	digest := sha256.Sum256(secret.value[:])
	return NewSecretDigest(digest[:])
}

func (secret CSRFSecret) MatchesDigest(expected SecretDigest) bool {
	if secret.empty() || expected.empty() {
		return false
	}
	actual := sha256.Sum256(secret.value[:])
	return subtle.ConstantTimeCompare(actual[:], expected.value[:]) == 1
}

func (secret SessionSecret) empty() bool {
	return secret.value == [sessionSecretSize]byte{}
}

func (secret CSRFSecret) empty() bool {
	return secret.value == [sessionSecretSize]byte{}
}

func (SessionSecret) String() string {
	return redactedValue
}

func (SessionSecret) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, redactedValue)
}

func (SessionSecret) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf(
		"%w: session_secret",
		ErrSensitiveValueSerialization,
	)
}

func (CSRFSecret) String() string {
	return redactedValue
}

func (CSRFSecret) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, redactedValue)
}

func (CSRFSecret) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf(
		"%w: csrf_secret",
		ErrSensitiveValueSerialization,
	)
}

func decodeSessionSecret(
	field string,
	encoded string,
) ([sessionSecretSize]byte, error) {
	var value [sessionSecretSize]byte
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(decoded) != sessionSecretSize ||
		base64.RawURLEncoding.EncodeToString(decoded) != encoded {
		clear(decoded)
		return value, invalidField(
			field,
			"must be a canonical 256-bit base64url value",
		)
	}
	copy(value[:], decoded)
	clear(decoded)
	if value == [sessionSecretSize]byte{} {
		return [sessionSecretSize]byte{}, invalidField(field, "must not be zero")
	}
	return value, nil
}
