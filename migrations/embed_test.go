package migrations

import (
	"io/fs"
	"strings"
	"testing"
)

func TestEmbeddedMigrationsHaveUpAndDownPairs(t *testing.T) {
	entries, err := fs.ReadDir(Files, ".")
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}

	pairs := make(map[string]map[string]bool)
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case strings.HasSuffix(name, ".up.sql"):
			version := strings.TrimSuffix(name, ".up.sql")
			pair := pairs[version]
			if pair == nil {
				pair = make(map[string]bool)
				pairs[version] = pair
			}
			pair["up"] = true
		case strings.HasSuffix(name, ".down.sql"):
			version := strings.TrimSuffix(name, ".down.sql")
			pair := pairs[version]
			if pair == nil {
				pair = make(map[string]bool)
				pairs[version] = pair
			}
			pair["down"] = true
		}
	}

	if len(pairs) == 0 {
		t.Fatal("embedded migration count = 0, want at least one pair")
	}
	for version, pair := range pairs {
		if !pair["up"] || !pair["down"] {
			t.Errorf("migration %q pair = %v, want up and down", version, pair)
		}
	}
}
