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

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

func TestAcademyEnrollmentReviewCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	c := enrollmentReviewConfig()
	c.SourceRows = 2
	c.SourceDatabase = source.Name()
	c.TargetDatabase = target.Name()
	student, held := c.Students[0].SourceID, uuid.NewString()
	c.Students = append(c.Students, AcademyEnrollmentDecision{SourceID: held, EvidenceRef: "migration/held-1", Disposition: "hold", HoldReason: "source_state_unresolved"})
	seedActor(t, tp, c.ActorID)
	sourceSQL := func(q string, args ...any) {
		t.Helper()
		if _, e := sp.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	targetSQL := func(q string, args ...any) {
		t.Helper()
		if _, e := tp.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	targetSQL(`INSERT INTO auth.permissions(permission_key,name) VALUES('academy.cohort.administer','Cohorts'),('academy.course.administer','Courses'),('academy.curriculum.review','Review'),('academy.curriculum.manage','Manage'),('academy.enrollment.administer','Enrollments') ON CONFLICT DO NOTHING`)
	targetSQL(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key IN ('identity.legacy_import.apply','academy.cohort.administer','academy.course.administer','academy.curriculum.review','academy.legacy_approval.record') ON CONFLICT DO NOTHING`)
	cat := curriculumReviewConfig()
	cat.Version = 2
	cat.Catalogue.ActorID = c.ActorID
	cat.Catalogue.SourceDatabase = source.Name()
	cat.Catalogue.TargetDatabase = target.Name()
	created := cat.Catalogue.Cohorts[0].Course.CreatedAt
	sourceSQL(`TRUNCATE public.cohorts,public.students,public.cohort_weeks CASCADE`)
	sourceSQL(`INSERT INTO public.cohorts(id,name,status,created_at) VALUES(1,'Private cohort','active',$1)`, created)
	sourceSQL(`INSERT INTO public.users(id,username,email,password_hash,first_name,last_name,created_at,role,is_first_login) VALUES(1,'owner','private-owner@example.test','unused','Private','Owner',$1,'instructor',true)`, created)
	sourceSQL(`INSERT INTO public.students(id,username,first_name,last_name,email,password_hash,cohort_id,status,created_at,is_manually_locked) VALUES($1,'student','Private','Student','private-student@example.test','unused',1,'active',$3,false),($2,'held','Private','Held','private-held@example.test','unused',1,'probation',$3,false)`, student, held, created)
	sourceSQL(`INSERT INTO public.cohort_weeks(id,cohort_id,week_number,title,materials,created_at,updated_at) VALUES(1,1,1,'Private week','[]',$1,$1)`, created)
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
	targetSQL(`UPDATE auth.users SET status='active',email_verified_at=now(),updated_at=now() WHERE id=$1::uuid`, owner)
	role := uuid.NewString()
	targetSQL(`INSERT INTO auth.roles(id,role_key,name) VALUES($1::uuid,'test.owner','Owner')`, role)
	targetSQL(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT $1::uuid,id FROM auth.permissions WHERE permission_key='academy.curriculum.manage'`, role)
	targetSQL(`INSERT INTO auth.role_assignments(id,user_id,role_id,granted_at) VALUES($1::uuid,$2::uuid,$3::uuid,now()-interval '1 minute')`, uuid.NewString(), owner, role)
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
	verifyCatalogue := func() VerifiedAcademyCurriculumReview {
		t.Helper()
		raw, _ := json.Marshal(cat)
		v, e := VerifyAcademyCurriculumReview(raw, ed25519.Sign(priv, raw), pub, time.Now())
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	if _, e = RecordAcademyApproval(ctx, verifyCatalogue(), source.URL(), target.URL()); e != nil {
		t.Fatal(e)
	}
	cat.Version = 3
	if _, e = ApplyAcademyCatalogue(ctx, verifyCatalogue(), source.URL(), target.URL()); e != nil {
		t.Fatal(e)
	}
	c.Students[0].CourseID = lookup("cohorts", "1", "academy.courses")
	refresh := func() {
		t.Helper()
		s, e := InspectAcademyEnrollments(ctx, source.URL(), c.CutoverAt)
		if e != nil {
			t.Fatal(e)
		}
		c.SourceSHA256 = s.Snapshot.SHA256
	}
	refresh()
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	path, sigPath := filepath.Join(dir, "review.json"), filepath.Join(dir, "review.sig")
	if out, e := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); e != nil {
		t.Fatalf("build: %v %s", e, out)
	}
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "KYBERN_IMPORT_") && !strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") {
			env = append(env, v)
		}
	}
	env = append(env, "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(pub), "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL="+target.URL()+"&default_transaction_read_only=on")
	fingerprint := func() string {
		t.Helper()
		var a, b string
		if e := sp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(s)::text v FROM public.students s UNION ALL SELECT row_to_json(b)::text FROM public.student_billing b UNION ALL SELECT row_to_json(p)::text FROM public.payment_history p) s`).Scan(&a); e != nil {
			t.Fatal(e)
		}
		if e := tp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(a)::text v FROM academy.applications a UNION ALL SELECT row_to_json(e)::text FROM academy.enrollments e UNION ALL SELECT row_to_json(s)::text FROM academy.seat_reservations s UNION ALL SELECT row_to_json(u)::text FROM auth.users u UNION ALL SELECT row_to_json(r)::text FROM auth.role_assignments r UNION ALL SELECT row_to_json(m)::text FROM shared.legacy_id_mappings m UNION ALL SELECT row_to_json(r)::text FROM shared.import_runs r UNION ALL SELECT row_to_json(o)::text FROM shared.outbox_events o) s`).Scan(&b); e != nil {
			t.Fatal(e)
		}
		return a + b
	}
	run := func(success bool) AcademyEnrollmentReviewReport {
		t.Helper()
		raw, _ := json.Marshal(c)
		if e := os.WriteFile(path, raw, 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(sigPath, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))), 0600); e != nil {
			t.Fatal(e)
		}
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, "validate-academy-enrollments", path, sigPath)
		cmd.Env = env
		var out, diagnostics bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diagnostics
		e := cmd.Run()
		if (e == nil) != success {
			t.Fatalf("success=%t err=%v out=%s diagnostics=%s", success, e, &out, &diagnostics)
		}
		if before != fingerprint() {
			t.Fatal("source/target changed")
		}
		for _, secret := range []string{student, held, c.ActorID, c.Students[0].UserID, "Private", "private-student@example.test", "migration/student-1"} {
			if secret != "" && strings.Contains(out.String()+diagnostics.String(), secret) {
				t.Fatal("private output")
			}
		}
		var r AcademyEnrollmentReviewReport
		if success {
			if e := json.Unmarshal(out.Bytes(), &r); e != nil {
				t.Fatal(e)
			}
		}
		return r
	}
	run(false) // No enrollment administration authority yet.
	targetSQL(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='academy.enrollment.administer'`)
	r := run(true)
	if !r.ReviewValidated || r.Students != 2 || r.Candidates != 1 || r.Held != 1 || r.Active != 1 || r.FinancialReviewRequired != 1 || r.IdentityActivationEligible != 0 || r.EnrollmentImportReady || r.BillingReconciled || r.StudentRolesAssigned || r.TargetWritten || r.FullMigrationComplete {
		t.Fatalf("bad report %+v", r)
	}
	run(true)
	if r.LifecycleEvidenceReviewed != 0 {
		t.Fatal("v1 gained lifecycle evidence")
	}
	c.Version = 2
	c.Students[0].CohortID = lookup("cohorts", "1", "academy.cohorts")
	c.Students[0].Lifecycle = reviewedLifecycle(created)
	if r = run(true); r.LifecycleEvidenceReviewed != 1 || r.EnrollmentImportReady || r.BillingReconciled || r.TargetWritten {
		t.Fatal("incorrect lifecycle readiness")
	}
	run(true)
	original := c.Students[0]
	c.Students[0].CohortID = uuid.NewString()
	run(false)
	c.Students[0] = original
	c.Students[0].Lifecycle = nil
	run(false)
	c.Students[0] = original
	c.Students[0].UserID = owner
	run(false)
	c.Students[0] = original
	c.Students[0].CourseID = uuid.NewString()
	run(false)
	c.Students[0] = original
	c.Students[1].SourceID = uuid.NewString()
	run(false)
	c.Students[1].SourceID = held
	sourceSQL(`UPDATE public.students SET is_manually_locked=true WHERE id=$1`, student)
	run(false)
	refresh()
	run(false)
	c.Students[0].Status = academy.EnrollmentStatusSuspended
	c.Students[0].Lifecycle = reviewedLifecycle(created)
	suspendedAt := created.Add(time.Second)
	c.Students[0].Lifecycle.SuspendedAt = &suspendedAt
	c.Students[0].Lifecycle.ReasonCode = "historical_administrative_suspension"
	if r = run(true); r.Suspended != 1 {
		t.Fatal("manual lock omitted")
	}
	sourceSQL(`UPDATE public.students SET status='probation' WHERE id=$1`, student)
	refresh()
	run(false)
	c.Students[0] = AcademyEnrollmentDecision{SourceID: student, EvidenceRef: "migration/hold-2", Disposition: "hold", HoldReason: "source_state_unresolved"}
	if r = run(true); r.Held != 2 || r.Candidates != 0 || r.EnrollmentImportReady {
		t.Fatal("held review falsely ready")
	}
	c.Students[0] = original
	sourceSQL(`UPDATE public.students SET status='active',is_manually_locked=false WHERE id=$1`, student)
	refresh()
	targetSQL(`UPDATE auth.users SET status='active',email_verified_at=now(),updated_at=now() WHERE id=$1::uuid`, original.UserID)
	if r = run(true); r.IdentityActivationEligible != 1 {
		t.Fatal("eligibility state omitted")
	}
	targetSQL(`UPDATE auth.users SET status='suspended',updated_at=now() WHERE id=$1::uuid`, original.UserID)
	if r = run(true); r.IdentityActivationEligible != 0 {
		t.Fatal("suspension ignored")
	}
	targetSQL(`DELETE FROM auth.role_permissions WHERE permission_id IN (SELECT id FROM auth.permissions WHERE permission_key='academy.enrollment.administer')`)
	run(false)
}
