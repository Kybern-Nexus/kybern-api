package v1import

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

func testPendingReconciliationExpiryCLI(t *testing.T, binary string, args, env []string, expires time.Time, target *database.Pool, sourceFingerprint, targetFingerprint, silentFingerprint func() string, private []string) {
	t.Helper()
	sourceBefore, targetBefore, silentBefore := sourceFingerprint(), targetFingerprint(), silentFingerprint()
	out, diagnostics, commandErr := runReconciliationAcrossExpiry(t, binary, args, env, expires, target)
	var report PendingApplicationReconciliationReport
	if commandErr == nil || json.Unmarshal(out, &report) != nil || report.Status != "blocked" || !report.ImportRunVerified || !report.ImportCompleted || !report.SourceSnapshotVerified || !report.ApplicationMappingsMatch || report.ApplicationMappingRows != 4 || report.ApplicationsCompared != 2 || report.MatchingApplications != 2 || report.ConflictingApplications != 0 || report.TargetCompared || report.TargetWritten || report.FullMigrationComplete || report.ImportedDecisions != 2 || report.HeldDecisions != 1 || sourceBefore != sourceFingerprint() || targetBefore != targetFingerprint() || silentBefore != silentFingerprint() {
		t.Fatalf("expired pending review published success or changed data: err=%v output=%s diagnostics=%s", commandErr, out, diagnostics)
	}
	for _, value := range append(private, args[1], "pending-test-reference", "held-paid-reference") {
		if strings.Contains(string(out)+diagnostics, value) {
			t.Fatal("expired pending report disclosed private data")
		}
	}
}
