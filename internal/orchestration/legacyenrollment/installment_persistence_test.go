package legacyenrollment

import (
	"testing"
	"time"
)

func TestInstallmentProofCanonicalBinding(t *testing.T) {
	a, b := installmentRelationshipFixture(t, 100, true)
	p, err := InstallmentProof(a, b)
	require(t, err)
	require(t, p.Validate(a))
	offset := time.FixedZone("equivalent", 3600)
	a.Lock.LockedAt = a.Lock.LockedAt.In(offset)
	a.Enrollment.Profile.CreatedAt = a.Enrollment.Profile.CreatedAt.In(offset)
	b.SnapshotAt = b.SnapshotAt.In(offset)
	q, err := InstallmentProof(a, b)
	require(t, err)
	if p.InitialDigest != q.InitialDigest {
		t.Fatal("equivalent instant drift")
	}
	if a.Lock.LockedAt.Location() != offset {
		t.Fatal("caller mutated")
	}
	a.Enrollment.Profile.FirstName = "Changed"
	r, err := InstallmentProof(a, b)
	require(t, err)
	if r.InitialDigest == q.InitialDigest {
		t.Fatal("Academy content absent from digest")
	}
}
