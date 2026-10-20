package v1import

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

func testFinancialArtifactIntegrityCLI(t *testing.T, binary string, env, paths []string, fingerprint func() string, source, target *database.Pool, studentID string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bundlePath := dir
	originals := []string{"restricted-provider-export", "restricted-provider-fee-record", "restricted-waitlist-provider-export"}
	var total int64
	var first string
	for _, data := range originals {
		hash := sha256.Sum256([]byte(data))
		name := hex.EncodeToString(hash[:])
		if first == "" {
			first = name
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		total += int64(len(data))
	}
	filesFingerprint := func() string {
		t.Helper()
		hash := sha256.New()
		err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			io.WriteString(hash, entry.Name()+info.Mode().String())
			if info.Mode().IsRegular() {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				hash.Write(data)
			} else if info.Mode()&os.ModeSymlink != 0 {
				link, err := os.Readlink(path)
				if err != nil {
					return err
				}
				io.WriteString(hash, link)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return hex.EncodeToString(hash.Sum(nil))
	}
	run := func(success bool) {
		t.Helper()
		before, filesBefore := fingerprint(), filesFingerprint()
		command := exec.CommandContext(t.Context(), binary, "verify-financial-artifacts", paths[2], paths[3], paths[4], bundlePath)
		command.Env = env
		var out, diagnostics bytes.Buffer
		command.Stdout, command.Stderr = &out, &diagnostics
		err := command.Run()
		if (err == nil) != success || before != fingerprint() || filesBefore != filesFingerprint() {
			t.Fatalf("artifact CLI result or no-write check failed: expected=%t err=%v out=%s diagnostic=%s", success, err, out.String(), diagnostics.String())
		}
		var report FinancialArtifactIntegrityReport
		if json.Unmarshal(out.Bytes(), &report) != nil || report.ArtifactIntegrityVerified != success || report.ExternalAuthenticityVerified || report.TargetCompared || report.TargetWritten || report.FinanciallyReconciled || report.FullMigrationComplete {
			t.Fatal("invalid original artifact report", out.String())
		}
		if !success && report.PaymentEvidenceValidated && !strings.Contains(diagnostics.String(), ErrFinancialArtifacts.Error()) {
			t.Fatal("artifact failure lost its fixed diagnostic", diagnostics.String())
		}
		if success && (report.Status != "financial_artifact_bytes_verified_read_only" || report.ArtifactsExpected != 3 || report.ArtifactsVerified != 3 || report.ArtifactBytesVerified != total || report.SourceEvidenceBindings != 2 || report.FeeEvidenceBindings != 2) {
			t.Fatal("shared payment/fee artifact was not verified exactly once", out.String())
		}
		for _, private := range append(originals, dir, bundlePath, first, "private-payment-ref", "export-row/17", "waitlist-fee-row/9") {
			if strings.Contains(out.String()+diagnostics.String(), private) {
				t.Fatal("original artifact details leaked")
			}
		}
	}
	run(true)
	run(true)
	file := filepath.Join(dir, first)
	if err := os.Rename(file, file+".original"); err != nil {
		t.Fatal(err)
	}
	run(false) // missing content-addressed file
	if err := os.Symlink(first+".original", file); err != nil {
		t.Fatal(err)
	}
	run(false)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file+".original", file); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("tampered original"), 0600); err != nil {
		t.Fatal(err)
	}
	run(false)
	if err := os.WriteFile(file, []byte(originals[0]), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	run(false)
	if err := os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	run(false)
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bundlePath = filepath.Join(t.TempDir(), "bundle-link")
	if err := os.Symlink(dir, bundlePath); err != nil {
		t.Fatal(err)
	}
	run(false)
	bundlePath = dir
	if _, err := target.Exec(t.Context(), `DELETE FROM auth.role_permissions rp USING auth.roles r,auth.permissions p WHERE rp.role_id=r.id AND rp.permission_id=p.id AND r.role_key='migration.reviewer' AND p.permission_key='billing.payment.record'`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := target.Exec(t.Context(), `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='billing.payment.record' ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	run(true)
	var originalPaid int64
	if err := source.QueryRow(t.Context(), `SELECT total_paid::bigint FROM public.student_billing WHERE student_id::text=$1`, studentID).Scan(&originalPaid); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Exec(t.Context(), `UPDATE public.student_billing SET total_paid=total_paid::bigint+1 WHERE student_id::text=$1`, studentID); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := source.Exec(t.Context(), `UPDATE public.student_billing SET total_paid=$2::bigint WHERE student_id::text=$1`, studentID, originalPaid); err != nil {
		t.Fatal(err)
	}
	run(true)
	t.Log("compiled original-artifact CLI: byte integrity, shared payment/fee originals, replay, missing/tampered files, private modes, file/directory symlinks, current authority, source drift, privacy and no-write checks passed")
}
