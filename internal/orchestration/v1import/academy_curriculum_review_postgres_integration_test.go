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

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"

	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

func TestAcademyCurriculumReviewCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	ic := reviewConfig()
	ic.Version = 2
	ic.BatchSize = 1
	ic.SourceDatabase = source.Name()
	ic.TargetDatabase = target.Name()
	seedActor(t, tp, ic.ActorID)
	if _, err := tp.Exec(ctx, `INSERT INTO auth.permissions(permission_key,name) VALUES('academy.cohort.administer','Cohorts'),('academy.course.administer','Courses'),('academy.curriculum.review','Review'),('academy.curriculum.manage','Manage') ON CONFLICT DO NOTHING; INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key IN ('identity.legacy_import.apply','academy.cohort.administer','academy.course.administer','academy.curriculum.review') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, `INSERT INTO public.users(id,username,email,password_hash,first_name,last_name,created_at,role,is_first_login) VALUES('1','review-owner','owner@example.test','unused','Synthetic','Owner',$1,'instructor',true)`, ic.CutoverAt.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	i, err := InspectIdentity(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	ic.SourceSHA256 = i.SHA256
	if _, err := ApplyIdentity(ctx, signReview(t, ic), source.URL(), target.URL()); err != nil {
		t.Fatal(err)
	}
	owner := uuid.NewSHA1(uuid.MustParse(ic.Namespace), []byte("kybern-v1/identity/principal/v1\x00users\x001")).String()
	c := curriculumReviewConfig()
	c.Catalogue.ActorID = ic.ActorID
	c.Catalogue.SourceDatabase = source.Name()
	c.Catalogue.TargetDatabase = target.Name()
	c.Catalogue.Cohorts[0].Course.LeadInstructorID = owner
	c.Catalogue.Cohorts[0].Course.CurriculumAuthorID = owner
	c.Approvals[0].AuthorAssignmentRole = "lead"
	if _, err := sp.Exec(ctx, `TRUNCATE public.cohorts,public.cohort_weeks CASCADE`); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, `INSERT INTO public.cohorts(id,name,status,created_at) VALUES(1,'Private cohort','active',$1)`, c.Catalogue.Cohorts[0].Course.CreatedAt); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, `INSERT INTO public.cohort_weeks(id,cohort_id,week_number,title,materials,created_at,updated_at,transcript) VALUES(1,1,1,'Private week','[{"title":"Private guide","url":"https://example.test/guide"}]',$1,$1,'Private transcript')`, c.Catalogue.CutoverAt.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	snap, err := InspectAcademyCohorts(ctx, source.URL(), c.Catalogue.CutoverAt)
	if err != nil {
		t.Fatal(err)
	}
	c.Catalogue.SourceSHA256 = snap.Snapshot.SHA256
	content, err := InspectAcademyCurriculum(ctx, source.URL(), c.Catalogue.CutoverAt)
	if err != nil {
		t.Fatal(err)
	}
	c.CurriculumSHA256 = content.Snapshot.SHA256
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	path, sig := filepath.Join(dir, "review.json"), filepath.Join(dir, "review.sig")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	key, secret, _ := ed25519.GenerateKey(rand.Reader)
	env := []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "KYBERN_IMPORT_") && !strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") {
			env = append(env, v)
		}
	}
	env = append(env, "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(key), "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL="+target.URL()+"&default_transaction_read_only=on")
	fingerprint := func() string {
		t.Helper()
		result := ""
		for _, table := range []string{"academy.cohorts", "academy.courses", "academy.course_instructor_assignments", "academy.curriculum_versions", "academy.curriculum_reviews", "academy.curriculum_weeks", "academy.curriculum_materials", "auth.users", "auth.role_assignments", "shared.legacy_id_mappings", "shared.import_runs", "shared.outbox_events"} {
			var h string
			if err := tp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(row_to_json(t)::text,E'\n' ORDER BY row_to_json(t)::text),'')) FROM `+table+` t`).Scan(&h); err != nil {
				t.Fatal(err)
			}
			result += h
		}
		var h string
		if err := sp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(row_to_json(t)::text,E'\n' ORDER BY row_to_json(t)::text),'')) FROM public.cohort_weeks t`).Scan(&h); err != nil {
			t.Fatal(err)
		}
		return result + h
	}
	run := func(success bool) {
		t.Helper()
		raw, _ := json.Marshal(c)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sig, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(secret, raw))), 0600); err != nil {
			t.Fatal(err)
		}
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, "validate-academy-curriculum", path, sig)
		cmd.Env = env
		var out, diag bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diag
		err := cmd.Run()
		if (err == nil) != success {
			t.Fatalf("success %t error %v out %s diag %s", success, err, out.String(), diag.String())
		}
		if fingerprint() != before {
			t.Fatal("preflight wrote data")
		}
		for _, v := range []string{"Private week", "Private transcript", owner, c.Approvals[0].EvidenceRef} {
			if strings.Contains(out.String()+diag.String(), v) {
				t.Fatal("private input exposed")
			}
		}
		if success {
			var r AcademyCurriculumReviewReport
			if json.Unmarshal(out.Bytes(), &r) != nil || r.Status != "migration_approval_validated_read_only" || r.Cohorts != 1 || r.Weeks != 1 || !r.InstructorEligibilityVerified || !r.MigrationApprovalValidated || r.HistoricalApprovalReconstructed || r.ApprovalRecordWritten || r.TargetWritten || r.InstructorAccessGranted || r.FullMigrationComplete || r.TranscriptArchiveRows != 1 {
				t.Fatalf("report %s", out.String())
			}
		}
	}
	// A historical reference is not enough for a new migration-time assignment.
	run(false)
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='active',email_verified_at=now(),updated_at=now() WHERE id=$1::uuid`, owner); err != nil {
		t.Fatal(err)
	}
	run(false)
	role := uuid.NewString()
	if _, err := tp.Exec(ctx, `INSERT INTO auth.roles(id,role_key,name) VALUES($1::uuid,'test.instructor','Test instructor')`, role); err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT $1::uuid,id FROM auth.permissions WHERE permission_key='academy.curriculum.manage'`, role); err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Exec(ctx, `INSERT INTO auth.role_assignments(id,user_id,role_id,granted_at) VALUES($1::uuid,$2::uuid,$3::uuid,now()-interval '1 minute')`, uuid.NewString(), owner, role); err != nil {
		t.Fatal(err)
	}
	run(true)
	run(true)
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='suspended' WHERE id=$1::uuid`, owner); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='active' WHERE id=$1::uuid`, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Exec(ctx, `DELETE FROM auth.role_permissions WHERE permission_id=(SELECT id FROM auth.permissions WHERE permission_key='academy.curriculum.review')`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='academy.curriculum.review'`); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, `UPDATE public.cohort_weeks SET title='Changed week'`); err != nil {
		t.Fatal(err)
	}
	run(false)
	content, err = InspectAcademyCurriculum(ctx, source.URL(), c.Catalogue.CutoverAt)
	if err != nil {
		t.Fatal(err)
	}
	c.CurriculumSHA256 = content.Snapshot.SHA256
	run(true)
	if _, err := sp.Exec(ctx, `UPDATE public.cohort_weeks SET week_number=3`); err != nil {
		t.Fatal(err)
	}
	content, err = InspectAcademyCurriculum(ctx, source.URL(), c.Catalogue.CutoverAt)
	if err != nil {
		t.Fatal(err)
	}
	c.CurriculumSHA256 = content.Snapshot.SHA256
	run(false)
	// Recording is separate from preflight and requires a newly signed version 2.
	if _, err := sp.Exec(ctx, `UPDATE public.cohort_weeks SET week_number=1`); err != nil {
		t.Fatal(err)
	}
	content, err = InspectAcademyCurriculum(ctx, source.URL(), c.Catalogue.CutoverAt)
	if err != nil {
		t.Fatal(err)
	}
	c.CurriculumSHA256 = content.Snapshot.SHA256
	record := func(want string) {
		t.Helper()
		raw, _ := json.Marshal(c)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sig, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(secret, raw))), 0600); err != nil {
			t.Fatal(err)
		}
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, "record-academy-approval", path, sig)
		cmd.Env = append([]string{}, env...)
		for i, s := range cmd.Env {
			if strings.HasPrefix(s, "KYBERN_IMPORT_DATABASE_URL=") {
				cmd.Env[i] = "KYBERN_IMPORT_DATABASE_URL=" + target.URL()
			}
		}
		var out, diag bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diag
		err := cmd.Run()
		if (err == nil) != (want != "") {
			t.Fatalf("record %q: %v %s %s", want, err, out.String(), diag.String())
		}
		if before != fingerprint() {
			t.Fatal("recording changed operational state")
		}
		if want != "" {
			var r AcademyCurriculumReviewReport
			if json.Unmarshal(out.Bytes(), &r) != nil || r.Status != want || r.ApprovalRecordWritten != (want == "approval_recorded") || r.ApprovalRecordReplayed != (want == "approval_replayed") || r.TargetWritten != (want == "approval_recorded") || r.InstructorAccessGranted || r.FullMigrationComplete {
				t.Fatalf("record report %s", out.String())
			}
		}
	}
	record("")
	c.Version = 2
	record("")
	if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='academy.legacy_approval.record'`); err != nil {
		t.Fatal(err)
	}
	// A database write failure must leave no receipt behind.
	if _, err := tp.Exec(ctx, `CREATE FUNCTION academy.fail_test_approval() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic failure'; END $$; CREATE TRIGGER fail_test_approval BEFORE INSERT ON academy.migration_approvals FOR EACH ROW EXECUTE FUNCTION academy.fail_test_approval()`); err != nil {
		t.Fatal(err)
	}
	record("")
	var count int
	if err := tp.QueryRow(ctx, `SELECT count(*) FROM academy.migration_approvals`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial record %d %v", count, err)
	}
	if _, err := tp.Exec(ctx, `DROP TRIGGER fail_test_approval ON academy.migration_approvals; DROP FUNCTION academy.fail_test_approval()`); err != nil {
		t.Fatal(err)
	}
	record("approval_recorded")
	record("approval_replayed")
	var stored, storedSig, storedKey []byte
	if err := tp.QueryRow(ctx, `SELECT review_bytes,signature,review_key FROM academy.migration_approvals WHERE run_id=$1`, c.Catalogue.RunID).Scan(&stored, &storedSig, &storedKey); err != nil || !ed25519.Verify(storedKey, stored, storedSig) {
		t.Fatalf("stored evidence %v", err)
	}
	if _, err := tp.Exec(ctx, `UPDATE academy.migration_approvals SET review_bytes=review_bytes`); err == nil {
		t.Fatal("receipt mutated")
	}
	if _, err := tp.Exec(ctx, `DELETE FROM academy.migration_approvals`); err == nil {
		t.Fatal("receipt deleted")
	}
	original := c.Approvals[0].EvidenceRef
	c.Approvals[0].EvidenceRef = "migration/changed"
	record("")
	c.Approvals[0].EvidenceRef = original
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='suspended' WHERE id=$1`, owner); err != nil {
		t.Fatal(err)
	}
	record("")
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='active' WHERE id=$1`, owner); err != nil {
		t.Fatal(err)
	}
	if err := tp.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `LOCK TABLE auth.users IN ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		record("") // The bounded SHARE-lock wait must fail, not bypass eligibility locking.
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Two independent executable processes race to record a fresh run.
	c.Catalogue.RunID = uuid.NewString()
	raw, _ := json.Marshal(c)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sig, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(secret, raw))), 0600); err != nil {
		t.Fatal(err)
	}
	results := make(chan string, 2)
	beforeConcurrent := fingerprint()
	for n := 0; n < 2; n++ {
		go func() {
			cmd := exec.CommandContext(ctx, binary, "record-academy-approval", path, sig)
			cmd.Env = append([]string{}, env...)
			for i, s := range cmd.Env {
				if strings.HasPrefix(s, "KYBERN_IMPORT_DATABASE_URL=") {
					cmd.Env[i] = "KYBERN_IMPORT_DATABASE_URL=" + target.URL()
				}
			}
			out, err := cmd.CombinedOutput()
			if err != nil {
				results <- "failed"
				return
			}
			var r AcademyCurriculumReviewReport
			if json.Unmarshal(out, &r) != nil {
				results <- "invalid output"
				return
			}
			results <- r.Status
		}()
	}
	statuses := map[string]int{}
	statuses[<-results]++
	statuses[<-results]++
	if statuses["approval_recorded"] != 1 || statuses["approval_replayed"] != 1 || beforeConcurrent != fingerprint() {
		t.Fatalf("concurrent record: %v", statuses)
	}
	if err := tp.QueryRow(ctx, `SELECT count(*) FROM academy.migration_approvals`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("count %d %v", count, err)
	}
	// Reversible schema change, including populated metadata, leaves live data alone.
	before := fingerprint()
	engine, err := migration.New(target.URL(), migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if state, err := engine.Run(ctx, migration.Command{Direction: migration.DirectionDown, Steps: AcademyApplyTargetVersion - 38}); err != nil || state.Version != 38 {
		t.Fatalf("down %+v %v", state, err)
	}
	if before != fingerprint() {
		t.Fatal("down changed live records")
	}
	if state, err := engine.Run(ctx, migration.Command{Direction: migration.DirectionUp}); err != nil || state.Version != AcademyApplyTargetVersion {
		t.Fatalf("up %+v %v", state, err)
	}
}
