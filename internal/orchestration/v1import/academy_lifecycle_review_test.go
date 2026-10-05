package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/google/uuid"
)

func reviewedLifecycle(at time.Time) *AcademyEnrollmentLifecycle {
	at = at.UTC().Truncate(time.Microsecond)
	return &AcademyEnrollmentLifecycle{ApplicationStartedAt: at.Add(-time.Hour), ApplicationSubmittedAt: at.Add(-time.Minute), PaymentConfirmedAt: at, EnrollmentCreatedAt: at, ActivatedAt: at, EvidenceRef: "migration/lifecycle", Profile: &AcademyHistoricalProfile{FirstName: "Private", LastName: "Student", EvidenceRef: "migration/profile"}}
}

func TestAcademyLifecycleReviewContract(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c := enrollmentReviewConfig()
	c.Version = 2
	c.Students[0].CohortID = uuid.NewString()
	c.Students[0].Lifecycle = reviewedLifecycle(c.CutoverAt.Add(-time.Minute))
	verify := func(c AcademyEnrollmentReview) error {
		raw, _ := json.Marshal(c)
		_, err := VerifyAcademyEnrollmentReview(raw, ed25519.Sign(priv, raw), pub, time.Now())
		return err
	}
	if err := verify(c); err != nil {
		t.Fatal(err)
	}
	base, _ := json.Marshal(c)
	for name, change := range map[string]func(*AcademyEnrollmentReview){
		"old version":        func(c *AcademyEnrollmentReview) { c.Version = 1 },
		"missing cohort":     func(c *AcademyEnrollmentReview) { c.Students[0].CohortID = "" },
		"missing lifecycle":  func(c *AcademyEnrollmentReview) { c.Students[0].Lifecycle = nil },
		"missing profile":    func(c *AcademyEnrollmentReview) { c.Students[0].Lifecycle.Profile = nil },
		"missing evidence":   func(c *AcademyEnrollmentReview) { c.Students[0].Lifecycle.EvidenceRef = "" },
		"private evidence":   func(c *AcademyEnrollmentReview) { c.Students[0].Lifecycle.Profile.EvidenceRef = "student@example.test" },
		"missing activation": func(c *AcademyEnrollmentReview) { c.Students[0].Lifecycle.ActivatedAt = time.Time{} },
		"early submission": func(c *AcademyEnrollmentReview) {
			l := c.Students[0].Lifecycle
			l.ApplicationSubmittedAt = l.ApplicationStartedAt.Add(-time.Second)
		},
		"early confirmation": func(c *AcademyEnrollmentReview) {
			l := c.Students[0].Lifecycle
			l.PaymentConfirmedAt = l.ApplicationSubmittedAt.Add(-time.Second)
		},
		"early enrollment": func(c *AcademyEnrollmentReview) {
			l := c.Students[0].Lifecycle
			l.EnrollmentCreatedAt = l.PaymentConfirmedAt.Add(-time.Second)
		},
		"early activation": func(c *AcademyEnrollmentReview) {
			l := c.Students[0].Lifecycle
			l.ActivatedAt = l.PaymentConfirmedAt.Add(-time.Second)
		},
		"future lifecycle": func(c *AcademyEnrollmentReview) { c.Students[0].Lifecycle.ActivatedAt = c.CutoverAt.Add(time.Second) },
		"lossy date": func(c *AcademyEnrollmentReview) {
			c.Students[0].Lifecycle.ActivatedAt = c.Students[0].Lifecycle.ActivatedAt.Add(time.Nanosecond)
		},
		"active with reason":      func(c *AcademyEnrollmentReview) { c.Students[0].Lifecycle.ReasonCode = "historical_disqualification" },
		"suspended without proof": func(c *AcademyEnrollmentReview) { c.Students[0].Status = academy.EnrollmentStatusSuspended },
		"held with evidence": func(c *AcademyEnrollmentReview) {
			c.Students[0].Disposition = "hold"
			c.Students[0].HoldReason = "lifecycle_evidence_pending"
		},
		"invalid profile": func(c *AcademyEnrollmentReview) {
			c.Students[0].Lifecycle.Profile.FirstName = strings.Repeat("x", 1000)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var bad AcademyEnrollmentReview
			_ = json.Unmarshal(base, &bad)
			change(&bad)
			if verify(bad) != ErrConfig {
				t.Fatal("invalid lifecycle accepted")
			}
		})
	}
	for _, status := range []academy.EnrollmentStatus{academy.EnrollmentStatusSuspended, academy.EnrollmentStatusDisqualified} {
		c = AcademyEnrollmentReview{}
		_ = json.Unmarshal(base, &c)
		c.Students[0].Status = status
		l := c.Students[0].Lifecycle
		at := l.ActivatedAt.Add(time.Second)
		if status == academy.EnrollmentStatusSuspended {
			l.SuspendedAt = &at
			l.ReasonCode = "historical_administrative_suspension"
		} else {
			l.DisqualifiedAt = &at
			l.ReasonCode = "historical_disqualification"
		}
		if verify(c) != nil {
			t.Fatal("explicit restricted lifecycle rejected")
		}
		l.ReasonCode = "private free-form reason"
		if verify(c) != ErrConfig {
			t.Fatal("unbounded/private reason accepted")
		}
	}
	c = AcademyEnrollmentReview{}
	_ = json.Unmarshal(base, &c)
	c.Students[0].Lifecycle.Profile = &AcademyHistoricalProfile{EvidenceRef: "migration/missing-form"}
	if verify(c) != nil {
		t.Fatal("historical unknown fields invented as live form requirements")
	}
	old := enrollmentReviewConfig()
	raw, _ := json.Marshal(old)
	for _, field := range []string{`"cohort_id":null`, `"lifecycle":null`} {
		bad := strings.Replace(string(raw), `"source_id":`, field+`,"source_id":`, 1)
		if _, err := VerifyAcademyEnrollmentReview([]byte(bad), ed25519.Sign(priv, []byte(bad)), pub, time.Now()); err != ErrConfig {
			t.Fatal("v1 null field promoted")
		}
	}
	for _, bad := range []string{strings.Replace(string(base), `"activated_at":`, `"ACTIVATED_AT":`, 1), strings.Replace(string(base), `"profile":`, `"unknown":true,"profile":`, 1), string(base) + ` {}`} {
		if _, err := VerifyAcademyEnrollmentReview([]byte(bad), ed25519.Sign(priv, []byte(bad)), pub, time.Now()); err != ErrConfig {
			t.Fatal("ambiguous lifecycle JSON accepted")
		}
	}
	for _, value := range []any{c, c.Students[0], *c.Students[0].Lifecycle, *c.Students[0].Lifecycle.Profile} {
		if strings.Contains(fmt.Sprintf("%+v", value), "migration/") {
			t.Fatal("private review content leaks")
		}
	}
}

