package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

const FinancialReferenceScope = "financial_reference_deduplication_review"

// FinancialReferenceReview contains signed, source-snapshot-bound decisions
// about repeated payment references. Omitted groups remain held by default.
type FinancialReferenceReview struct {
	Config
	ReviewedAt time.Time                         `json:"reviewed_at"`
	Groups     []FinancialReferenceGroupDecision `json:"groups"`
}

type FinancialReferenceGroupDecision struct {
	ReferenceSHA256 string                        `json:"reference_sha256"`
	Disposition     string                        `json:"disposition"`
	Canonical       *FinancialReferenceSourceRow  `json:"canonical,omitempty"`
	Members         []FinancialReferenceSourceRow `json:"members"`
	EvidenceRef     string                        `json:"evidence_ref"`
}

type FinancialReferenceSourceRow struct {
	SourceTable string `json:"source_table"`
	SourceID    string `json:"source_id"`
	EvidenceRef string `json:"evidence_ref"`
}

type VerifiedFinancialReferenceReview struct {
	config          FinancialReferenceReview
	reviewKeySHA256 [32]byte
	reviewSHA256    string
	verified        bool
}

func VerifyFinancialReferenceReview(raw, signature []byte, key ed25519.PublicKey, now time.Time) (VerifiedFinancialReferenceReview, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, raw, signature) || !uniqueFields(raw) {
		return VerifiedFinancialReferenceReview{}, ErrConfig
	}
	var review FinancialReferenceReview
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&review) != nil || d.Decode(new(any)) != io.EOF || review.validate(now) != nil {
		return VerifiedFinancialReferenceReview{}, ErrConfig
	}
	digest := sha256.Sum256(raw)
	return VerifiedFinancialReferenceReview{config: review, reviewKeySHA256: sha256.Sum256(key), reviewSHA256: hex.EncodeToString(digest[:]), verified: true}, nil
}

