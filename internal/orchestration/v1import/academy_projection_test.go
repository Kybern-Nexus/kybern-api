package v1import

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/legacyenrollment"
)

func TestAcademyProjection(t *testing.T) {
	for _, mode := range []string{"partial", "full", "manual", "overdue", "reissue", "ties", "held"} {
		t.Run(mode, func(t *testing.T) {
			v, source, at := financialProjectionFixture(t, mode)
			graphs, err := MaterializeAcademyEnrollments(v, source, at)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "held" {
				if len(graphs) != 0 {
					t.Fatal("held proposal promoted")
				}
				return
			}
			if len(graphs) != 1 {
				t.Fatal("missing graph")
			}
			g := graphs[0]
			if string(g.Enrollment.Application.ID) != string(g.Financial.Payment.Payment.SubjectID) || g.Enrollment.Profile.FirstName != "Private" || !g.Enrollment.Application.PaymentConfirmedAt.Equal(v.enrollment.config.Students[0].Lifecycle.PaymentConfirmedAt) {
				t.Fatal("reviewed identity/profile/date changed")
			}
			if mode == "full" {
				if g.Installments != nil || legacyenrollment.ValidateFullPayment(g.Enrollment, g.Financial.Payment) != nil {
					t.Fatal("invalid full binding")
				}
			} else if g.Installments == nil || legacyenrollment.ValidateInstallmentEnrollment(*g.Installments, *g.Financial.Installments) != nil {
				t.Fatal("invalid installment binding")
			}
			if mode == "overdue" {
				if g.Installments.Lock == nil || g.Enrollment.Enrollment.PaymentLockID == nil || g.Enrollment.Enrollment.Status != academy.EnrollmentStatusActive || !g.Installments.Lock.LockedAt.Equal(v.plan.config.InstallmentDecisions[0].Plan.Lock.LockedAt) {
					t.Fatal("payment lock confused with manual status")
				}
			} else if g.Enrollment.Enrollment.PaymentLockID != nil {
				t.Fatal("invented lock")
			}
			again, err := MaterializeAcademyEnrollments(v, source, at)
			a, _ := json.Marshal(graphs)
			b, _ := json.Marshal(again)
			if err != nil || string(a) != string(b) {
				t.Fatal("unstable projection")
			}
			if strings.Contains(fmt.Sprintf("%+v", g), "Private") || strings.Contains(fmt.Sprintf("%+v", g), g.SourceStudentID) {
				t.Fatal("private projection diagnostic")
			}
			ids := map[string]bool{}
			for _, id := range []string{string(g.Enrollment.Application.ID), string(g.Enrollment.Profile.ID), string(g.Enrollment.Enrollment.ID), string(g.Financial.Payment.Payment.ID)} {
				if ids[id] {
					t.Fatal("typed ID collision")
				}
				ids[id] = true
			}
		})
	}
	for _, status := range []academy.EnrollmentStatus{academy.EnrollmentStatusSuspended, academy.EnrollmentStatusDisqualified} {
		v, source, at := financialProjectionFixtureWithEnrollment(t, "overdue", func(d *AcademyEnrollmentDecision) {
			d.Status = status
			date := d.Lifecycle.ActivatedAt.Add(time.Minute)
			if status == academy.EnrollmentStatusSuspended {
				d.Lifecycle.SuspendedAt = &date
				d.Lifecycle.ReasonCode = "historical_administrative_suspension"
			} else {
				d.Lifecycle.DisqualifiedAt = &date
				d.Lifecycle.ReasonCode = "historical_disqualification"
			}
		})
		graphs, err := MaterializeAcademyEnrollments(v, source, at)
		if err != nil || graphs[0].Enrollment.Enrollment.Status != status || graphs[0].Installments.Lock == nil {
			t.Fatal("independent restrictions lost", err)
		}
	}
}

func TestAcademyProjectionRejectsSignedThresholdMismatch(t *testing.T) {
	for _, mode := range []string{"full", "partial"} {
		v, source, at := financialProjectionFixtureWithEnrollment(t, mode, func(d *AcademyEnrollmentDecision) {
			l := d.Lifecycle
			l.PaymentConfirmedAt = l.PaymentConfirmedAt.Add(time.Second)
			l.EnrollmentCreatedAt, l.ActivatedAt = l.PaymentConfirmedAt, l.PaymentConfirmedAt
		})
		// All signatures/Academy chronology are valid; only the cross-domain
		// exact threshold disagrees. Signing a claim cannot make it true.
		if _, err := MaterializeAcademyEnrollments(v, source, at); err != ErrConfig {
			t.Fatal("signed wrong confirmation accepted", err)
		}
	}
	v, source, at := financialProjectionFixtureWithEnrollment(t, "full", func(d *AcademyEnrollmentDecision) {
		d.Lifecycle.ApplicationSubmittedAt = d.Lifecycle.PaymentConfirmedAt.Add(-time.Minute)
		d.Lifecycle.Profile = &AcademyHistoricalProfile{EvidenceRef: "migration/unknown-form"}
	})
	graphs, err := MaterializeAcademyEnrollments(v, source, at)
	if err != nil || graphs[0].Enrollment.Profile.FirstName != "" || graphs[0].Enrollment.Profile.HasLaptop != nil {
		t.Fatal("unknown history invented", err)
	}
	v.enrollment.config.Version = 1
	if _, err := MaterializeAcademyEnrollments(v, source, at); err != ErrConfig {
		t.Fatal("v1 upgraded")
	}
}
