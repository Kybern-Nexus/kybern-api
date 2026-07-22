package identity

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

func TestPasswordHasherHashesAndVerifiesArgon2id(t *testing.T) {
	hasher := NewPasswordHasher()
	hasher.random = bytes.NewReader([]byte{
		0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15,
		16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31,
	})
	password := []byte("correct horse battery staple 🐎")
	original := bytes.Clone(password)

	first, err := hasher.Hash(password)
	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}
	second, err := hasher.Hash(password)
	if err != nil {
		t.Fatalf("second Hash() error = %v", err)
	}
	if first.Encoded() == second.Encoded() {
		t.Error("two Hash() calls reused a salt")
	}
	if !strings.HasPrefix(
		first.Encoded(),
		"$argon2id$v=19$m=19456,t=2,p=1$",
	) {
		t.Errorf("Hash() format = %q", first)
	}
	if !bytes.Equal(password, original) {
		t.Error("Hash() modified the caller's password bytes")
	}

	verification, err := hasher.Verify(
		password,
		PasswordAlgorithmArgon2id,
		first,
	)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if !verification.Verified || verification.NeedsRehash {
		t.Errorf("Verify() = %+v", verification)
	}

	mismatch, err := hasher.Verify(
		[]byte("wrong password"),
		PasswordAlgorithmArgon2id,
		first,
	)
	if err != nil || mismatch.Verified || mismatch.NeedsRehash {
		t.Errorf("mismatched Verify() = %+v, %v", mismatch, err)
	}
}

func TestPasswordHasherSupportsLongUnicodeArgon2idPasswords(t *testing.T) {
	hasher := NewPasswordHasher()
	password := []byte(strings.Repeat("密碼🔐", 40))
	if len(password) <= 72 {
		t.Fatalf("test password length = %d, want more than 72 bytes", len(password))
	}

	hash, err := hasher.Hash(password)
	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}
	verification, err := hasher.Verify(
		password,
		PasswordAlgorithmArgon2id,
		hash,
	)
	if err != nil || !verification.Verified {
		t.Errorf("Verify() = %+v, %v", verification, err)
	}
}

func TestPasswordHasherMarksOlderArgon2idParametersForRehash(t *testing.T) {
	password := []byte("legacy Argon2id password")
	parameters := Argon2idParameters{
		MemoryKiB:   minimumAcceptedArgon2idMemoryKiB,
		Iterations:  1,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	}
	salt := []byte("0123456789abcdef")
	derived := argon2.IDKey(
		password,
		salt,
		parameters.Iterations,
		parameters.MemoryKiB,
		parameters.Parallelism,
		parameters.KeyLength,
	)
	hash, err := NewPasswordHash(encodeArgon2id(parameters, salt, derived))
	clear(derived)
	if err != nil {
		t.Fatalf("NewPasswordHash() error = %v", err)
	}

	verification, err := NewPasswordHasher().Verify(
		password,
		PasswordAlgorithmArgon2id,
		hash,
	)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if !verification.Verified || !verification.NeedsRehash {
		t.Errorf("Verify() = %+v", verification)
	}
}

func TestPasswordHasherDoesNotDowngradeStrongerArgon2idParameters(t *testing.T) {
	password := []byte("future stronger Argon2id password")
	parameters := RecommendedArgon2idParameters()
	parameters.Iterations++
	salt := []byte("fedcba9876543210")
	derived := argon2.IDKey(
		password,
		salt,
		parameters.Iterations,
		parameters.MemoryKiB,
		parameters.Parallelism,
		parameters.KeyLength,
	)
	hash, err := NewPasswordHash(encodeArgon2id(parameters, salt, derived))
	clear(derived)
	if err != nil {
		t.Fatalf("NewPasswordHash() error = %v", err)
	}

	verification, err := NewPasswordHasher().Verify(
		password,
		PasswordAlgorithmArgon2id,
		hash,
	)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if !verification.Verified || verification.NeedsRehash {
		t.Errorf("Verify() = %+v", verification)
	}
}

