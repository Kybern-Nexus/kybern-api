package v1import

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

// Block financial extraction after its source transaction has established a
// snapshot, then commit an enrollment-only source change before releasing it.
// Separate source transactions would combine two points in time and reject the
// signed enrollment snapshot; one shared snapshot must retain both old views.
func testFinancialReconciliationSharedSnapshotCLI(t *testing.T, binary string, args, env []string, studentID string, source *database.Pool, sourceFingerprint, targetFingerprint func() string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	beforeSource, beforeTarget := sourceFingerprint(), targetFingerprint()
	var originalLock bool
	if err := source.QueryRow(ctx, `SELECT is_manually_locked::boolean FROM public.students WHERE id::text=$1`, studentID).Scan(&originalLock); err != nil {
		t.Fatal("read source concurrency fixture", err)
	}
	command := exec.CommandContext(ctx, binary, args...)
	command.Env = env
	var out, diagnostics bytes.Buffer
	command.Stdout, command.Stderr = &out, &diagnostics
	started := false
	err := source.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `LOCK TABLE public.student_billing IN ACCESS EXCLUSIVE MODE`); err != nil {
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
			if err := source.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE '%student_billing%' AND pid<>pg_backend_pid())`).Scan(&blocked); err != nil {
				return err
			}
			if blocked {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		}
		_, err := tx.Exec(ctx, `UPDATE public.students SET is_manually_locked=NOT is_manually_locked::boolean WHERE id::text=$1`, studentID)
		return err
	})
	if err != nil {
		cancel()
		if started {
			_ = command.Wait()
		}
		t.Fatal("coordinate concurrent source change", err)
	}
	commandErr := command.Wait()
	var committedLock bool
	readErr := source.QueryRow(t.Context(), `SELECT is_manually_locked::boolean FROM public.students WHERE id::text=$1`, studentID).Scan(&committedLock)
	// A subsequent command starts after the change, so its newly established
	// snapshot must reject the now-stale signed enrollment evidence.
	driftCommand := exec.CommandContext(ctx, binary, args...)
	driftCommand.Env = env
	var driftOut, driftDiagnostics bytes.Buffer
	driftCommand.Stdout, driftCommand.Stderr = &driftOut, &driftDiagnostics
	driftErr := driftCommand.Run()
	if _, restoreErr := source.Exec(t.Context(), `UPDATE public.students SET is_manually_locked=$2::boolean WHERE id::text=$1`, studentID, originalLock); restoreErr != nil {
		t.Fatal("restore source concurrency fixture", restoreErr)
	}
	var report FinancialTargetReconciliationReport
	if readErr != nil || committedLock == originalLock || commandErr != nil || json.Unmarshal(out.Bytes(), &report) != nil || !report.FinancialSourceVerified || !report.EnrollmentSourceVerified || !report.SourceSnapshotVerified || !report.TargetCompared || report.TargetWritten || report.FinanciallyReconciled || beforeSource != sourceFingerprint() || beforeTarget != targetFingerprint() {
		t.Fatalf("financial/enrollment extraction did not share one read-only snapshot: err=%v read=%v output=%s diagnostics=%s", commandErr, readErr, out.String(), diagnostics.String())
	}
	var driftReport FinancialTargetReconciliationReport
	if driftErr == nil || json.Unmarshal(driftOut.Bytes(), &driftReport) != nil || !driftReport.FinancialSourceVerified || driftReport.EnrollmentSourceVerified || driftReport.SourceSnapshotVerified || driftReport.TargetCompared || driftReport.TargetWritten {
		t.Fatalf("new snapshot did not reject previously committed source drift: err=%v output=%s diagnostics=%s", driftErr, driftOut.String(), driftDiagnostics.String())
	}
}
