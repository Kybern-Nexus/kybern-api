package identity

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

const (
	recommendedArgon2idMemoryKiB   uint32 = 19 * 1024
	recommendedArgon2idIterations  uint32 = 2
	recommendedArgon2idParallelism uint8  = 1
	recommendedArgon2idSaltLength  uint32 = 16
	recommendedArgon2idKeyLength   uint32 = 32

	minimumAcceptedArgon2idMemoryKiB   uint32 = 7 * 1024
	maximumAcceptedArgon2idMemoryKiB   uint32 = 64 * 1024
	maximumAcceptedArgon2idIterations  uint32 = 5
	maximumAcceptedArgon2idParallelism uint8  = 4
	minimumAcceptedArgon2idSaltLength  uint32 = 8
	maximumAcceptedArgon2idSaltLength  uint32 = 64
	minimumAcceptedArgon2idKeyLength   uint32 = 16
	maximumAcceptedArgon2idKeyLength   uint32 = 64
	maximumAcceptedBcryptCost                 = 14
)

var (
	ErrPasswordHasherUnavailable    = errors.New("identity password hasher is unavailable")
	ErrInvalidPasswordHash          = errors.New("invalid identity password hash")
	ErrUnsupportedPasswordAlgorithm = errors.New("unsupported identity password algorithm")
	ErrPasswordHashingFailed        = errors.New("identity password hashing failed")
)

type Argon2idParameters struct {
	MemoryKiB   uint32
	Iterations  uint32
	Parallelism uint8
	SaltLength  uint32
	KeyLength   uint32
}

// RecommendedArgon2idParameters returns Kybern's current password-hashing
// profile. The PHC string stores these values so a later profile can detect
// and upgrade older credentials after successful verification.
func RecommendedArgon2idParameters() Argon2idParameters {
	return Argon2idParameters{
		MemoryKiB:   recommendedArgon2idMemoryKiB,
		Iterations:  recommendedArgon2idIterations,
		Parallelism: recommendedArgon2idParallelism,
		SaltLength:  recommendedArgon2idSaltLength,
		KeyLength:   recommendedArgon2idKeyLength,
	}
}

// Validate rejects generation profiles below the selected security baseline
// or above the process-safety limits also applied during verification.
func (parameters Argon2idParameters) Validate() error {
	switch {
	case parameters.MemoryKiB < recommendedArgon2idMemoryKiB:
		return invalidField("argon2id_memory_kib", "is below the selected minimum")
	case parameters.MemoryKiB > maximumAcceptedArgon2idMemoryKiB:
		return invalidField("argon2id_memory_kib", "exceeds the safe maximum")
	case parameters.Iterations < recommendedArgon2idIterations:
		return invalidField("argon2id_iterations", "is below the selected minimum")
	case parameters.Iterations > maximumAcceptedArgon2idIterations:
		return invalidField("argon2id_iterations", "exceeds the safe maximum")
	case parameters.Parallelism < 1:
		return invalidField("argon2id_parallelism", "must be greater than zero")
	case parameters.Parallelism > maximumAcceptedArgon2idParallelism:
		return invalidField("argon2id_parallelism", "exceeds the safe maximum")
	case parameters.SaltLength < recommendedArgon2idSaltLength:
		return invalidField("argon2id_salt_length", "is below the selected minimum")
	case parameters.SaltLength > maximumAcceptedArgon2idSaltLength:
		return invalidField("argon2id_salt_length", "exceeds the safe maximum")
	case parameters.KeyLength < recommendedArgon2idKeyLength:
		return invalidField("argon2id_key_length", "is below the selected minimum")
	case parameters.KeyLength > maximumAcceptedArgon2idKeyLength:
		return invalidField("argon2id_key_length", "exceeds the safe maximum")
	default:
		return nil
	}
}

type PasswordHasher struct {
	parameters Argon2idParameters
	random     io.Reader
}

// NewPasswordHasher constructs the current production Argon2id profile using
// the operating system's cryptographically secure random source.
func NewPasswordHasher() *PasswordHasher {
	return &PasswordHasher{
		parameters: RecommendedArgon2idParameters(),
		random:     rand.Reader,
	}
}

