package identity

import (
	"errors"
	"strings"
	"testing"
)

func TestPasswordPolicyLengthUnicodeAndBlocklist(t *testing.T) {
	policy := NewPasswordPolicy()
	tests := []struct {
		name     string
		password string
		want     error
	}{
		{name: "strong phrase", password: "lighthouse-river-orchid-72"},
		{name: "unicode length", password: strings.Repeat("界", 15)},
		{name: "supports 64", password: strings.Repeat("x", 64)},
		{name: "too short", password: "short password", want: ErrNewPasswordTooShort},
		{name: "too long", password: strings.Repeat("x", 1025), want: ErrNewPasswordTooLong},
		{name: "common exact", password: "passwordpassword", want: ErrCompromisedPassword},
		{name: "common case and space", password: "  PASSWORDPASSWORD  ", want: ErrCompromisedPassword},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := policy.Validate([]byte(test.password))
			if !errors.Is(err, test.want) {
				t.Errorf("Validate() error = %v, want %v", err, test.want)
			}
		})
	}
	if err := policy.Validate([]byte{0xff, 0xfe}); !errors.Is(err, ErrInvalidModel) {
		t.Errorf("invalid UTF-8 error = %v", err)
	}
}