func TestPasswordHasherVerifiesTransitionalBcrypt(t *testing.T) {
	password := []byte("legacy password")
	encoded, err := bcrypt.GenerateFromPassword(password, 10)
	if err != nil {
		t.Fatalf("GenerateFromPassword() error = %v", err)
	}

	for _, prefix := range []string{"$2a$", "$2b$", "$2y$"} {
		t.Run(prefix, func(t *testing.T) {
			variant := prefix + string(encoded[4:])
			hash, hashErr := NewPasswordHash(variant)
			if hashErr != nil {
				t.Fatalf("NewPasswordHash() error = %v", hashErr)
			}
			verification, verifyErr := NewPasswordHasher().Verify(
				password,
				PasswordAlgorithmBcrypt,
				hash,
			)
			if verifyErr != nil {
				t.Fatalf("Verify() error = %v", verifyErr)
			}
			if !verification.Verified || !verification.NeedsRehash {
				t.Errorf("Verify() = %+v", verification)
			}
		})
	}

	hash, err := NewPasswordHash(string(encoded))
	if err != nil {
		t.Fatalf("NewPasswordHash() error = %v", err)
	}
	mismatch, err := NewPasswordHasher().Verify(
		[]byte("incorrect"),
		PasswordAlgorithmBcrypt,
		hash,
	)
	if err != nil || mismatch.Verified || mismatch.NeedsRehash {
		t.Errorf("mismatched Verify() = %+v, %v", mismatch, err)
	}
}

func TestPasswordHasherPreservesLegacyBcryptInputSemantics(t *testing.T) {
	legacyEffectivePassword := bytes.Repeat([]byte{'a'}, 72)
	encoded, err := bcrypt.GenerateFromPassword(legacyEffectivePassword, 10)
	if err != nil {
		t.Fatalf("GenerateFromPassword() error = %v", err)
	}
	hash, err := NewPasswordHash(string(encoded))
	clear(encoded)
	if err != nil {
		t.Fatalf("NewPasswordHash() error = %v", err)
	}
	legacySubmittedPassword := append(
		bytes.Clone(legacyEffectivePassword),
		[]byte("legacy suffix")...,
	)

	verification, err := NewPasswordHasher().Verify(
		legacySubmittedPassword,
		PasswordAlgorithmBcrypt,
		hash,
	)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if !verification.Verified || !verification.NeedsRehash {
		t.Errorf("Verify() = %+v", verification)
	}
}

func TestPasswordHasherRejectsUnsafeOrMalformedHashes(t *testing.T) {
	validSalt := "MDEyMzQ1Njc4OWFiY2RlZg"
	validKey := "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY"
	tests := []struct {
		name      string
		algorithm PasswordAlgorithm
		encoded   string
	}{
		{
			name:      "wrong variant",
			algorithm: PasswordAlgorithmArgon2id,
			encoded:   "$argon2i$v=19$m=19456,t=2,p=1$" + validSalt + "$" + validKey,
		},
		{
			name:      "wrong version",
			algorithm: PasswordAlgorithmArgon2id,
			encoded:   "$argon2id$v=16$m=19456,t=2,p=1$" + validSalt + "$" + validKey,
		},
		{
			name:      "excessive memory",
			algorithm: PasswordAlgorithmArgon2id,
			encoded:   "$argon2id$v=19$m=999999,t=2,p=1$" + validSalt + "$" + validKey,
		},
		{
			name:      "excessive iterations",
			algorithm: PasswordAlgorithmArgon2id,
			encoded:   "$argon2id$v=19$m=19456,t=99,p=1$" + validSalt + "$" + validKey,
		},
		{
			name:      "zero parallelism",
			algorithm: PasswordAlgorithmArgon2id,
			encoded:   "$argon2id$v=19$m=19456,t=2,p=0$" + validSalt + "$" + validKey,
		},
		{
			name:      "non-canonical parameter",
			algorithm: PasswordAlgorithmArgon2id,
			encoded:   "$argon2id$v=19$m=019456,t=2,p=1$" + validSalt + "$" + validKey,
		},
		{
			name:      "padded base64",
			algorithm: PasswordAlgorithmArgon2id,
			encoded:   "$argon2id$v=19$m=19456,t=2,p=1$" + validSalt + "==$" + validKey,
		},
		{
			name:      "short salt",
			algorithm: PasswordAlgorithmArgon2id,
			encoded:   "$argon2id$v=19$m=19456,t=2,p=1$YQ$" + validKey,
		},
		{
			name:      "malformed bcrypt",
			algorithm: PasswordAlgorithmBcrypt,
			encoded:   "$2a$10$not-a-complete-bcrypt-hash",
		},
		{
			name:      "excessive bcrypt cost",
			algorithm: PasswordAlgorithmBcrypt,
			encoded:   "$2a$31$012345678901234567890u012345678901234567890123456789012",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			hash, err := NewPasswordHash(test.encoded)
			if err != nil {
				t.Fatalf("NewPasswordHash() error = %v", err)
			}
			_, err = NewPasswordHasher().Verify(
				[]byte("password"),
				test.algorithm,
				hash,
			)
			if !errors.Is(err, ErrInvalidPasswordHash) {
				t.Errorf("Verify() error = %v, want ErrInvalidPasswordHash", err)
			}
			if strings.Contains(err.Error(), test.encoded) {
				t.Error("Verify() error exposed the stored hash")
			}
		})
	}
}

