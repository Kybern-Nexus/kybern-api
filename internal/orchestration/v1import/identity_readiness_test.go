package v1import

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestIdentityReadinessRequiresVerifiedImportReview(t *testing.T) {
	for _, v := range []VerifiedIdentityReview{{}, signReview(t, reviewConfig())} {
		report, err := AuditIdentityReadiness(t.Context(), v, "private-invalid-source", "private-invalid-target")
		if !errors.Is(err, ErrConfig) || report.Observation != nil || report.Status != "blocked" || report.FullMigrationComplete {
			t.Fatalf("invalid audit=%+v %v", report, err)
		}
		raw, _ := json.Marshal(report)
		if strings.Contains(string(raw), "private-") {
			t.Fatal("private input leaked")
		}
	}
}
