package v1import

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

// Use a real signed approval, completed import and compiled CLI. Block target
// inspection after the journal has been checked, release after approval expiry,
// and require the final result to fail closed despite exact graph matches.
func testFinancialReconciliationExpiryCLI(t *testing.T, binary string, args, env []string, expires time.Time, target *database.Pool, sourceFingerprint, targetFingerprint func() string) {
	t.Helper()
	sourceBefore, targetBefore := sourceFingerprint(), targetFingerprint()
	out, diagnostics, commandErr := runReconciliationAcrossExpiry(t, binary, args, env, expires, target)
	var report FinancialTargetReconciliationReport
	if commandErr == nil || json.Unmarshal(out, &report) != nil || report.Status != "blocked" || !report.ImportRunVerified || !report.SourceSnapshotVerified || report.MatchingPaymentGraphs != 1 || report.MatchingAcademyGraphs != 1 || report.TargetCompared || report.AcademyTargetCompared || report.TargetAmountCoverageValid || report.TargetFeeCoverageValid || report.TargetObligationCoverageValid || report.FinanciallyReconciled || report.TargetWritten || report.FullMigrationComplete || sourceBefore != sourceFingerprint() || targetBefore != targetFingerprint() {
		t.Fatalf("expired approval published a successful target report: err=%v output=%s diagnostics=%s", commandErr, out, diagnostics)
	}
	assertFinancialBlocker(t, report, "report", "report_not_completed", true)
	if len(report.ReconciliationBlockers) != 1 {
		t.Fatal("expired report claimed a complete blocker assessment")
	}
	for _, private := range []string{args[1], "private-payment-ref", "private-student@example.test"} {
		if strings.Contains(string(out)+diagnostics, private) {
			t.Fatal("expired report exposed private data")
		}
	}
}

// Both reconcilers inspect this immutable run's mapping count after checking
// authority and journal provenance. Share only coordination, not assertions.
func runReconciliationAcrossExpiry(t *testing.T, binary string, args, env []string, expires time.Time, target *database.Pool) ([]byte, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, args...)
	command.Env = env
	var out, diagnostics bytes.Buffer
	command.Stdout, command.Stderr = &out, &diagnostics
	started := false
	err := target.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `LOCK TABLE shared.legacy_id_mappings IN ACCESS EXCLUSIVE MODE`); err != nil {
			return err
		}
		if err := command.Start(); err != nil {
			return err
		}
		started = true
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			var blocked bool
			if err := target.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE '%count(*) FROM shared.legacy_id_mappings%' AND pid<>pg_backend_pid())`).Scan(&blocked); err != nil {
				return err
			}
			if blocked {
				break
			}
			if !time.Now().Before(expires) {
				return ErrConfig // The command must reach inspection while valid.
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		}
		timer := time.NewTimer(time.Until(expires.Add(100 * time.Millisecond)))
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	})
	if err != nil {
		cancel()
		if started {
			_ = command.Wait()
		}
		t.Fatal("coordinate approval expiry during target inspection", err)
	}
	commandErr := command.Wait()
	return out.Bytes(), diagnostics.String(), commandErr
}
