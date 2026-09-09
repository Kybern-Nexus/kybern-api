package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

const IdentityScope = "identity_principals"
const MaxIdentityReviewBytes = 2 * 1024 * 1024
const MaxIdentitySourceRows = 10000

// SourcePrincipalRef never appears in aggregate reports. The signed review
// file is a restricted operator artifact, not a public account directory.
type SourcePrincipalRef struct {
	Table string `json:"table"`
	ID    string `json:"id"`
}

func (ref SourcePrincipalRef) valid() bool {
	return (ref.Table == "users" || ref.Table == "students") && (migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: ref.Table, SourceID: ref.ID, TargetEntity: "auth.users"}).Validate() == nil
}

type PrincipalReview struct {
	Canonical            SourcePrincipalRef    `json:"canonical"`
	Sources              []SourcePrincipalRef  `json:"sources"`
	CredentialSource     *SourcePrincipalRef   `json:"credential_source,omitempty"`
	RequirePasswordSetup bool                  `json:"require_password_setup"`
	AddressControl       *AddressControlReview `json:"address_control,omitempty"`
}

// AddressControlReview is a reviewer's attestation to separately retained
// evidence; the tool cannot independently prove ownership from an evidence ID.
type AddressControlReview struct {
	EvidenceRef string    `json:"evidence_ref"`
	VerifiedAt  time.Time `json:"verified_at"`
}

type IdentityReviewConfig struct {
	Config
	Principals []PrincipalReview `json:"principals"`
}

type VerifiedIdentityReview struct {
	config   IdentityReviewConfig
	verified bool
}

func VerifyIdentityReview(raw, signature []byte, key ed25519.PublicKey, now time.Time) (VerifiedIdentityReview, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, raw, signature) || !uniqueFields(raw) {
		return VerifiedIdentityReview{}, ErrConfig
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var config IdentityReviewConfig
	if decoder.Decode(&config) != nil || decoder.Decode(new(any)) != io.EOF || config.validateReview(now) != nil {
		return VerifiedIdentityReview{}, ErrConfig
	}
	return VerifiedIdentityReview{config: config, verified: true}, nil
}

func (config IdentityReviewConfig) validateReview(now time.Time) error {
	common := config.Config
	common.Scope = Scope
	common.Version, common.BatchSize = 1, 0
	validMode := config.Version == 1 && config.BatchSize == 0 || config.Version == 2 && config.BatchSize >= 1 && config.BatchSize <= 1000
	if config.Scope != IdentityScope || !validMode || common.validate(now) != nil || config.SourceRows > MaxIdentitySourceRows || len(config.Principals) > MaxIdentitySourceRows {
		return ErrConfig
	}
	seen := map[SourcePrincipalRef]bool{}
	for _, principal := range config.Principals {
		if !principal.Canonical.valid() || len(principal.Sources) == 0 || len(principal.Sources) > MaxIdentitySourceRows || principal.RequirePasswordSetup == (principal.CredentialSource != nil) {
			return ErrConfig
		}
		canonicalFound, credentialFound := false, principal.CredentialSource == nil
		for _, ref := range principal.Sources {
			if !ref.valid() || seen[ref] {
				return ErrConfig
			}
			seen[ref] = true
			canonicalFound = canonicalFound || ref == principal.Canonical
			credentialFound = credentialFound || principal.CredentialSource != nil && ref == *principal.CredentialSource
		}
		if !canonicalFound || !credentialFound {
			return ErrConfig
		}
		if proof := principal.AddressControl; proof != nil {
			if len(proof.EvidenceRef) == 0 || len(proof.EvidenceRef) > 128 || proof.EvidenceRef != strings.TrimSpace(proof.EvidenceRef) || proof.VerifiedAt.IsZero() || proof.VerifiedAt.After(config.CutoverAt) {
				return ErrConfig
			}
			for _, c := range proof.EvidenceRef {
				if c < 33 || c > 126 {
					return ErrConfig
				}
			}
		}
	}
	if int64(len(seen)) != config.SourceRows {
		return ErrConfig
	}
	return nil
}

func (config IdentityReviewConfig) intentDigest() [32]byte {
	config.ExpiresAt = time.Time{}
	raw, _ := json.Marshal(config)
	return sha256.Sum256(append([]byte("kybern-v1/identity-reviewed-intent/v2\x00"), raw...))
}
