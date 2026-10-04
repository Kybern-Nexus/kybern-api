package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/google/uuid"
)

func tuitionReviewFixture() FinancialTuitionReview {
	c := FinancialTuitionReview{Config: validConfig(), ReviewedAt: time.Now().UTC().Add(-time.Minute), EnrollmentSourceRows: 1, EnrollmentSourceSHA256: strings.Repeat("b", 64)}
	c.Scope = FinancialTuitionScope
	c.CutoverAt = time.Now().UTC().Add(-time.Hour)
	c.SourceRows = 2
	due, price := int64(20000), int64(20000)
	c.Students = []billing.LegacyTuitionDecision{{SourceID: uuid.NewString(), Disposition: "candidate", UserID: uuid.NewString(), CourseID: uuid.NewString(), TuitionAmountMinor: &due, CatalogueAmountMinor: &price, Currency: billing.CurrencyNGN, PriceBasis: "catalogue", EvidenceRef: "finance/review-1"}}
	return c
}

func TestFinancialTuitionReviewContract(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	verify := func(c FinancialTuitionReview) error {
		raw, _ := json.Marshal(c)
		_, e := VerifyFinancialTuitionReview(raw, ed25519.Sign(priv, raw), pub, time.Now())
		return e
	}
	c := tuitionReviewFixture()
	if e := verify(c); e != nil {
		t.Fatal(e)
	}
	for name, change := range map[string]func(*FinancialTuitionReview){
		"scope":                 func(c *FinancialTuitionReview) { c.Scope = FinancialEvidenceScope },
		"version":               func(c *FinancialTuitionReview) { c.Version = 2 },
		"batch":                 func(c *FinancialTuitionReview) { c.BatchSize = 1 },
		"count":                 func(c *FinancialTuitionReview) { c.EnrollmentSourceRows = 2 },
		"bounds":                func(c *FinancialTuitionReview) { c.EnrollmentSourceRows = 10001 },
		"bad checksum":          func(c *FinancialTuitionReview) { c.EnrollmentSourceSHA256 = "abc" },
		"expired":               func(c *FinancialTuitionReview) { c.ExpiresAt = time.Now().Add(-time.Second) },
		"future":                func(c *FinancialTuitionReview) { c.ReviewedAt = time.Now().Add(time.Minute) },
		"review before cutoff":  func(c *FinancialTuitionReview) { c.ReviewedAt = c.CutoverAt },
		"currency":              func(c *FinancialTuitionReview) { c.Students[0].Currency = "USD" },
		"missing price":         func(c *FinancialTuitionReview) { c.Students[0].CatalogueAmountMinor = nil },
		"missing old price":     func(c *FinancialTuitionReview) { c.Students[0].TuitionAmountMinor = nil },
		"zero historical price": func(c *FinancialTuitionReview) { *c.Students[0].TuitionAmountMinor = 0 },
		"missing actor":         func(c *FinancialTuitionReview) { c.ActorID = uuid.Nil.String() },
		"unjustified repricing": func(c *FinancialTuitionReview) { *c.Students[0].CatalogueAmountMinor = 30000 },
		"bad evidence":          func(c *FinancialTuitionReview) { c.Students[0].EvidenceRef = "email@example.test" },
		"duplicate source": func(c *FinancialTuitionReview) {
			c.Students = append(c.Students, c.Students[0])
			c.EnrollmentSourceRows = 2
		},
		"duplicate destination": func(c *FinancialTuitionReview) {
			d := c.Students[0]
			d.SourceID = uuid.NewString()
			c.Students = append(c.Students, d)
			c.EnrollmentSourceRows = 2
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := tuitionReviewFixture()
			change(&c)
			if verify(c) != ErrConfig {
				t.Fatal("bad review accepted")
			}
		})
	}
	c = tuitionReviewFixture()
	*c.Students[0].CatalogueAmountMinor = 30000
	c.Students[0].PriceBasis = "historical"
	c.Students[0].HistoricalPriceEvidenceRef = "finance/contract-1"
	if e := verify(c); e != nil {
		t.Fatal(e)
	}
	*c.Students[0].CatalogueAmountMinor = 0
	if e := verify(c); e != nil {
		t.Fatal("explicit current zero price rejected", e)
	}
	c = tuitionReviewFixture()
	raw, _ := json.Marshal(c)
	sig := ed25519.Sign(priv, raw)
	for _, data := range [][]byte{append(append([]byte{}, raw...), []byte(` {}`)...), []byte(strings.Replace(string(raw), `"version":1`, `"version":1,"VERSION":1`, 1)), []byte(strings.Replace(string(raw), `"currency":"NGN"`, `"currency":"NGN","CURRENCY":"NGN"`, 1)), []byte(strings.Replace(string(raw), `"version":1`, `"version":1,"unknown":true`, 1))} {
		if _, e := VerifyFinancialTuitionReview(data, ed25519.Sign(priv, data), pub, time.Now()); e != ErrConfig {
			t.Fatal("ambiguous JSON accepted")
		}
	}
	for _, test := range []struct{ raw, sig, key []byte }{{append(append([]byte{}, raw...), byte(' ')), sig, pub}, {raw, nil, pub}, {raw, sig, nil}, {make([]byte, MaxIdentityReviewBytes+1), sig, pub}} {
		if _, e := VerifyFinancialTuitionReview(test.raw, test.sig, ed25519.PublicKey(test.key), time.Now()); e != ErrConfig {
			t.Fatal("unsigned input accepted")
		}
	}
	if _, e := ValidateFinancialTuitionReview(t.Context(), VerifiedFinancialTuitionReview{}, "", ""); e != ErrConfig {
		t.Fatal("unverified review accepted")
	}
}
