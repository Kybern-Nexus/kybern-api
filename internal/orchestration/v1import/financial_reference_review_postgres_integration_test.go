package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

func TestFinancialReferenceReviewCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	c := FinancialReferenceReview{Config: validConfig(), ReviewedAt: time.Now().UTC().Add(-time.Minute)}
	c.Scope = FinancialReferenceScope
	c.SourceDatabase, c.TargetDatabase = source.Name(), target.Name()
	c.CutoverAt = time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	c.SourceRows = 2
	studentID, waitlistID, transactionID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	at := c.CutoverAt.Add(-time.Hour).Format(time.RFC3339Nano)
	for _, statement := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO public.cohorts(id,name,status,created_at) VALUES(1,'Private cohort','active',$1)`, []any{at}},
		{`INSERT INTO public.students(id,username,first_name,last_name,email,password_hash,cohort_id,created_at,status,is_manually_locked) VALUES($1,'student','Private','Student','same-payer@example.test','unused',1,$2,'active',false)`, []any{studentID, at}},
		{`INSERT INTO public.student_billing(student_id,total_due,total_paid,billing_status) VALUES($1,'20000','10000','good_standing')`, []any{studentID}},
		{`INSERT INTO public.payment_history(id,student_id,amount_paid,gateway,reference_id,created_at) VALUES('1',$1,'10000','paystack','private-duplicate-reference',$2)`, []any{studentID, at}},
		{`INSERT INTO public.waitlist(id,name,email,whatsapp_number,joined_at,total_amount_paid,deposit_paid) VALUES($1,'Private waitlist','same-payer@example.test','private-phone',$2,10000,true)`, []any{waitlistID, at}},
		{`INSERT INTO public.waitlist_transactions(id,waitlist_id,amount,reference,created_at) VALUES($1,$2,'10000','private-duplicate-reference',$3)`, []any{transactionID, waitlistID, at}},
	} {
		if _, err := sp.Exec(ctx, statement.q, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	seedActor(t, tp, c.ActorID)
	permissions := []string{identity.PermissionImportLegacyPrincipals, billing.PermissionRecordManualPayment}
	for _, permission := range permissions {
		if _, err := tp.Exec(ctx, `INSERT INTO auth.permissions(permission_key,name) VALUES($1,$1) ON CONFLICT(permission_key) DO NOTHING`, permission); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r CROSS JOIN auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key=ANY($1::text[]) ON CONFLICT DO NOTHING`, permissions); err != nil {
		t.Fatal(err)
	}
	snapshot, err := inspectFinancialSource(ctx, source.URL(), c.CutoverAt, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.SourceSHA256, c.SourceRows = snapshot.Snapshot.SHA256, snapshot.Snapshot.Rows
	referenceHash := sha256.Sum256([]byte("private-duplicate-reference"))
	canonical := FinancialReferenceSourceRow{SourceTable: "payment_history", SourceID: "1", EvidenceRef: "finance/shared-provider-receipt"}
	member := FinancialReferenceSourceRow{SourceTable: "waitlist_transactions", SourceID: transactionID, EvidenceRef: "finance/shared-provider-receipt"}
	decision := FinancialReferenceGroupDecision{ReferenceSHA256: hex.EncodeToString(referenceHash[:]), Disposition: "same_payment", Canonical: &canonical, Members: []FinancialReferenceSourceRow{canonical, member}, EvidenceRef: "finance/shared-provider-receipt"}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	if output, err := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, output)
	}
	var env []string
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "KYBERN_IMPORT_") && !strings.HasPrefix(value, "KYBERN_V1_DATABASE_URL=") {
			env = append(env, value)
		}
	}
	env = append(env, "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL="+target.URL(), "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(pub))
	fingerprint := func() string {
		t.Helper()
		var result string
		if err := sp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\\n' ORDER BY v),'')) FROM (SELECT row_to_json(s)::text v FROM public.students s UNION ALL SELECT row_to_json(b)::text FROM public.student_billing b UNION ALL SELECT row_to_json(p)::text FROM public.payment_history p UNION ALL SELECT row_to_json(w)::text FROM public.waitlist w UNION ALL SELECT row_to_json(t)::text FROM public.waitlist_transactions t UNION ALL SELECT row_to_json(a)::text FROM public.cohort_applications a) s`).Scan(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	targetRuns := func() int64 {
		t.Helper()
		var n int64
		if err := tp.QueryRow(ctx, `SELECT count(*) FROM shared.import_runs`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	writeReview := func(review FinancialReferenceReview) (string, string) {
		t.Helper()
		raw, err := json.Marshal(review)
		if err != nil {
			t.Fatal(err)
		}
		sig := ed25519.Sign(priv, raw)
		reviewPath, signaturePath := filepath.Join(dir, "review.json"), filepath.Join(dir, "signature.base64")
		if err := os.WriteFile(reviewPath, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(signaturePath, []byte(base64.StdEncoding.EncodeToString(sig)), 0600); err != nil {
			t.Fatal(err)
		}
		return reviewPath, signaturePath
	}
	run := func(review FinancialReferenceReview, success bool) FinancialReferenceReviewReport {
		t.Helper()
		before, targetBefore := fingerprint(), targetRuns()
		a, b := writeReview(review)
		cmd := exec.CommandContext(ctx, binary, "validate-financial-reference-review", a, b)
		cmd.Env = env
		var out, diagnostics bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diagnostics
		err := cmd.Run()
		if (err == nil) != success {
			t.Fatalf("success=%t err=%v out=%s diagnostics=%s", success, err, out.String(), diagnostics.String())
		}
		if fingerprint() != before || targetRuns() != targetBefore {
			t.Fatal("financial reference review changed source or target state")
		}
		for _, secret := range []string{studentID, waitlistID, transactionID, "same-payer@example.test", "private-duplicate-reference", "finance/shared-provider-receipt"} {
			if strings.Contains(out.String()+diagnostics.String(), secret) {
				t.Fatal("financial reference review exposed private source data")
			}
		}
		var report FinancialReferenceReviewReport
		if err := json.Unmarshal(out.Bytes(), &report); err != nil {
			t.Fatal(err)
		}
		return report
	}
	undecided := c
	if report := run(undecided, true); report.Status != "financial_reference_groups_held" || report.DuplicateGroups != 1 || report.GroupsHeld != 1 || report.RowsHeld != 2 || report.AllGroupsDispositioned || !report.SourceSnapshotVerified || !report.ReviewVerified || report.PaymentEvidenceValidated || report.FinanciallyReconciled || report.TargetWritten {
		t.Fatalf("ambiguous group was not held by default: %+v", report)
	}
	c.Groups = []FinancialReferenceGroupDecision{decision}
	if report := run(c, true); report.Status != "financial_reference_decisions_validated_read_only" || report.SourceSHA256 != c.SourceSHA256 || report.ReviewSHA256 == "" || report.GroupsReviewedSame != 1 || report.GroupsHeld != 0 || report.RowsSelectedForRetention != 1 || report.RowsHeld != 1 || !report.AllGroupsDispositioned || report.PaymentEvidenceValidated || report.ExternalAuthenticity || report.TargetCompared || report.FinanciallyReconciled || report.TargetWritten || report.FullMigrationComplete {
		t.Fatalf("bad signed duplicate report: %+v", report)
	}
	if _, err := sp.Exec(ctx, `UPDATE public.waitlist_transactions SET reference='changed-reference' WHERE id::text=$1`, transactionID); err != nil {
		t.Fatal(err)
	}
	if report := run(c, false); report.Status != "blocked" {
		t.Fatalf("source drift report=%+v", report)
	}
}
