package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

func TestFinancialTuitionReviewCommandAgainstPostgreSQL(t *testing.T) {
	runFinancialTuitionFixture(t, false)
}

func TestFinancialPlanReviewCommandAgainstPostgreSQL(t *testing.T) {
	runFinancialTuitionFixture(t, true)
}

func TestAcademyApplyCommandAgainstPostgreSQL(t *testing.T) {
	runFinancialTuitionFixture(t, true, "installments")
}

func TestAcademyFullPaymentApplyCommandAgainstPostgreSQL(t *testing.T) {
	runFinancialTuitionFixture(t, true, "full")
}

func TestAcademyReceiptReissueApplyCommandAgainstPostgreSQL(t *testing.T) {
	runFinancialTuitionFixture(t, true, "reissue")
}

func TestFinancialReconciliationExpiryCommandAgainstPostgreSQL(t *testing.T) {
	runFinancialTuitionFixture(t, true, "expiry")
}

func TestPendingReconciliationExpiryCommandAgainstPostgreSQL(t *testing.T) {
	runFinancialTuitionFixture(t, true, "pending-expiry")
}

func runFinancialTuitionFixture(t *testing.T, plan bool, apply ...string) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	c := tuitionReviewFixture()
	c.CutoverAt = c.CutoverAt.UTC().Truncate(time.Microsecond)
	c.SourceDatabase = source.Name()
	c.TargetDatabase = target.Name()
	c.SourceRows = 1
	c.EnrollmentSourceRows = 2
	student, held := c.Students[0].SourceID, uuid.NewString()
	c.Students = append(c.Students, billing.LegacyTuitionDecision{SourceID: held, Disposition: "hold", HoldReason: "historical_price_unresolved", EvidenceRef: "finance/held-price"})
	seedActor(t, tp, c.ActorID)
	sq := func(q string, args ...any) {
		t.Helper()
		if _, e := sp.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	tq := func(q string, args ...any) {
		t.Helper()
		if _, e := tp.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	tq(`INSERT INTO auth.permissions(permission_key,name) VALUES('academy.cohort.administer','Cohorts'),('academy.course.administer','Courses'),('academy.curriculum.review','Review'),('academy.curriculum.manage','Manage') ON CONFLICT DO NOTHING`)
	tq(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key IN ('identity.legacy_import.apply','academy.cohort.administer','academy.course.administer','academy.curriculum.review','academy.legacy_approval.record') ON CONFLICT DO NOTHING`)
	cat := curriculumReviewConfig()
	cat.Version = 2
	cat.Catalogue.ActorID = c.ActorID
	cat.Catalogue.SourceDatabase = source.Name()
	cat.Catalogue.TargetDatabase = target.Name()
	cat.Catalogue.CutoverAt = c.CutoverAt
	cat.Catalogue.Cohorts[0].Course.TuitionAmountMinor = c.Students[0].CatalogueAmountMinor
	created := cat.Catalogue.Cohorts[0].Course.CreatedAt
	at := created.Format(time.RFC3339Nano)
	sq(`TRUNCATE public.cohorts,public.students,public.cohort_weeks,public.student_billing,public.payment_history,public.waitlist,public.waitlist_transactions,public.cohort_applications CASCADE`)
	sq(`INSERT INTO public.cohorts(id,name,status,created_at) VALUES(1,'Private cohort','active',$1)`, created)
	sq(`INSERT INTO public.users(id,username,email,password_hash,first_name,last_name,created_at,role,is_first_login) VALUES(1,'owner','private-owner@example.test','unused','Private','Owner',$1,'instructor',true)`, created)
	sq(`INSERT INTO public.students(id,username,first_name,last_name,email,password_hash,cohort_id,status,created_at,is_manually_locked) VALUES($1,'student','Private','Student','private-student@example.test','unused',1,'active',$3,false),($2,'held','Private','Held','private-held@example.test','unused',1,'active',$3,false)`, student, held, created)
	sq(`INSERT INTO public.student_billing(student_id,total_due,total_paid,billing_status) VALUES($1,20000,10000,'good_standing'),($2,20000,0,'good_standing')`, student, held)
	sq(`INSERT INTO public.payment_history(id,student_id,amount_paid,gateway,reference_id,created_at) VALUES(1,$1,10000,'paystack','private-payment-ref',$2)`, student, at)
	sq(`INSERT INTO public.cohort_weeks(id,cohort_id,week_number,title,materials,created_at,updated_at) VALUES(1,1,1,'Private week','[]',$1,$1)`, created)
	ic := reviewConfig()
	ic.Version = 2
	ic.BatchSize = 3
	ic.SourceRows = 3
	ic.SourceDatabase = source.Name()
	ic.TargetDatabase = target.Name()
	ic.ActorID = c.ActorID
	ic.CutoverAt = c.CutoverAt
	for _, id := range []string{student, held} {
		ref := SourcePrincipalRef{Table: "students", ID: id}
		ic.Principals = append(ic.Principals, PrincipalReview{Canonical: ref, Sources: []SourcePrincipalRef{ref}, RequirePasswordSetup: true})
	}
	is, e := InspectIdentity(ctx, source.URL())
	if e != nil {
		t.Fatal(e)
	}
	ic.SourceSHA256 = is.SHA256
	if _, e = ApplyIdentity(ctx, signReview(t, ic), source.URL(), target.URL()); e != nil {
		t.Fatal(e)
	}
	lookup := func(entity, id, destination string) string {
		t.Helper()
		m, e := migration.NewLegacyIDRepository(tp).Lookup(ctx, migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: entity, SourceID: id, TargetEntity: destination})
		if e != nil {
			t.Fatal(e)
		}
		return m.TargetID
	}
	owner := lookup("users", "1", "auth.users")
	c.Students[0].UserID = lookup("students", student, "auth.users")
	heldUser := lookup("students", held, "auth.users")
	tq(`UPDATE auth.users SET status='active',email_verified_at=now(),updated_at=now() WHERE id=$1::uuid`, owner)
	role := uuid.NewString()
	tq(`INSERT INTO auth.roles(id,role_key,name) VALUES($1::uuid,'test.owner','Owner')`, role)
	tq(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT $1::uuid,id FROM auth.permissions WHERE permission_key='academy.curriculum.manage'`, role)
	tq(`INSERT INTO auth.role_assignments(id,user_id,role_id,granted_at) VALUES($1::uuid,$2::uuid,$3::uuid,now()-interval '1 minute')`, uuid.NewString(), owner, role)
	cat.Catalogue.Cohorts[0].Course.LeadInstructorID = owner
	cat.Catalogue.Cohorts[0].Course.CurriculumAuthorID = owner
	cat.Approvals[0].AuthorAssignmentRole = "lead"
	cs, e := InspectAcademyCohorts(ctx, source.URL(), cat.Catalogue.CutoverAt)
	if e != nil {
		t.Fatal(e)
	}
	cat.Catalogue.SourceSHA256 = cs.Snapshot.SHA256
	ws, e := InspectAcademyCurriculum(ctx, source.URL(), cat.Catalogue.CutoverAt)
	if e != nil {
		t.Fatal(e)
	}
	cat.CurriculumSHA256 = ws.Snapshot.SHA256
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	catalogue := func() VerifiedAcademyCurriculumReview {
		t.Helper()
		raw, _ := json.Marshal(cat)
		v, e := VerifyAcademyCurriculumReview(raw, ed25519.Sign(priv, raw), pub, time.Now())
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	if _, e = RecordAcademyApproval(ctx, catalogue(), source.URL(), target.URL()); e != nil {
		t.Fatal(e)
	}
	cat.Version = 3
	if _, e = ApplyAcademyCatalogue(ctx, catalogue(), source.URL(), target.URL()); e != nil {
		t.Fatal(e)
	}
	c.Students[0].CourseID = lookup("cohorts", "1", "academy.courses")
	courseID := c.Students[0].CourseID
	refresh := func() {
		t.Helper()
		s, e := ReconcileFinancialSource(ctx, source.URL(), c.CutoverAt)
		if e != nil {
			t.Fatal(e)
		}
		c.SourceSHA256 = s.Snapshot.SHA256
		n, e := InspectAcademyEnrollments(ctx, source.URL(), c.CutoverAt)
		if e != nil {
			t.Fatal(e)
		}
		c.EnrollmentSourceSHA256 = n.Snapshot.SHA256
	}
	refresh()
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	path, sigPath := filepath.Join(dir, "review.json"), filepath.Join(dir, "review.sig")
	if out, e := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); e != nil {
		t.Fatalf("build %v %s", e, out)
	}
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "KYBERN_IMPORT_") && !strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") {
			env = append(env, v)
		}
	}
	env = append(env, "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(pub), "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL="+target.URL()+"&default_transaction_read_only=on")
	write := func() {
		t.Helper()
		raw, _ := json.Marshal(c)
		if e := os.WriteFile(path, raw, 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(sigPath, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))), 0600); e != nil {
			t.Fatal(e)
		}
	}
	fingerprint := func() string {
		t.Helper()
		var a, b string
		if e := sp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(s)::text v FROM public.students s UNION ALL SELECT row_to_json(b)::text FROM public.student_billing b UNION ALL SELECT row_to_json(p)::text FROM public.payment_history p UNION ALL SELECT row_to_json(w)::text FROM public.waitlist w UNION ALL SELECT row_to_json(t)::text FROM public.waitlist_transactions t UNION ALL SELECT row_to_json(a)::text FROM public.cohort_applications a) s`).Scan(&a); e != nil {
			t.Fatal(e)
		}
		if e := tp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(u)::text v FROM auth.users u UNION ALL SELECT row_to_json(p)::text FROM auth.role_permissions p UNION ALL SELECT row_to_json(c)::text FROM academy.courses c UNION ALL SELECT row_to_json(e)::text FROM academy.enrollments e UNION ALL SELECT row_to_json(p)::text FROM billing.payments p UNION ALL SELECT row_to_json(o)::text FROM shared.outbox_events o) s`).Scan(&b); e != nil {
			t.Fatal(e)
		}
		return a + b
	}
	run := func(success bool) FinancialTuitionReport {
		t.Helper()
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, "validate-financial-tuition", path, sigPath)
		cmd.Env = env
		var out, diag bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diag
		e := cmd.Run()
		if (e == nil) != success {
			t.Fatalf("success=%t error=%v output=%s diagnostics=%s", success, e, &out, &diag)
		}
		if before != fingerprint() {
			t.Fatal("database changed")
		}
		for _, private := range []string{student, held, owner, courseID, c.ActorID, "private-student@example.test", "private-payment-ref", "finance/review-1", "finance/held-price"} {
			if strings.Contains(out.String()+diag.String(), private) {
				t.Fatal("private data exposed")
			}
		}
		var r FinancialTuitionReport
		if out.Len() > 0 {
			if e := json.Unmarshal(out.Bytes(), &r); e != nil {
				t.Fatal(e)
			}
			if r.PaymentEvidenceValidated || r.ObligationsVerified || r.TargetCompared || r.FinanciallyReconciled || r.TargetWritten || r.FullMigrationComplete {
				t.Fatal("false reconciliation claim")
			}
		}
		if success && !r.TuitionReviewValidated {
			t.Fatal("missing validation flag")
		}
		return r
	}
	write()
	run(false)
	grant := func() {
		tq(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='billing.payment.record' ON CONFLICT DO NOTHING`)
	}
	grant()
	r := run(true)
	if plan {
		testFinancialPlanCLI(t, c, created, binary, env, sp, tp, apply...)
		return
	}
	if r.Candidates != 1 || r.Held != 1 || r.OutstandingBalances != 1 || r.AllStudentTuitionValidated {
		t.Fatalf("wrong counts %+v", r)
	}
	run(true)
	tq(`UPDATE academy.courses SET tuition_amount_minor=30000 WHERE id=$1::uuid`, courseID)
	run(false)
	*c.Students[0].CatalogueAmountMinor = 30000
	write()
	run(false)
	c.Students[0].PriceBasis = "historical"
	c.Students[0].HistoricalPriceEvidenceRef = "finance/original-price"
	write()
	if r := run(true); r.HistoricalPrices != 1 {
		t.Fatal("historical price not retained")
	}
	*c.Students[0].TuitionAmountMinor = 30000
	c.Students[0].PriceBasis = "catalogue"
	c.Students[0].HistoricalPriceEvidenceRef = ""
	write()
	run(false)
	*c.Students[0].TuitionAmountMinor = 20000
	*c.Students[0].CatalogueAmountMinor = 20000
	tq(`UPDATE academy.courses SET tuition_amount_minor=20000 WHERE id=$1::uuid`, courseID)
	write()
	run(true)
	saved := c.Students[0].UserID
	c.Students[0].UserID = heldUser
	write()
	run(false)
	c.Students[0].UserID = saved
	wrongCourse := c.Students[0].CourseID
	c.Students[0].CourseID = uuid.NewString()
	write()
	run(false)
	c.Students[0].CourseID = wrongCourse
	sq(`INSERT INTO public.cohorts(id,name,status,created_at) VALUES(2,'Private other cohort','active',$1)`, created)
	sq(`UPDATE public.students SET cohort_id=2 WHERE id=$1`, student)
	refresh()
	write()
	run(false)
	sq(`UPDATE public.students SET cohort_id=1 WHERE id=$1`, student)
	refresh()
	write()
	run(true)
	sq(`UPDATE public.student_billing SET total_due=21000 WHERE student_id=$1`, student)
	write()
	run(false)
	refresh()
	write()
	run(false)
	sq(`UPDATE public.student_billing SET total_due=20000,billing_status='payment_locked' WHERE student_id=$1`, student)
	refresh()
	write()
	if r := run(true); r.InstallmentEvidenceRequired != 1 {
		t.Fatal("installment requirement omitted")
	}
	tq(`DELETE FROM auth.role_permissions WHERE permission_id=(SELECT id FROM auth.permissions WHERE permission_key='billing.payment.record')`)
	run(false)
	grant()
	tq(`UPDATE auth.users SET status='suspended' WHERE id=$1::uuid`, c.ActorID)
	run(false)
	tq(`UPDATE auth.users SET status='active' WHERE id=$1::uuid`, c.ActorID)
	heldDecision := c.Students[1]
	d := c.Students[0]
	d.SourceID = held
	d.UserID = heldUser
	c.Students[1] = d
	write()
	if r := run(true); !r.AllStudentTuitionValidated || r.Candidates != 2 || r.Held != 0 {
		t.Fatal("full coverage omitted")
	}
	c.Students[1] = heldDecision
	for i := range c.Students {
		c.Students[i] = billing.LegacyTuitionDecision{SourceID: c.Students[i].SourceID, Disposition: "hold", HoldReason: "historical_price_unresolved", EvidenceRef: "finance/held"}
	}
	write()
	if r := run(true); r.Candidates != 0 || r.Held != 2 || r.AllStudentTuitionValidated {
		t.Fatal("holds imply tuition completion")
	}
}
