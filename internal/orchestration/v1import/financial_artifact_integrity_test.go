package v1import

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFinancialArtifactFileIntegrity(t *testing.T) {
	data := []byte("private original financial evidence")
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	for _, name := range []string{"valid", "tampered", "missing", "symlink", "permissions", "empty", "oversized", "aggregate-limit", "cancelled", "invalid-name"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, digest)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			limit, filename := maxFinancialArtifactBytes, digest
			switch name {
			case "tampered":
				if err := os.WriteFile(path, []byte("altered evidence"), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Rename(path, path+".original"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(digest+".original", path); err != nil {
					t.Fatal(err)
				}
			case "permissions":
				if err := os.Chmod(path, 0644); err != nil {
					t.Fatal(err)
				}
			case "empty":
				if err := os.Truncate(path, 0); err != nil {
					t.Fatal(err)
				}
			case "oversized":
				if err := os.Truncate(path, maxFinancialArtifactBytes+1); err != nil {
					t.Fatal(err)
				}
			case "aggregate-limit":
				limit = int64(len(data) - 1)
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "invalid-name":
				filename = "../" + digest
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			n, err := verifyFinancialArtifact(ctx, root, filename, limit)
			if name == "valid" {
				if err != nil || n != int64(len(data)) {
					t.Fatalf("valid original bytes rejected: %d %v", n, err)
				}
			} else if !errors.Is(err, ErrFinancialArtifacts) || n != 0 || strings.Contains(err.Error(), digest) || strings.Contains(err.Error(), dir) {
				t.Fatal("unsafe original artifact was not rejected with a fixed error", n, err)
			}
		})
	}
}

func TestFinancialArtifactReviewRequiresVersionFour(t *testing.T) {
	for _, v := range []VerifiedFinancialEvidenceReview{{}, {verified: true, config: FinancialEvidenceReview{Config: Config{Version: 3}}}, {verified: true, config: FinancialEvidenceReview{Config: Config{Version: 4}}, evidence: FinancialEvidenceDocument{Version: 4}}} {
		r, err := VerifyFinancialArtifacts(t.Context(), v, "invalid-source", "invalid-target", "private-path")
		if !errors.Is(err, ErrConfig) || r.ArtifactIntegrityVerified || r.TargetWritten {
			t.Fatal("unsigned or older-scope evidence claimed original bytes", r, err)
		}
	}
}
