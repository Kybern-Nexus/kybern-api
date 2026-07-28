package identity

import (
	"bytes"
	"errors"
	"unicode/utf8"
)

const (
	minimumNewPasswordRunes = 15
	maximumNewPasswordRunes = 1024
)

var (
	ErrNewPasswordTooShort = errors.New("new password is too short")
	ErrNewPasswordTooLong  = errors.New("new password is too long")
	ErrCompromisedPassword = errors.New("new password appears in the compromised-password blocklist")
)

var commonCompromisedPasswords = [][]byte{
	[]byte("correct horse battery staple"),
	[]byte("iloveyouiloveyou"),
	[]byte("letmeinletmeinletmein"),
	[]byte("passwordpassword"),
	[]byte("qwertyuiopqwerty"),
	[]byte("thisisaverylongpassword"),
}

type PasswordPolicy struct{}

func NewPasswordPolicy() PasswordPolicy { return PasswordPolicy{} }

// Validate applies length and compromised-value rules without composition or
// periodic-rotation requirements. It operates on caller-owned bytes and does
// not retain the password.
func (PasswordPolicy) Validate(password []byte) error {
	if !utf8.Valid(password) {
		return invalidField("new_password", "must contain valid UTF-8")
	}
	length := utf8.RuneCount(password)
	if length < minimumNewPasswordRunes {
		return ErrNewPasswordTooShort
	}
	if length > maximumNewPasswordRunes {
		return ErrNewPasswordTooLong
	}
	candidate := bytes.TrimSpace(password)
	for _, compromised := range commonCompromisedPasswords {
		if bytes.EqualFold(candidate, compromised) {
			return ErrCompromisedPassword
		}
	}
	return nil
}