// NewPasswordHasherWithParameters constructs a versioned, bounded profile.
// It is intended for deliberate future work-factor upgrades.
func NewPasswordHasherWithParameters(
	parameters Argon2idParameters,
) (*PasswordHasher, error) {
	if err := parameters.Validate(); err != nil {
		return nil, err
	}
	return &PasswordHasher{parameters: parameters, random: rand.Reader}, nil
}

// Parameters returns the generation profile used by this hasher.
func (hasher *PasswordHasher) Parameters() Argon2idParameters {
	if hasher == nil {
		return Argon2idParameters{}
	}
	return hasher.parameters
}

// Hash derives a uniquely salted Argon2id password hash in PHC string format.
// It never modifies the caller-owned password bytes.
func (hasher *PasswordHasher) Hash(password []byte) (PasswordHash, error) {
	if hasher == nil || hasher.random == nil {
		return PasswordHash{}, ErrPasswordHasherUnavailable
	}
	if err := hasher.parameters.Validate(); err != nil {
		return PasswordHash{}, err
	}

	salt := make([]byte, hasher.parameters.SaltLength)
	if _, err := io.ReadFull(hasher.random, salt); err != nil {
		return PasswordHash{}, fmt.Errorf(
			"%w: generate Argon2id salt",
			ErrPasswordHashingFailed,
		)
	}
	derived := argon2.IDKey(
		password,
		salt,
		hasher.parameters.Iterations,
		hasher.parameters.MemoryKiB,
		hasher.parameters.Parallelism,
		hasher.parameters.KeyLength,
	)
	defer clear(derived)

	encoded := encodeArgon2id(hasher.parameters, salt, derived)
	hash, err := NewPasswordHash(encoded)
	if err != nil {
		return PasswordHash{}, fmt.Errorf("%w: encode Argon2id result", ErrPasswordHashingFailed)
	}
	return hash, nil
}

type PasswordVerification struct {
	Verified    bool
	NeedsRehash bool
}

// Verify checks an Argon2id or transitional bcrypt credential. A successful
// bcrypt check and an older Argon2id profile both set NeedsRehash so the caller
// can replace the credential atomically with a current Argon2id hash.
func (hasher *PasswordHasher) Verify(
	password []byte,
	algorithm PasswordAlgorithm,
	hash PasswordHash,
) (PasswordVerification, error) {
	if hasher == nil {
		return PasswordVerification{}, ErrPasswordHasherUnavailable
	}
	if hash.empty() {
		return PasswordVerification{}, ErrInvalidPasswordHash
	}

	switch algorithm {
	case PasswordAlgorithmArgon2id:
		return hasher.verifyArgon2id(password, hash)
	case PasswordAlgorithmBcrypt:
		return verifyBcrypt(password, hash)
	default:
		return PasswordVerification{}, ErrUnsupportedPasswordAlgorithm
	}
}

func (hasher *PasswordHasher) verifyArgon2id(
	password []byte,
	hash PasswordHash,
) (PasswordVerification, error) {
	if err := hasher.parameters.Validate(); err != nil {
		return PasswordVerification{}, err
	}
	parameters, salt, expected, err := parseArgon2id(hash.Encoded())
	if err != nil {
		return PasswordVerification{}, err
	}
	actual := argon2.IDKey(
		password,
		salt,
		parameters.Iterations,
		parameters.MemoryKiB,
		parameters.Parallelism,
		parameters.KeyLength,
	)
	defer clear(actual)

	if subtle.ConstantTimeCompare(actual, expected) != 1 {
		return PasswordVerification{}, nil
	}
	return PasswordVerification{
		Verified:    true,
		NeedsRehash: needsArgon2idRehash(parameters, hasher.parameters),
	}, nil
}

func needsArgon2idRehash(
	stored Argon2idParameters,
	current Argon2idParameters,
) bool {
	noStoredParameterIsStronger :=
		stored.MemoryKiB <= current.MemoryKiB &&
			stored.Iterations <= current.Iterations &&
			stored.Parallelism <= current.Parallelism &&
			stored.SaltLength <= current.SaltLength &&
			stored.KeyLength <= current.KeyLength
	if !noStoredParameterIsStronger {
		return false
	}
	return stored != current
}

