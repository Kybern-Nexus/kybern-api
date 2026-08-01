// Package notification defines delivery ports and transport-safe notification
// messages. Provider adapters belong to Platform; business modules provide only
// validated template data and explicitly protected one-time actions.
package notification

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	oneTimeSecretSize     = 32
	maximumParameters     = 24
	maximumParameterValue = 1_000
	redactedValue         = "[REDACTED]"
)

var (
	ErrInvalidMessage       = errors.New("invalid notification message")
	ErrDeliveryUnavailable  = errors.New("notification delivery is unavailable")
	ErrSensitiveValue       = errors.New("notification sensitive value cannot be serialized")
	namespacedKeyExpression = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[._-][a-z0-9]+)+$`)
	parameterKeyExpression  = regexp.MustCompile(`^[a-z][a-z0-9]*(?:_[a-z0-9]+)*$`)
)

// Sender is the Platform-owned outbound notification port. Ready must not
// retain message data. Send implementations must not log or persist raw action
// secrets outside the configured provider handoff.
type Sender interface {
	Ready(context.Context) error
	Send(context.Context, Message) error
}

type Message struct {
	CorrelationID  string
	IdempotencyKey string
	Template       string
	Recipient      string
	Parameters     map[string]string
	Action         *OneTimeAction
}

type OneTimeAction struct {
	Kind      string
	Secret    OneTimeSecret
	ExpiresAt time.Time
}

// OneTimeSecret prevents accidental formatting and JSON serialization while
// still allowing a provider adapter to request the canonical value explicitly.
type OneTimeSecret struct {
	value [oneTimeSecretSize]byte
}

func NewOneTimeSecret(encoded string) (OneTimeSecret, error) {
	var value [oneTimeSecretSize]byte
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(decoded) != oneTimeSecretSize ||
		base64.RawURLEncoding.EncodeToString(decoded) != encoded {
		clear(decoded)
		return OneTimeSecret{}, fmt.Errorf(
			"%w: action secret must be a canonical 256-bit base64url value",
			ErrInvalidMessage,
		)
	}
	copy(value[:], decoded)
	clear(decoded)
	if value == [oneTimeSecretSize]byte{} {
		return OneTimeSecret{}, fmt.Errorf("%w: action secret must not be zero", ErrInvalidMessage)
	}
	return OneTimeSecret{value: value}, nil
}

func (secret OneTimeSecret) Encoded() string {
	return base64.RawURLEncoding.EncodeToString(secret.value[:])
}

// Fingerprint returns a non-secret correlation value suitable for tests and
// provider diagnostics. It is not a replacement for a provider message ID.
func (secret OneTimeSecret) Fingerprint() string {
	digest := sha256.Sum256(secret.value[:])
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

func (OneTimeSecret) String() string { return redactedValue }

func (OneTimeSecret) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, redactedValue)
}

func (OneTimeSecret) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("%w: action secret", ErrSensitiveValue)
}

func (message Message) Validate() error {
	for _, value := range []struct {
		field string
		value string
	}{
		{field: "correlation ID", value: message.CorrelationID},
		{field: "idempotency key", value: message.IdempotencyKey},
	} {
		if parsed, err := uuid.Parse(value.value); err != nil ||
			parsed.String() != value.value {
			return invalid(value.field + " must be a canonical UUID")
		}
	}
	if !namespacedKeyExpression.MatchString(message.Template) {
		return invalid("template must be a namespaced key")
	}
	recipient := strings.TrimSpace(message.Recipient)
	address, err := mail.ParseAddress(recipient)
	if err != nil || address.Address != recipient || recipient != message.Recipient {
		return invalid("recipient must be a bare valid email address")
	}
	if len(message.Parameters) > maximumParameters {
		return invalid("too many template parameters")
	}
	for key, value := range message.Parameters {
		if !parameterKeyExpression.MatchString(key) {
			return invalid("template parameter key is invalid")
		}
		if strings.TrimSpace(value) == "" || value != strings.TrimSpace(value) ||
			len(value) > maximumParameterValue {
			return invalid("template parameter value is invalid")
		}
	}
	if message.Action == nil {
		return nil
	}
	if !namespacedKeyExpression.MatchString(message.Action.Kind) {
		return invalid("action kind must be a namespaced key")
	}
	if message.Action.Secret.value == [oneTimeSecretSize]byte{} {
		return invalid("action secret is required")
	}
	if message.Action.ExpiresAt.IsZero() {
		return invalid("action expiry is required")
	}
	return nil
}

func invalid(reason string) error {
	return fmt.Errorf("%w: %s", ErrInvalidMessage, reason)
}
