package identity

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestSessionSecretGeneratorCreatesDistinctOpaqueSecrets(t *testing.T) {
	generator := NewSessionSecretGenerator()
	sessionSecret, csrfSecret, err := generator.Generate()
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if len(sessionSecret.Encoded()) != 43 || len(csrfSecret.Encoded()) != 43 {
		t.Fatalf(
			"encoded lengths = %d/%d, want 43/43",
			len(sessionSecret.Encoded()),
			len(csrfSecret.Encoded()),
		)
	}
	if sessionSecret.Encoded() == csrfSecret.Encoded() {
		t.Fatal("Generate() returned identical session and CSRF secrets")
	}

	parsedSession, err := NewSessionSecret(sessionSecret.Encoded())
	if err != nil {
		t.Fatalf("NewSessionSecret() error = %v", err)
	}
	parsedCSRF, err := NewCSRFSecret(csrfSecret.Encoded())
	if err != nil {
		t.Fatalf("NewCSRFSecret() error = %v", err)
	}
	sessionDigest, err := parsedSession.Digest()
	if err != nil {
		t.Fatalf("SessionSecret.Digest() error = %v", err)
	}
	csrfDigest, err := parsedCSRF.Digest()
	if err != nil {
		t.Fatalf("CSRFSecret.Digest() error = %v", err)
	}
	if sessionDigest == csrfDigest {
		t.Fatal("generated secrets produced identical digests")
	}
	if !parsedCSRF.MatchesDigest(csrfDigest) || parsedCSRF.MatchesDigest(sessionDigest) {
		t.Error("CSRFSecret.MatchesDigest() returned an incorrect result")
	}

	formatted := fmt.Sprintf("%s %v %+v", sessionSecret, csrfSecret, sessionSecret)
	if strings.Contains(formatted, sessionSecret.Encoded()) ||
		!strings.Contains(formatted, redactedValue) {
		t.Errorf("formatted secrets = %q", formatted)
	}
	if _, err := json.Marshal(sessionSecret); !errors.Is(
		err,
		ErrSensitiveValueSerialization,
	) {
		t.Fatalf("json.Marshal(SessionSecret) error = %v", err)
	}
	if _, err := json.Marshal(csrfSecret); !errors.Is(
		err,
		ErrSensitiveValueSerialization,
	) {
		t.Fatalf("json.Marshal(CSRFSecret) error = %v", err)
	}
}

func TestSessionSecretsRejectMalformedValues(t *testing.T) {
	validBytes := bytes.Repeat([]byte{1}, sessionSecretSize)
	valid := base64.RawURLEncoding.EncodeToString(validBytes)
	tests := []struct {
		name  string
		value string
	}{
		{name: "empty", value: ""},
		{name: "short", value: valid[:len(valid)-1]},
		{name: "padded", value: valid + "="},
		{name: "standard base64 alphabet", value: strings.Repeat("/", 43)},
		{
			name:  "zero",
			value: base64.RawURLEncoding.EncodeToString(make([]byte, sessionSecretSize)),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, sessionErr := NewSessionSecret(test.value)
			_, csrfErr := NewCSRFSecret(test.value)
			if !errors.Is(sessionErr, ErrInvalidModel) ||
				!errors.Is(csrfErr, ErrInvalidModel) {
				t.Errorf("errors = %v/%v, want ErrInvalidModel", sessionErr, csrfErr)
			}
		})
	}
}

func TestSessionSecretGeneratorReportsSafeRandomFailures(t *testing.T) {
	failure := errors.New("random source exposed detail")
	tests := []struct {
		name   string
		random io.Reader
	}{
		{name: "session secret", random: sessionFailingReader{err: failure}},
		{
			name: "CSRF secret",
			random: io.MultiReader(
				bytes.NewReader(bytes.Repeat([]byte{1}, sessionSecretSize)),
				sessionFailingReader{err: failure},
			),
		},
		{
			name:   "identical secrets",
			random: bytes.NewReader(bytes.Repeat([]byte{1}, sessionSecretSize*2)),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			generator := &SessionSecretGenerator{random: test.random}
			_, _, err := generator.Generate()
			if !errors.Is(err, ErrSessionSecretGenerationFailed) {
				t.Fatalf("Generate() error = %v", err)
			}
			if strings.Contains(err.Error(), failure.Error()) {
				t.Errorf("Generate() error leaked random-source detail: %v", err)
			}
		})
	}

	var generator *SessionSecretGenerator
	_, _, err := generator.Generate()
	if !errors.Is(err, ErrSessionSecretGeneratorUnavailable) {
		t.Fatalf("nil Generate() error = %v", err)
	}
}

type sessionFailingReader struct {
	err error
}

func (reader sessionFailingReader) Read([]byte) (int, error) {
	return 0, reader.err
}
