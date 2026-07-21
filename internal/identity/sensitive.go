package identity

import (
	"fmt"
	"io"
)

const secretDigestSize = 32

const redactedValue = "[REDACTED]"

type PasswordHash struct {
	encoded string
}

func NewPasswordHash(encoded string) (PasswordHash, error) {
	if encoded == "" {
		return PasswordHash{}, invalidField("password_hash", "is required")
	}
	if len(encoded) > 1024 {
		return PasswordHash{}, invalidField("password_hash", "is too long")
	}
	return PasswordHash{encoded: encoded}, nil
}

func (hash PasswordHash) Encoded() string {
	return hash.encoded
}

func (hash PasswordHash) empty() bool {
	return hash.encoded == ""
}

func (PasswordHash) String() string {
	return redactedValue
}

func (PasswordHash) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, redactedValue)
}

func (PasswordHash) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf(
		"%w: password_hash",
		ErrSensitiveValueSerialization,
	)
}

type SecretDigest struct {
	value [secretDigestSize]byte
}

func NewSecretDigest(value []byte) (SecretDigest, error) {
	if len(value) != secretDigestSize {
		return SecretDigest{}, invalidField(
			"secret_digest",
			"must contain exactly 32 bytes",
		)
	}

	digest := SecretDigest{}
	copy(digest.value[:], value)
	if digest.empty() {
		return SecretDigest{}, invalidField("secret_digest", "must not be zero")
	}
	return digest, nil
}

func (digest SecretDigest) Bytes() []byte {
	value := make([]byte, secretDigestSize)
	copy(value, digest.value[:])
	return value
}

func (digest SecretDigest) empty() bool {
	return digest.value == [secretDigestSize]byte{}
}

func (SecretDigest) String() string {
	return redactedValue
}

func (SecretDigest) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, redactedValue)
}

func (SecretDigest) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf(
		"%w: secret_digest",
		ErrSensitiveValueSerialization,
	)
}