func TestAcademyLifecycleRequiresRenewedIntent(t *testing.T) {
	c, e, p, pub, priv := writeIntentFixture(t)
	ec := e.config
	ec.Version = 2
	ec.Students[0].CohortID = uuid.NewString()
	ec.Students[0].Lifecycle = reviewedLifecycle(ec.CutoverAt.Add(-time.Minute))
	ec.ReviewedAt = time.Now().Add(-time.Microsecond)
	raw, _ := json.Marshal(ec)
	fresh, err := VerifyAcademyEnrollmentReview(raw, ed25519.Sign(priv, raw), pub, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	old, _ := json.Marshal(c)
	if _, err := VerifyFinancialWriteIntent(old, ed25519.Sign(priv, old), pub, fresh, p, time.Now()); err != ErrConfig {
		t.Fatal("old intent acquired lifecycle approval")
	}
	c.EnrollmentReviewSHA256 = fresh.reviewSHA256
	c.ReviewedAt = time.Now().Add(-time.Microsecond)
	c.Students[0].ProposalSHA256, err = FinancialWriteProposalDigest(c.EnrollmentReviewSHA256, c.FinancialPlanSHA256, c.Students[0].SourceStudentID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(c)
	if _, err := VerifyFinancialWriteIntent(raw, ed25519.Sign(priv, raw), pub, fresh, p, time.Now()); err != nil {
		t.Fatal("renewed lifecycle binding rejected", err)
	}
}