func verifyBcrypt(
	password []byte,
	hash PasswordHash,
) (PasswordVerification, error) {
	encoded := []byte(hash.Encoded())
	defer clear(encoded)
	cost, err := bcrypt.Cost(encoded)
	if err != nil || cost > maximumAcceptedBcryptCost {
		return PasswordVerification{}, ErrInvalidPasswordHash
	}
	if err := bcrypt.CompareHashAndPassword(encoded, password); err != nil {
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return PasswordVerification{}, nil
		}
		return PasswordVerification{}, ErrInvalidPasswordHash
	}
	return PasswordVerification{Verified: true, NeedsRehash: true}, nil
}

func encodeArgon2id(
	parameters Argon2idParameters,
	salt []byte,
	derived []byte,
) string {
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		parameters.MemoryKiB,
		parameters.Iterations,
		parameters.Parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(derived),
	)
}

func parseArgon2id(
	encoded string,
) (Argon2idParameters, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return Argon2idParameters{}, nil, nil, ErrInvalidPasswordHash
	}
	version, err := parseDecimalParameter(parts[2], "v=", 8)
	if err != nil || version != uint64(argon2.Version) {
		return Argon2idParameters{}, nil, nil, ErrInvalidPasswordHash
	}
	parameterParts := strings.Split(parts[3], ",")
	if len(parameterParts) != 3 {
		return Argon2idParameters{}, nil, nil, ErrInvalidPasswordHash
	}
	memory, memoryErr := parseDecimalParameter(parameterParts[0], "m=", 32)
	iterations, iterationsErr := parseDecimalParameter(parameterParts[1], "t=", 32)
	parallelism, parallelismErr := parseDecimalParameter(parameterParts[2], "p=", 8)
	if memoryErr != nil || iterationsErr != nil || parallelismErr != nil {
		return Argon2idParameters{}, nil, nil, ErrInvalidPasswordHash
	}

	salt, err := decodeCanonicalBase64(parts[4])
	if err != nil {
		return Argon2idParameters{}, nil, nil, ErrInvalidPasswordHash
	}
	derived, err := decodeCanonicalBase64(parts[5])
	if err != nil {
		return Argon2idParameters{}, nil, nil, ErrInvalidPasswordHash
	}
	parameters := Argon2idParameters{
		MemoryKiB:   uint32(memory),
		Iterations:  uint32(iterations),
		Parallelism: uint8(parallelism),
		SaltLength:  uint32(len(salt)),
		KeyLength:   uint32(len(derived)),
	}
	if !safeVerificationParameters(parameters) {
		return Argon2idParameters{}, nil, nil, ErrInvalidPasswordHash
	}
	return parameters, salt, derived, nil
}

func parseDecimalParameter(value string, prefix string, bits int) (uint64, error) {
	if !strings.HasPrefix(value, prefix) || len(value) == len(prefix) {
		return 0, ErrInvalidPasswordHash
	}
	digits := value[len(prefix):]
	if len(digits) > 1 && digits[0] == '0' {
		return 0, ErrInvalidPasswordHash
	}
	for index := range digits {
		if digits[index] < '0' || digits[index] > '9' {
			return 0, ErrInvalidPasswordHash
		}
	}
	parsed, err := strconv.ParseUint(digits, 10, bits)
	if err != nil {
		return 0, ErrInvalidPasswordHash
	}
	return parsed, nil
}

func decodeCanonicalBase64(value string) ([]byte, error) {
	decoded, err := base64.RawStdEncoding.DecodeString(value)
	if err != nil || base64.RawStdEncoding.EncodeToString(decoded) != value {
		return nil, ErrInvalidPasswordHash
	}
	return decoded, nil
}

func safeVerificationParameters(parameters Argon2idParameters) bool {
	return parameters.MemoryKiB >= minimumAcceptedArgon2idMemoryKiB &&
		parameters.MemoryKiB <= maximumAcceptedArgon2idMemoryKiB &&
		parameters.Iterations >= 1 &&
		parameters.Iterations <= maximumAcceptedArgon2idIterations &&
		parameters.Parallelism >= 1 &&
		parameters.Parallelism <= maximumAcceptedArgon2idParallelism &&
		parameters.SaltLength >= minimumAcceptedArgon2idSaltLength &&
		parameters.SaltLength <= maximumAcceptedArgon2idSaltLength &&
		parameters.KeyLength >= minimumAcceptedArgon2idKeyLength &&
		parameters.KeyLength <= maximumAcceptedArgon2idKeyLength
}
