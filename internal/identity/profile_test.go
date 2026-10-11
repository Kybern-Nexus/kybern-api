package identity

import (
	"strings"
	"testing"
)

func TestAccountProfileNames(t *testing.T) {
	valid := ReplaceAccountProfileInput{FirstName: "  Ifeoluwa ", LastName: "Oluwashola", DisplayName: " Ife "}
	n, err := normalizeProfile(valid)
	if err != nil || n.FirstName != "Ifeoluwa" || n.DisplayName != "Ife" {
		t.Fatalf("normalize: %+v %v", n, err)
	}
	for _, change := range []func(*ReplaceAccountProfileInput){func(p *ReplaceAccountProfileInput) { p.FirstName = " " }, func(p *ReplaceAccountProfileInput) { p.LastName = strings.Repeat("a", 101) }, func(p *ReplaceAccountProfileInput) { p.DisplayName = "a\nb" }, func(p *ReplaceAccountProfileInput) { p.ExpectedVersion = -1 }} {
		p := valid
		change(&p)
		if _, err := normalizeProfile(p); err == nil {
			t.Fatal("accepted invalid profile")
		}
	}
	valid.FirstName = "李"
	valid.LastName = "O’Connor"
	valid.DisplayName = "李 O’Connor"
	if _, err := normalizeProfile(valid); err != nil {
		t.Fatalf("unicode names: %v", err)
	}
}
