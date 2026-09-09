package identity

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestLegacyBcryptStructureAndResourceBounds(t *testing.T) {
	encoded, err := bcrypt.GenerateFromPassword([]byte("synthetic-test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	valid := string(encoded)
	for _, prefix := range []string{"$2a$", "$2b$", "$2y$"} {
		hash, _ := NewPasswordHash(prefix + valid[4:])
		if ValidateLegacyBcryptHash(hash) != nil {
			t.Fatal("supported bcrypt rejected")
		}
	}
	for _, invalid := range []string{
		valid + "x", valid[:59], "$2x$" + valid[4:], "$2a$31$" + valid[7:], "$2a$03$" + valid[7:],
		"$2a$+4$" + valid[7:], valid[:7] + "!" + valid[8:], valid[:28] + "/" + valid[29:], valid[:59] + "/",
		"$argon2id$v=19$m=999999999,t=999,p=999$bad$bad", strings.Repeat("a", 60),
	} {
		hash, _ := NewPasswordHash(invalid)
		if ValidateLegacyBcryptHash(hash) == nil {
			t.Fatal("invalid bcrypt accepted")
		}
	}
}
