package v1import

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestAcademyApplyRejectsUnverifiedAuthorityBeforeConnections(t *testing.T) {
	r, err := ApplyAcademyEnrollments(context.Background(), VerifiedAcademyApplyApproval{}, "invalid-source", "invalid-target")
	if err != ErrConfig || r.Status != "blocked" || r.ApplyEnabled || r.TargetWritten {
		t.Fatal("unverified writer enabled", err)
	}
}

func TestAcademyApplyMappingCoverageAndDeterminism(t *testing.T) {
	for _, mode := range []string{"full", "installments"} {
		t.Run(mode, func(t *testing.T) {
			v, source, _ := financialProjectionFixture(t, mode)
			graphs, err := MaterializeAcademyEnrollments(v, source, time.Now().UTC().Truncate(time.Microsecond))
			if err != nil || len(graphs) != 1 {
				t.Fatal(err)
			}
			sources := academyCollectionSources(v.config.Config, v.plan)
			m := academyApplyMappings(v.config.Config, sources, graphs[0])
			if !reflect.DeepEqual(m, academyApplyMappings(v.config.Config, sources, graphs[0])) {
				t.Fatal("unstable mappings")
			}
			expected := 4 + 3*len(graphs[0].Financial.Payment.Collections)
			if g := graphs[0]; g.Installments != nil {
				expected += 1 + len(g.Financial.Installments.Installments)
				if g.Installments.Lock != nil {
					expected++
				}
			}
			if len(m) != expected {
				t.Fatal("incomplete graph mappings")
			}
			seen := map[string]bool{}
			for _, row := range m {
				k := row.Key.SourceEntity + ":" + row.Key.SourceID + ":" + row.Key.TargetEntity
				if row.Validate() != nil || row.CreatedByRunID != v.config.RunID || seen[k] {
					t.Fatal("invalid or duplicate mapping")
				}
				seen[k] = true
			}
		})
	}
}
