package identity

import (
	"encoding/base64"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// ValidateLegacyBcryptHash validates the complete encoded form without running
// a password KDF. Import review must not spend attacker-selected CPU per row.
// The cost bound is the same bound used by live Identity authentication.
func ValidateLegacyBcryptHash(hash PasswordHash) error {
	encoded := hash.Encoded()
	if len(encoded) != 60 || !(strings.HasPrefix(encoded, "$2a$") || strings.HasPrefix(encoded, "$2b$") || strings.HasPrefix(encoded, "$2y$")) || encoded[6] != '$' {
		return ErrInvalidPasswordHash
	}
	if encoded[4] < '0' || encoded[4] > '9' || encoded[5] < '0' || encoded[5] > '9' {
		return ErrInvalidPasswordHash
	}
	cost, err := bcrypt.Cost([]byte(encoded))
	if err != nil || cost > maximumAcceptedBcryptCost {
		return ErrInvalidPasswordHash
	}
	codec := base64.NewEncoding("./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789").WithPadding(base64.NoPadding).Strict()
	salt, saltErr := codec.DecodeString(encoded[7:29])
	checksum, checksumErr := codec.DecodeString(encoded[29:])
	if saltErr != nil || checksumErr != nil || len(salt) != 16 || len(checksum) != 23 {
		return ErrInvalidPasswordHash
	}
	return nil
}
