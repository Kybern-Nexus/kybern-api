package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/google/uuid"
)

const IdentityRolesScope = "identity_roles"

type IdentityRoleReview struct {
	Principal           SourcePrincipalRef `json:"principal"`
	RoleID              string             `json:"role_id"`
	RoleKey             string             `json:"role_key"`
	ExpectedPermissions []string           `json:"expected_permissions"`
	EvidenceRef         string             `json:"evidence_ref"`
	GrantedAt           time.Time          `json:"granted_at"`
	ExpiresAt           *time.Time         `json:"expires_at,omitempty"`
}

// A new scope/signature deliberately separates account import from privileges.
// Principals retain the exact original identity decisions for receipt checks.
type IdentityRolesConfig struct {
	IdentityReviewConfig
	Assignments []IdentityRoleReview `json:"assignments"`
}
type VerifiedIdentityRoles struct {
	config   IdentityRolesConfig
	verified bool
}

func VerifyIdentityRoles(raw, signature []byte, key ed25519.PublicKey, now time.Time) (VerifiedIdentityRoles, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, raw, signature) || !uniqueFields(raw) {
		return VerifiedIdentityRoles{}, ErrConfig
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var c IdentityRolesConfig
	if decoder.Decode(&c) != nil || decoder.Decode(new(any)) != io.EOF || c.validate(now) != nil {
		return VerifiedIdentityRoles{}, ErrConfig
	}
	return VerifiedIdentityRoles{config: c, verified: true}, nil
}

func (c IdentityRolesConfig) principalConfig() IdentityReviewConfig {
	v := c.IdentityReviewConfig
	v.Scope = IdentityScope
	return v
}

func (c IdentityRolesConfig) validate(now time.Time) error {
	if c.Scope != IdentityRolesScope || c.Version != 2 || c.principalConfig().validateReview(now) != nil || c.Assignments == nil || len(c.Assignments) > MaxIdentitySourceRows {
		return ErrConfig
	}
	canonical := map[SourcePrincipalRef]bool{}
	for _, p := range c.Principals {
		canonical[p.Canonical] = true
	}
	seen := map[string]bool{}
	for _, r := range c.Assignments {
		if !canonical[r.Principal] || r.GrantedAt.IsZero() || r.GrantedAt.After(c.CutoverAt) || len(r.EvidenceRef) < 1 || len(r.EvidenceRef) > 128 {
			return ErrConfig
		}
		for _, ch := range r.EvidenceRef {
			if ch < 33 || ch > 126 {
				return ErrConfig
			}
		}
		name := roleSourceID(r)
		if seen[name] {
			return ErrConfig
		}
		seen[name] = true
		grant := c.grant(r)
		if grant.Validate() != nil {
			return ErrConfig
		}
	}
	return nil
}

func roleSourceID(r IdentityRoleReview) string {
	sum := sha256.Sum256([]byte("kybern-v1/identity-role-source/v1\x00" + r.Principal.Table + "\x00" + r.Principal.ID + "\x00" + r.RoleKey))
	return hex.EncodeToString(sum[:])
}

func (c IdentityRolesConfig) grant(r IdentityRoleReview) identity.LegacyRoleGrant {
	namespace := uuid.MustParse(c.Namespace)
	user := uuid.NewSHA1(namespace, []byte("kybern-v1/identity/principal/v1\x00"+r.Principal.Table+"\x00"+r.Principal.ID))
	id := uuid.NewSHA1(namespace, []byte("kybern-v1/identity/role-assignment/v1\x00"+roleSourceID(r)))
	actor := identity.UserID(c.ActorID)
	return identity.LegacyRoleGrant{Assignment: identity.RoleAssignment{ID: identity.RoleAssignmentID(id.String()), UserID: identity.UserID(user.String()), RoleID: identity.RoleID(r.RoleID), GrantedBy: &actor, GrantedAt: r.GrantedAt, ExpiresAt: r.ExpiresAt}, RoleKey: r.RoleKey, ExpectedPermissions: r.ExpectedPermissions, EvidenceDigest: sha256.Sum256([]byte("kybern-v1/role-review-evidence/v1\x00" + r.EvidenceRef))}
}

func (c IdentityRolesConfig) mapping(r IdentityRoleReview) migration.LegacyIDMappingRequest {
	return migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: "identity_role_reviews", SourceID: roleSourceID(r), TargetEntity: "auth.role_assignments"}, TargetID: string(c.grant(r).Assignment.ID), Method: migration.LegacyIDMappingSynthetic, CreatedByRunID: c.RunID}
}
func (c IdentityRolesConfig) intentDigest() [32]byte {
	c.ExpiresAt = time.Time{}
	raw, _ := json.Marshal(c)
	return sha256.Sum256(append([]byte("kybern-v1/identity-role-intent/v1\x00"), raw...))
}
