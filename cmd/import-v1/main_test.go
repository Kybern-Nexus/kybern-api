package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportCLIRejectsInvalidInvocation(t *testing.T) {
	for _, args := range [][]string{nil, {"apply"}, {"apply", "a", "b", "extra"}, {"all"}, {"unexpected-secret"}, {"validate-financial-tuition"}, {"validate-financial-tuition", "missing", "missing"}, {"validate-financial-tuition", "a", "b", "extra"}} {
		var out, diagnostics bytes.Buffer
		if code := run(context.Background(), args, func(string) string { return "" }, &out, &diagnostics); code != 2 {
			t.Fatalf("code=%d", code)
		}
		if strings.Contains(diagnostics.String(), "unexpected-secret") {
			t.Fatal("echoed raw argument")
		}
	}
}

func TestImportCLIHelpAndBoundedFiles(t *testing.T) {
	var out, diagnostics bytes.Buffer
	if code := run(t.Context(), []string{"--help"}, func(string) string { return "" }, &out, &diagnostics); code != 0 || !strings.Contains(out.String(), "rehearsal only") {
		t.Fatalf("code=%d output=%s", code, out.String())
	}
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte("12345"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readBounded(path, 4); err == nil {
		t.Fatal("oversized file accepted")
	}
}