func TestPasswordHasherValidatesConfigurationAndDependencies(t *testing.T) {
	recommended := RecommendedArgon2idParameters()
	if err := recommended.Validate(); err != nil {
		t.Fatalf("recommended parameters error = %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*Argon2idParameters)
		field  string
	}{
		{
			name:   "memory below minimum",
			mutate: func(value *Argon2idParameters) { value.MemoryKiB-- },
			field:  "argon2id_memory_kib",
		},
		{
			name:   "iterations below minimum",
			mutate: func(value *Argon2idParameters) { value.Iterations-- },
			field:  "argon2id_iterations",
		},
		{
			name:   "zero parallelism",
			mutate: func(value *Argon2idParameters) { value.Parallelism = 0 },
			field:  "argon2id_parallelism",
		},
		{
			name:   "short salt",
			mutate: func(value *Argon2idParameters) { value.SaltLength-- },
			field:  "argon2id_salt_length",
		},
		{
			name:   "short key",
			mutate: func(value *Argon2idParameters) { value.KeyLength-- },
			field:  "argon2id_key_length",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			parameters := recommended
			test.mutate(&parameters)
			_, err := NewPasswordHasherWithParameters(parameters)
			if !errors.Is(err, ErrInvalidModel) ||
				!strings.Contains(err.Error(), test.field) {
				t.Errorf("constructor error = %v, want field %s", err, test.field)
			}
		})
	}

	var nilHasher *PasswordHasher
	_, err := nilHasher.Hash([]byte("password"))
	if !errors.Is(err, ErrPasswordHasherUnavailable) {
		t.Errorf("nil Hash() error = %v", err)
	}
	_, err = NewPasswordHasher().Verify(
		[]byte("password"),
		"unknown",
		PasswordHash{encoded: "opaque"},
	)
	if !errors.Is(err, ErrUnsupportedPasswordAlgorithm) {
		t.Errorf("unsupported Verify() error = %v", err)
	}
}

func TestPasswordHasherHandlesRandomFailureWithoutExposingPassword(t *testing.T) {
	password := []byte("never include me in an error")
	hasher := NewPasswordHasher()
	hasher.random = failingReader{err: errors.New("entropy unavailable")}

	_, err := hasher.Hash(password)
	if !errors.Is(err, ErrPasswordHashingFailed) {
		t.Fatalf("Hash() error = %v, want ErrPasswordHashingFailed", err)
	}
	if strings.Contains(err.Error(), string(password)) {
		t.Errorf("Hash() error exposed the password: %q", err)
	}
}

func BenchmarkPasswordHasherHash(b *testing.B) {
	hasher := NewPasswordHasher()
	password := []byte("benchmark-only-password")
	b.ReportAllocs()
	for b.Loop() {
		if _, err := hasher.Hash(password); err != nil {
			b.Fatal(err)
		}
	}
}

type failingReader struct {
	err error
}

func (reader failingReader) Read([]byte) (int, error) {
	return 0, reader.err
}

func ExamplePasswordHasher() {
	hasher := NewPasswordHasher()
	hash, err := hasher.Hash([]byte("example password"))
	if err != nil {
		return
	}
	result, err := hasher.Verify(
		[]byte("example password"),
		PasswordAlgorithmArgon2id,
		hash,
	)
	if err != nil {
		return
	}
	fmt.Println(result.Verified, result.NeedsRehash)
	// Output: true false
}
