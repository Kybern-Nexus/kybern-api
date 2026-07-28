package identity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestOneTimeSecretTokenRoundTripAndRedaction(t *testing.T) {
	generator := &OneTimeSecretGenerator{random: bytes.NewReader(bytes.Repeat([]byte{7}, 32))}
	token, err := generator.Generate()
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	encoded := token.Encoded()
	parsed, err := NewOneTimeSecretToken(encoded)
	if err != nil {
		t.Fatalf("NewOneTimeSecretToken() error = %v", err)
	}
	digest, err := token.Digest()
	if err != nil {
		t.Fatalf("Digest() error = %v", err)
	}
	parsedDigest, err := parsed.Digest()
	if err != nil || !bytes.Equal(digest.Bytes(), parsedDigest.Bytes()) {
		t.Errorf("parsed digest mismatch: %v", err)
	}
	if fmt.Sprint(token) != redactedValue || fmt.Sprintf("%+v", token) != redactedValue {
		t.Errorf("token formatting was not redacted")
	}
	if _, err := json.Marshal(token); !errors.Is(err, ErrSensitiveValueSerialization) {
		t.Errorf("MarshalJSON() error = %v", err)
	}
	if strings.Contains(fmt.Sprint(token), encoded) {
		t.Error("formatted token exposed its encoded value")
	}
}

func TestOneTimeSecretTokenRejectsMalformedAndGenerationFailures(t *testing.T) {
	for _, value := range []string{"", "not-base64", strings.Repeat("A", 43)} {
		if _, err := NewOneTimeSecretToken(value); !errors.Is(err, ErrInvalidModel) {
			t.Errorf("NewOneTimeSecretToken(%q) error = %v", value, err)
		}
	}
	if _, err := (*OneTimeSecretGenerator)(nil).Generate(); !errors.Is(err, ErrOneTimeSecretGeneratorUnavailable) {
		t.Errorf("nil Generate() error = %v", err)
	}
	failing := &OneTimeSecretGenerator{random: bytes.NewReader(nil)}
	if _, err := failing.Generate(); !errors.Is(err, ErrOneTimeSecretGenerationFailed) {
		t.Errorf("failing Generate() error = %v", err)
	}
}
