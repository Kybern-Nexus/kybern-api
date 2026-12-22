package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAssignmentMediaBindingAcceptsOldCopyOnlyAsProof(t *testing.T) {
	now := time.Now().UTC()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	stage := assignmentMediaFixture()
	stage.Version = 2
	stage.TargetSchemaVersion = 57
	stage.ExpiresAt = now.Add(-time.Second)
	raw, _ := json.Marshal(stage)
	sig := ed25519.Sign(private, raw)
	if _, err := VerifyAssignmentMedia(raw, sig, public, now); err == nil {
		t.Fatal("obsolete copy authority accepted")
	}
	stage.ExpiresAt = time.Time{}
	canonical, _ := json.Marshal(stage)
	digest := sha256.Sum256(append([]byte("kybern-v1/assignment-media-intent/v1\x00"), canonical...))
	review := AssignmentMediaBindingReview{Config: stage.Config, TargetSchemaVersion: AcademyApplyTargetVersion, ReviewedAt: now, StagingIntentSHA256: hex.EncodeToString(digest[:])}
	review.RunID = uuid.NewString()
	review.Scope = AssignmentMediaBindingScope
	review.ExpiresAt = now.Add(time.Hour)
	sign := func(r AssignmentMediaBindingReview) (VerifiedAssignmentMediaBinding, error) {
		b, _ := json.Marshal(r)
		return VerifyAssignmentMediaBinding(b, ed25519.Sign(private, b), raw, sig, public, now)
	}
	v, err := sign(review)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RunAssignmentMediaCopy(t.Context(), v.staging, "", "copy", stage.boundary(), nil, nil); err != ErrConfig {
		t.Fatal("historical proof became copy authority", err)
	}
	review.StagingIntentSHA256 = stage.SourceSHA256
	if _, err := sign(review); err == nil {
		t.Fatal("substituted staging proof accepted")
	}
}
