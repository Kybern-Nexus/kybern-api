package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"testing"
	"time"
)

func TestAssignmentHistoryImportRequiresExplicitV2(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	verify := func(c AcademyAssignmentHistoryReview) (VerifiedAcademyAssignmentHistory, error) {
		raw, _ := json.Marshal(c)
		return VerifyAcademyAssignmentHistory(raw, ed25519.Sign(key, raw), pub, time.Now())
	}
	c := assignmentHistoryReviewConfig()
	v, err := verify(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RunAssignmentHistoryImport(t.Context(), v, "", "", "apply"); err != ErrConfig {
		t.Fatal("v1 reached write dependencies", err)
	}
	c.Version = 2
	c.TargetSchemaVersion = AcademyApplyTargetVersion
	v, err = verify(c)
	if err != nil {
		t.Fatal("explicit v2 rejected", err)
	}
	c.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	renewed, err := verify(c)
	if err != nil || renewed.digest != v.digest {
		t.Fatal("expiry renewal changed immutable decisions", err)
	}
	c.Submissions[0].EvidenceRef = "learning/different-evidence"
	changed, err := verify(c)
	if err != nil || changed.digest == v.digest {
		t.Fatal("source assent not bound to intent", err)
	}
	c.TargetSchemaVersion--
	if _, err := verify(c); err == nil {
		t.Fatal("old schema signature accepted")
	}
	c.Version = 1
	c.TargetSchemaVersion = AcademyApplyTargetVersion
	if _, err := verify(c); err == nil {
		t.Fatal("v1 silently upgraded to write schema")
	}
}