func (c FinancialReferenceReview) validate(now time.Time) error {
	b := c.Config
	b.Scope = Scope
	if b.validate(now) != nil || c.Scope != FinancialReferenceScope || c.Version != 1 || c.BatchSize != 0 || c.SourceRows < 1 || c.SourceRows > 20000 || c.CutoverAt.After(now) || !c.ReviewedAt.After(c.CutoverAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || len(c.Groups) > 20000 {
		return ErrConfig
	}
	seen := map[string]bool{}
	for _, g := range c.Groups {
		h, err := hex.DecodeString(g.ReferenceSHA256)
		if err != nil || len(h) != sha256.Size || hex.EncodeToString(h) != g.ReferenceSHA256 || seen[g.ReferenceSHA256] || len(g.Members) < 2 || len(g.Members) > 20000 || !validRosterEvidence(g.EvidenceRef) {
			return ErrConfig
		}
		seen[g.ReferenceSHA256] = true
		memberSeen := map[string]bool{}
		for _, row := range g.Members {
			if !validFinancialReferenceRow(row) || memberSeen[row.SourceTable+":"+row.SourceID] {
				return ErrConfig
			}
			memberSeen[row.SourceTable+":"+row.SourceID] = true
		}
		if g.Disposition == "same_payment" {
			if g.Canonical == nil || !validFinancialReferenceRow(*g.Canonical) || !memberSeen[g.Canonical.SourceTable+":"+g.Canonical.SourceID] || g.Canonical.EvidenceRef != g.EvidenceRef {
				return ErrConfig
			}
			for _, row := range g.Members {
				if row.EvidenceRef != g.EvidenceRef {
					return ErrConfig
				}
			}
		} else if g.Disposition == "distinct_payments" {
			if g.Canonical != nil {
				return ErrConfig
			}
			evidenceRefs := map[string]bool{}
			for _, row := range g.Members {
				if evidenceRefs[row.EvidenceRef] {
					return ErrConfig
				}
				evidenceRefs[row.EvidenceRef] = true
			}
		} else {
			return ErrConfig
		}
	}
	return nil
}

func validFinancialReferenceRow(row FinancialReferenceSourceRow) bool {
	if !validRosterEvidence(row.EvidenceRef) {
		return false
	}
	switch row.SourceTable {
	case "payment_history":
		id := row.SourceID
		return canonicalLegacyInteger(&id)
	case "waitlist_transactions":
		return canonicalUUID(row.SourceID)
	default:
		return false
	}
}

type FinancialReferenceReviewReport struct {
	RunID                    string `json:"run_id"`
	Status                   string `json:"status"`
	SourceSHA256             string `json:"source_sha256"`
	ReviewSHA256             string `json:"review_sha256"`
	SourceSnapshotVerified   bool   `json:"source_snapshot_verified"`
	ReviewVerified           bool   `json:"review_verified"`
	DuplicateGroups          int    `json:"duplicate_groups"`
	GroupsReviewedSame       int    `json:"groups_reviewed_same_payment"`
	GroupsReviewedDistinct   int    `json:"groups_reviewed_distinct_payments"`
	GroupsHeld               int    `json:"groups_held"`
	RowsInDuplicateGroups    int    `json:"rows_in_duplicate_groups"`
	RowsSelectedForRetention int    `json:"rows_selected_for_retention"`
	RowsHeld                 int    `json:"rows_held"`
	OtherSourceDiscrepancies int    `json:"other_source_discrepancies"`
	AllGroupsDispositioned   bool   `json:"all_groups_dispositioned"`
	PaymentEvidenceValidated bool   `json:"payment_evidence_validated"`
	ExternalAuthenticity     bool   `json:"external_authenticity_verified"`
	TargetCompared           bool   `json:"target_compared"`
	FinanciallyReconciled    bool   `json:"financially_reconciled"`
	TargetWritten            bool   `json:"target_written"`
	FullMigrationComplete    bool   `json:"full_migration_complete"`
}

// ValidateFinancialReferenceReview checks every signed decision against the
// exact repeated-reference groups in a read-only source snapshot. Undecided
// groups are reported as held; this command cannot authorize financial import.
func ValidateFinancialReferenceReview(ctx context.Context, v VerifiedFinancialReferenceReview, sourceURL, targetURL string) (FinancialReferenceReviewReport, error) {
	r := FinancialReferenceReviewReport{Status: "blocked"}
	c := v.config
	if !v.verified || c.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	r.RunID = c.RunID
	r.SourceSHA256 = c.SourceSHA256
	r.ReviewSHA256 = v.reviewSHA256
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var source billing.LegacyFinancialSource
	s, err := inspectFinancialSource(ctx, sourceURL, c.CutoverAt, func(in billing.LegacyFinancialSource) { source = in })
	if err != nil {
		return r, err
	}
	if !s.Snapshot.matchesPin(c) || s.Snapshot.Database != c.SourceDatabase || s.Snapshot.Rows != c.SourceRows || s.Snapshot.SHA256 != c.SourceSHA256 {
		return r, ErrSource
	}
	r.SourceSnapshotVerified = true
	groups, err := financialReferenceGroups(source)
	if err != nil {
		return r, ErrSource
	}
	r.DuplicateGroups = len(groups)
	decisions := make(map[string]FinancialReferenceGroupDecision, len(c.Groups))
	for _, decision := range c.Groups {
		if _, exists := groups[decision.ReferenceSHA256]; !exists {
			return r, ErrSource
		}
		if _, exists := decisions[decision.ReferenceSHA256]; exists {
			return r, ErrConfig
		}
		if !financialReferenceMembersEqual(decision.Members, groups[decision.ReferenceSHA256]) {
			return r, ErrSource
		}
		if decision.Disposition == "same_payment" {
			if err := financialReferenceSamePayment(source, decision); err != nil {
				return r, ErrSource
			}
		}
		decisions[decision.ReferenceSHA256] = decision
	}
	for key, members := range groups {
		r.RowsInDuplicateGroups += len(members)
		decision, ok := decisions[key]
		if !ok {
			r.GroupsHeld++
			r.RowsHeld += len(members)
			continue
		}
		switch decision.Disposition {
		case "same_payment":
			r.GroupsReviewedSame++
			r.RowsSelectedForRetention++
			r.RowsHeld += len(members) - 1
		case "distinct_payments":
			r.GroupsReviewedDistinct++
			r.RowsSelectedForRetention += len(members)
		}
	}
	for reason, count := range s.Reasons {
		if reason != "ledger_reference_duplicate" {
			r.OtherSourceDiscrepancies += int(count)
		}
	}
	r.AllGroupsDispositioned = r.GroupsHeld == 0
	if r.AllGroupsDispositioned {
		r.Status = "financial_reference_decisions_validated_read_only"
	} else {
		r.Status = "financial_reference_groups_held"
	}
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return r, ErrUnavailable
	}
	defer db.Close()
	err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, e := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY; SET LOCAL statement_timeout='10s'`); e != nil {
			return ErrUnavailable
		}
		for _, permission := range []string{identity.PermissionImportLegacyPrincipals, billing.PermissionRecordManualPayment} {
			if e := checkTargetPermission(ctx, tx, c.Config, permission); e != nil {
				return e
			}
		}
		return c.validate(time.Now())
	})
	if err != nil {
		return r, safeError(ctx, err)
	}
	r.ReviewVerified = true
	return r, nil
}

func financialReferenceGroups(source billing.LegacyFinancialSource) (map[string][]FinancialReferenceSourceRow, error) {
	type group struct {
		reference string
		rows      []FinancialReferenceSourceRow
	}
	byReference := map[string]*group{}
	add := func(table, id, reference string) error {
		if stringsTrim(reference) == "" {
			return ErrSource
		}
		g := byReference[reference]
		if g == nil {
			g = &group{reference: reference}
			byReference[reference] = g
		}
		g.rows = append(g.rows, FinancialReferenceSourceRow{SourceTable: table, SourceID: id})
		return nil
	}
	for _, p := range source.Payments {
		if err := add("payment_history", p.ID, p.Reference); err != nil {
			return nil, err
		}
	}
	for _, p := range source.WaitlistPayments {
		if err := add("waitlist_transactions", p.ID, p.Reference); err != nil {
			return nil, err
		}
	}
	out := map[string][]FinancialReferenceSourceRow{}
	for reference, g := range byReference {
		if len(g.rows) < 2 {
			continue
		}
		sort.Slice(g.rows, func(i, j int) bool {
			return g.rows[i].SourceTable+":"+g.rows[i].SourceID < g.rows[j].SourceTable+":"+g.rows[j].SourceID
		})
		digest := sha256.Sum256([]byte(reference))
		out[hex.EncodeToString(digest[:])] = g.rows
	}
	return out, nil
}

func financialReferenceMembersEqual(a, b []FinancialReferenceSourceRow) bool {
	if len(a) != len(b) {
		return false
	}
	copyA := append([]FinancialReferenceSourceRow(nil), a...)
	copyB := append([]FinancialReferenceSourceRow(nil), b...)
	sort.Slice(copyA, func(i, j int) bool {
		return copyA[i].SourceTable+":"+copyA[i].SourceID < copyA[j].SourceTable+":"+copyA[j].SourceID
	})
	sort.Slice(copyB, func(i, j int) bool {
		return copyB[i].SourceTable+":"+copyB[i].SourceID < copyB[j].SourceTable+":"+copyB[j].SourceID
	})
	for i := range copyA {
		if copyA[i].SourceTable != copyB[i].SourceTable || copyA[i].SourceID != copyB[i].SourceID {
			return false
		}
	}
	return true
}

func financialReferenceSamePayment(source billing.LegacyFinancialSource, decision FinancialReferenceGroupDecision) error {
	type payment struct {
		amount, party, gateway string
		email                  string
	}
	students, waitlist := map[string]string{}, map[string]string{}
	for _, v := range source.Students {
		students[v.ID] = v.EmailKey
	}
	for _, v := range source.Waitlist {
		waitlist[v.ID] = v.EmailKey
	}
	rows := map[string]payment{}
	for _, p := range source.Payments {
		rows["payment_history:"+p.ID] = payment{p.Amount, p.PartyID, p.Gateway, students[p.PartyID]}
	}
	for _, p := range source.WaitlistPayments {
		rows["waitlist_transactions:"+p.ID] = payment{p.Amount, p.PartyID, "paystack", waitlist[p.PartyID]}
	}
	canonical := rows[decision.Canonical.SourceTable+":"+decision.Canonical.SourceID]
	if canonical.amount == "" || canonical.email == "" {
		return ErrSource
	}
	for _, member := range decision.Members {
		candidate := rows[member.SourceTable+":"+member.SourceID]
		if candidate.amount != canonical.amount || candidate.email != canonical.email || candidate.gateway != canonical.gateway {
			return ErrSource
		}
	}
	return nil
}

func stringsTrim(v string) string { return strings.TrimSpace(v) }
