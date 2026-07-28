package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
)

const oneTimeSecretTokenSize = 32

var (
	ErrOneTimeSecretGeneratorUnavailable = errors.New(
		"identity one-time secret generator is unavailable",
	)
	ErrOneTimeSecretGenerationFailed = errors.New(
		"identity one-time secret generation failed",
	)
)

type OneTimeSecretToken struct {
	value [oneTimeSecretTokenSize]byte
}

type OneTimeSecretGenerator struct {
	random io.Reader
}

func NewOneTimeSecretGenerator() *OneTimeSecretGenerator {
	return &OneTimeSecretGenerator{random: rand.Reader}
}

func NewOneTimeSecretToken(encoded string) (OneTimeSecretToken, error) {
	var value [oneTimeSecretTokenSize]byte
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(decoded) != oneTimeSecretTokenSize ||
		base64.RawURLEncoding.EncodeToString(decoded) != encoded {
		clear(decoded)
		return OneTimeSecretToken{}, invalidField(
			"one_time_secret",
			"must be a canonical 256-bit base64url value",
		)
	}
	copy(value[:], decoded)
	clear(decoded)
	if value == [oneTimeSecretTokenSize]byte{} {
		return OneTimeSecretToken{}, invalidField(
			"one_time_secret",
			"must not be zero",
		)
	}
	return OneTimeSecretToken{value: value}, nil
}

func (generator *OneTimeSecretGenerator) Generate() (OneTimeSecretToken, error) {
	if generator == nil || generator.random == nil {
		return OneTimeSecretToken{}, ErrOneTimeSecretGeneratorUnavailable
	}
	var value [oneTimeSecretTokenSize]byte
	if _, err := io.ReadFull(generator.random, value[:]); err != nil {
		clear(value[:])
		return OneTimeSecretToken{}, fmt.Errorf(
			"%w: generate token",
			ErrOneTimeSecretGenerationFailed,
		)
	}
	if value == [oneTimeSecretTokenSize]byte{} {
		return OneTimeSecretToken{}, fmt.Errorf(
			"%w: generated zero token",
			ErrOneTimeSecretGenerationFailed,
		)
	}
	return OneTimeSecretToken{value: value}, nil
}

func (token OneTimeSecretToken) Encoded() string {
	return base64.RawURLEncoding.EncodeToString(token.value[:])
}

func (token OneTimeSecretToken) Digest() (SecretDigest, error) {
	if token.value == [oneTimeSecretTokenSize]byte{} {
		return SecretDigest{}, invalidField("one_time_secret", "is required")
	}
	digest := sha256.Sum256(token.value[:])
	return NewSecretDigest(digest[:])
}

func (OneTimeSecretToken) String() string { return redactedValue }

func (OneTimeSecretToken) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, redactedValue)
}

func (OneTimeSecretToken) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf(
		"%w: one_time_secret",
		ErrSensitiveValueSerialization,
	)
}
