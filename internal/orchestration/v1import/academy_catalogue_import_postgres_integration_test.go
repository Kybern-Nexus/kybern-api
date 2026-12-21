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

	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

func TestAcademyCatalogueImportCommandAgainstPostgreSQL(t *testing.T) {
	t.Run("without_archive", func(t *testing.T) { testAcademyCatalogueImport(t, false) })
	t.Run("with_archive_proof", func(t *testing.T) { testAcademyCatalogueImport(t, true) })
	t.Run("with_deferred_history", func(t *testing.T) { testAcademyCatalogueImport(t, true, true) })
}

func testAcademyCatalogueImport(t *testing.T, withArchive bool, history ...bool) {
	withHistory := len(history) > 0 && history[0]
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	ic := reviewConfig()
	ic.Version = 2
	ic.BatchSize = 2
	ic.SourceRows = 2
	ic.SourceDatabase = source.Name()
	ic.TargetDatabase = target.Name()
	ref := SourcePrincipalRef{Table: "users", ID: "2"}
	ic.Principals = append(ic.Principals, PrincipalReview{Canonical: ref, Sources: []SourcePrincipalRef{ref}, RequirePasswordSetup: true})
	seedActor(t, tp, ic.ActorID)
	execSQL := func(sql string, args ...any) {
		t.Helper()
		if _, err := tp.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	sourceSQL := func(sql string, args ...any) {
		t.Helper()
		if _, err := sp.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	execSQL(`INSERT INTO auth.permissions(permission_key,name) VALUES('academy.cohort.administer','Cohorts'),('academy.course.administer','Courses'),('academy.curriculum.review','Review'),('academy.curriculum.manage','Manage') ON CONFLICT DO NOTHING; INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key IN ('identity.legacy_import.apply','academy.cohort.administer','academy.course.administer','academy.curriculum.review','academy.legacy_approval.record') ON CONFLICT DO NOTHING`)
	sourceSQL(`INSERT INTO public.users(id,username,email,password_hash,first_name,last_name,created_at,role,is_first_login) VALUES(1,'lead','lead@example.test','unused','Test','Lead',$1,'instructor',true),(2,'author','author@example.test','unused','Test','Author',$1,'instructor',true)`, ic.CutoverAt.Add(-48*time.Hour))
	i, e := InspectIdentity(ctx, source.URL())
	if e != nil {
		t.Fatal(e)
	}
	ic.SourceSHA256 = i.SHA256
	if _, e = ApplyIdentity(ctx, signReview(t, ic), source.URL(), target.URL()); e != nil {
		t.Fatal(e)
	}
	owner := func(id string) string {
		return uuid.NewSHA1(uuid.MustParse(ic.Namespace), []byte("kybern-v1/identity/principal/v1\x00users\x00"+id)).String()
	}
	execSQL(`UPDATE auth.users SET status='active',email_verified_at=now(),updated_at=now() WHERE id IN ($1::uuid,$2::uuid)`, owner("1"), owner("2"))
	role := uuid.NewString()
	execSQL(`INSERT INTO auth.roles(id,role_key,name) VALUES($1::uuid,'test.instructor','Test instructor')`, role)
	execSQL(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT $1::uuid,id FROM auth.permissions WHERE permission_key='academy.curriculum.manage'`, role)
	execSQL(`INSERT INTO auth.role_assignments(id,user_id,role_id,granted_at) VALUES($1::uuid,$2::uuid,$3::uuid,now()-interval '1 minute'),($4::uuid,$5::uuid,$3::uuid,now()-interval '1 minute')`, uuid.NewString(), owner("1"), role, uuid.NewString(), owner("2"))
	c := curriculumReviewConfig()
	c.Version = 2
	c.Catalogue.ActorID = ic.ActorID
	c.Catalogue.SourceDatabase = source.Name()
	c.Catalogue.TargetDatabase = target.Name()
	c.Catalogue.Cohorts[0].Course.LeadInstructorID = owner("1")
	c.Catalogue.Cohorts[0].Course.CurriculumAuthorID = owner("2")
	c.Catalogue.SourceRows = 2
	c.CurriculumRows = 2
	second := c.Catalogue.Cohorts[0]
	second.SourceID = "2"
	second.Code = "cohort-2"
	second.EndsAt = c.Catalogue.CutoverAt.Add(-time.Minute)
	second.CompletedAt = &second.EndsAt
	second.StatusChangedAt = second.EndsAt
	second.Course.CurriculumAuthorID = owner("1")
	c.Catalogue.Cohorts = append(c.Catalogue.Cohorts, second)
	a := c.Approvals[0]
	a.SourceID = "2"
	a.AuthorAssignmentRole = "lead"
	c.Approvals = append(c.Approvals, a)
	sourceSQL(`TRUNCATE public.cohorts,public.cohort_weeks CASCADE`)
	sourceSQL(`INSERT INTO public.cohorts(id,name,status,created_at) VALUES(1,'Private active','active',$1),(2,'Private graduated','graduated',$1)`, second.Course.CreatedAt)
	sourceSQL(`INSERT INTO public.cohort_weeks(id,cohort_id,week_number,title,materials,created_at,updated_at) VALUES(1,1,1,'Private week','[{"title":"Guide","url":"https://example.test/guide"}]',$1,$1),(2,2,1,'Old week','[]',NULL,NULL)`, c.Catalogue.CutoverAt.Add(-time.Hour))
	if withArchive {
		sourceSQL(`UPDATE public.cohorts SET telegram_chat_id='private-routing' WHERE id='1'; UPDATE public.cohort_weeks SET transcript=CASE WHEN id='1' THEN E'Private transcript —\nline two' ELSE '' END`)
	}
	if withHistory {
		sourceSQL(`UPDATE public.cohort_weeks SET recording_url=CASE WHEN id='1' THEN 'http://private.invalid/recording?token=restricted' ELSE '' END,assignment_instructions=CASE WHEN id='1' THEN E'Private instructions —\nline two' ELSE '' END,assignment_due_date=CASE WHEN id='1' THEN $1::timestamptz ELSE NULL END`, c.Catalogue.CutoverAt.Add(-time.Minute))
	}
	refresh := func() {
		t.Helper()
		s, e := InspectAcademyCohorts(ctx, source.URL(), c.Catalogue.CutoverAt)
		if e != nil {
			t.Fatal(e)
		}
		w, e := InspectAcademyCurriculum(ctx, source.URL(), c.Catalogue.CutoverAt)
		if e != nil {
			t.Fatal(e)
		}
		c.Catalogue.SourceSHA256 = s.Snapshot.SHA256
		c.CurriculumSHA256 = w.Snapshot.SHA256
	}
	refresh()
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	path := filepath.Join(dir, "review.json")
	sigPath := filepath.Join(dir, "review.sig")
	if out, e := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); e != nil {
		t.Fatalf("build %v %s", e, out)
	}
	key, secret, _ := ed25519.GenerateKey(rand.Reader)
	env := []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "KYBERN_IMPORT_") && !strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") {
			env = append(env, v)
		}
	}
	env = append(env, "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(key), "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL="+target.URL())
	write := func() {
		t.Helper()
		raw, _ := json.Marshal(c)
		if e := os.WriteFile(path, raw, 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(sigPath, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(secret, raw))), 0600); e != nil {
			t.Fatal(e)
		}
	}
	command := func(mode string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, binary, mode, path, sigPath)
		cmd.Env = env
		return cmd
	}
	run := func(mode string, success bool) AcademyCurriculumReviewReport {
		t.Helper()
		write()
		out, e := command(mode).CombinedOutput()
		if (e == nil) != success {
			t.Fatalf("%s success=%t: %v %s", mode, success, e, out)
		}
		if bytes.Contains(out, []byte("Private week")) || bytes.Contains(out, []byte("Private transcript")) || bytes.Contains(out, []byte("Private instructions")) || bytes.Contains(out, []byte("private.invalid")) || bytes.Contains(out, []byte("private-routing")) || bytes.Contains(out, []byte(owner("1"))) {
			t.Fatal("private output")
		}
		var r AcademyCurriculumReviewReport
		if e := json.NewDecoder(bytes.NewReader(out)).Decode(&r); success && e != nil {
			t.Fatalf("report %s", out)
		}
		return r
	}
	zero := func() {
		t.Helper()
		var n int
		if e := tp.QueryRow(ctx, `SELECT (SELECT count(*) FROM academy.cohorts)+(SELECT count(*) FROM academy.courses)+(SELECT count(*) FROM shared.import_runs WHERE id=$1::uuid)+(SELECT count(*) FROM shared.legacy_id_mappings WHERE created_by_run_id=$1::uuid)`, c.Catalogue.RunID).Scan(&n); e != nil || n != 0 {
			t.Fatalf("partial writes %d %v", n, e)
		}
	}
	// Version two is never write authorization; a version three without the
	// recorded matching review cannot grant access either.
	run("apply-academy-catalogue", false)
	c.Version = 3
	run("apply-academy-catalogue", false)
	zero()
	c.Version = 2
	run("record-academy-approval", true)
	c.Version = 3
	if withArchive {
		// Existing apply signatures still refuse archived fields.
		run("apply-academy-catalogue", false)
		zero()
		ac, encryptionKey, _, _ := archiveReviewFixture(t)
		ac.Config = c.Catalogue.Config
		ac.RunID = uuid.NewString()
		ac.Scope, ac.Version = AcademyArchiveScope, 1
		if withHistory {
			ac.Version = 2
			ac.ContentPolicy = DeferredAcademyHistoryPolicy
		}
		ac.CurriculumRows, ac.CurriculumSHA256 = c.CurriculumRows, c.CurriculumSHA256
		raw, _ := json.Marshal(ac)
		v, err := VerifyAcademyArchiveReview(raw, ed25519.Sign(secret, raw), key, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		archiveDir := privateArchiveDir(t)
		ar, err := ArchiveAcademy(ctx, v, source.URL()+"&default_transaction_read_only=on", target.URL(), archiveDir, encryptionKey)
		if err != nil {
			t.Fatal(err)
		}
		c.Version = 4
		if withHistory {
			c.Version = 5
			c.DeferredHistoryPolicy = DeferredAcademyHistoryPolicy
		}
		c.Archive = &AcademyArchiveProof{RunID: ac.RunID, SHA256: ar.SHA256}
		run("apply-academy-catalogue", false) // no directory or encryption key
		zero()
		env = append(env, "KYBERN_IMPORT_ARCHIVE_DIR="+archiveDir, "KYBERN_IMPORT_ARCHIVE_KEY="+base64.StdEncoding.EncodeToString(encryptionKey))
		artifact := filepath.Join(archiveDir, ac.RunID+".karchive")
		if err := os.Rename(artifact, artifact+".held"); err != nil {
			t.Fatal(err)
		}
		run("apply-academy-catalogue", false)
		zero()
		if err := os.Rename(artifact+".held", artifact); err != nil {
			t.Fatal(err)
		}
		digest := c.Archive.SHA256
		c.Archive.SHA256 = strings.Repeat("0", 64)
		run("apply-academy-catalogue", false)
		zero()
		c.Archive.SHA256 = digest
		// Even a key holder who re-encrypts and obtains a signature over a new
		// ciphertext checksum cannot replace a source transcript unnoticed.
		originalFile, err := os.ReadFile(artifact)
		if err != nil {
			t.Fatal(err)
		}
		plain, err := unsealArchive(encryptionKey, originalFile)
		if err != nil {
			t.Fatal(err)
		}
		var payload archivePayload
		if json.Unmarshal(plain, &payload) != nil {
			t.Fatal("invalid fixture archive")
		}
		payload.Records[1].Value = "forged transcript"
		forgedPlain, _ := json.Marshal(payload)
		forged, err := sealArchive(encryptionKey, forgedPlain)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(artifact, forged, 0600); err != nil {
			t.Fatal(err)
		}
		h := sha256.Sum256(forged)
		c.Archive.SHA256 = hex.EncodeToString(h[:])
		run("apply-academy-catalogue", false)
		zero()
		if err := os.WriteFile(artifact, originalFile, 0600); err != nil {
			t.Fatal(err)
		}
		c.Archive.SHA256 = digest
		if withHistory {
			// A renewed ciphertext proof cannot hide loss/substitution of the
			// newly preserved fields either. These are test-only corruptions.
			for _, field := range []string{"recording_url", "assignment_instructions", "assignment_due_date"} {
				var changed archivePayload
				if json.Unmarshal(plain, &changed) != nil {
					t.Fatal("bad test archive")
				}
				for i, record := range changed.Records {
					if record.Field == field {
						changed.Records = append(changed.Records[:i], changed.Records[i+1:]...)
						break
					}
				}
				body, _ := json.Marshal(changed)
				corrupted, err := sealArchive(encryptionKey, body)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(artifact, corrupted, 0600); err != nil {
					t.Fatal(err)
				}
				h := sha256.Sum256(corrupted)
				c.Archive.SHA256 = hex.EncodeToString(h[:])
				run("apply-academy-catalogue", false)
				zero()
			}
			if err := os.WriteFile(artifact, originalFile, 0600); err != nil {
				t.Fatal(err)
			}
			c.Archive.SHA256 = digest
		}
		// Still report and block session/assignment obligations before archive
		// consumption, even after signing the changed source snapshot.
		fields := []string{"recording_url", "assignment_instructions", "assignment_due_date"}
		if withHistory {
			fields = nil
		} // v3/v4 behavior is exercised by the older subtest.
		for _, field := range fields {
			value := "'https://example.test/recording'"
			if field == "assignment_due_date" {
				value = "'2020-01-01T00:00:00Z'"
			}
			sourceSQL("UPDATE public.cohort_weeks SET " + field + "=" + value + " WHERE id='1'")
			refresh()
			blocked := run("apply-academy-catalogue", false)
			if blocked.RecordingReviewRows+blocked.AssignmentReviewRows+blocked.DueDateReviewRows == 0 {
				t.Fatal("missing obligation report")
			}
			zero()
			sourceSQL("UPDATE public.cohort_weeks SET " + field + "=NULL WHERE id='1'")
			refresh()
		}
	}
	original := c.Catalogue.Cohorts[0].Course.Name
	c.Catalogue.Cohorts[0].Course.Name = "Unapproved"
	run("apply-academy-catalogue", false)
	c.Catalogue.Cohorts[0].Course.Name = original
	zero()
	execSQL(`UPDATE auth.users SET status='suspended' WHERE id=$1::uuid`, owner("2"))
	run("apply-academy-catalogue", false)
	zero()
	execSQL(`UPDATE auth.users SET status='active' WHERE id=$1::uuid`, owner("2"))
	// Exact source binding and fail-closed obligations both apply before writes.
	sourceSQL(`UPDATE public.cohort_weeks SET transcript='Restricted' WHERE id='1'`)
	run("apply-academy-catalogue", false)
	refresh()
	run("apply-academy-catalogue", false)
	zero()
	if withArchive {
		sourceSQL(`UPDATE public.cohort_weeks SET transcript=E'Private transcript —\nline two' WHERE id='1'`)
	} else {
		sourceSQL(`UPDATE public.cohort_weeks SET transcript=NULL WHERE id='1'`)
	}
	refresh()
	execSQL(`CREATE FUNCTION academy.fail_import_test() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected'; END $$; CREATE TRIGGER fail_import_test BEFORE INSERT ON academy.curriculum_materials FOR EACH ROW EXECUTE FUNCTION academy.fail_import_test()`)
	run("apply-academy-catalogue", false)
	zero()
	execSQL(`DROP TRIGGER fail_import_test ON academy.curriculum_materials; DROP FUNCTION academy.fail_import_test()`)
	// Two independent CLI processes contend for one atomic write; the other
	// must observe a completed receipt, never duplicate or partially adopt rows.
	write()
	cmd1, cmd2 := command("apply-academy-catalogue"), command("apply-academy-catalogue")
	var out1, out2 bytes.Buffer
	cmd1.Stdout = &out1
	cmd1.Stderr = &out1
	cmd2.Stdout = &out2
	cmd2.Stderr = &out2
	if e := cmd1.Start(); e != nil {
		t.Fatal(e)
	}
	if e := cmd2.Start(); e != nil {
		t.Fatal(e)
	}
	e1, e2 := cmd1.Wait(), cmd2.Wait()
	if e1 != nil || e2 != nil {
		t.Fatalf("concurrent %v %v: %s / %s", e1, e2, &out1, &out2)
	}
	var r1, r2 AcademyCurriculumReviewReport
	if json.Unmarshal(out1.Bytes(), &r1) != nil || json.Unmarshal(out2.Bytes(), &r2) != nil || r1.TargetWritten == r2.TargetWritten {
		t.Fatalf("not import+replay %s / %s", &out1, &out2)
	}
	if r1.ArchiveProofVerified != withArchive || r2.ArchiveProofVerified != withArchive {
		t.Fatal("wrong archive proof result")
	}
	if withHistory {
		for _, r := range []AcademyCurriculumReviewReport{r1, r2} {
			if r.DeferredHistoryFieldsPreserved != 5 || r.RecordingReviewRows != 1 || r.AssignmentReviewRows != 1 || r.DueDateReviewRows != 1 || r.LearningHistoryImported || r.FullMigrationComplete {
				t.Fatalf("false native history claim: %+v", r)
			}
		}
		var noHistory bool
		if err := tp.QueryRow(ctx, `SELECT (SELECT count(*) FROM academy.class_sessions)=0 AND (SELECT count(*) FROM academy.class_session_recordings)=0 AND (SELECT count(*) FROM academy.assignments)=0`).Scan(&noHistory); err != nil || !noHistory {
			t.Fatal("archive became native history", err)
		}
	}
	var valid bool
	if e := tp.QueryRow(ctx, `SELECT (SELECT count(*) FROM academy.cohorts)=2 AND (SELECT count(*) FROM academy.courses WHERE status='published')=1 AND (SELECT count(*) FROM academy.courses WHERE status='archived')=1 AND (SELECT count(*) FROM academy.course_instructor_assignments)=3 AND (SELECT count(*) FROM academy.curriculum_versions WHERE status='approved')=2 AND (SELECT count(*) FROM academy.curriculum_reviews)=2 AND (SELECT count(*) FROM academy.curriculum_weeks)=2 AND (SELECT count(*) FROM academy.curriculum_materials)=1 AND (SELECT count(*) FROM shared.legacy_id_mappings WHERE created_by_run_id=$1::uuid)=8 AND (SELECT count(*) FROM shared.outbox_events)=0`, c.Catalogue.RunID).Scan(&valid); e != nil || !valid {
		t.Fatalf("graph invariant %v %t", e, valid)
	}
	var created, updated time.Time
	if e := tp.QueryRow(ctx, `SELECT created_at,updated_at FROM academy.curriculum_weeks WHERE title='Old week'`).Scan(&created, &updated); e != nil || !created.Equal(second.Course.CreatedAt) || !updated.Equal(created) {
		t.Fatalf("fallback timestamp %v %s %s", e, created, updated)
	}
	// Later operations survive replay: course edits, assistant revocation and
	// account suspension are not migration drift to repair.
	execSQL(`UPDATE academy.courses SET description='Operational edit'; UPDATE academy.course_instructor_assignments SET revoked_at=now(),revoked_by_user_id=assigned_by_user_id,revocation_reason='Operational revocation' WHERE role='assistant'`)
	execSQL(`UPDATE auth.users SET status='suspended' WHERE id=$1::uuid`, owner("2"))
	r := run("apply-academy-catalogue", true)
	if r.TargetWritten || r.InstructorAccessGranted || r.FullMigrationComplete || r.Status != "catalogue_replayed" {
		t.Fatalf("replay %+v", r)
	}
	if e := tp.QueryRow(ctx, `SELECT (SELECT count(*) FROM academy.courses WHERE description='Operational edit')=2 AND EXISTS(SELECT 1 FROM academy.course_instructor_assignments WHERE role='assistant' AND revoked_at IS NOT NULL)`).Scan(&valid); e != nil || !valid {
		t.Fatal("replay restored operational state")
	}
	// Current actor authority is still required even for replay.
	execSQL(`DELETE FROM auth.role_permissions WHERE role_id=(SELECT id FROM auth.roles WHERE role_key='migration.reviewer') AND permission_id=(SELECT id FROM auth.permissions WHERE permission_key='academy.course.administer')`)
	run("apply-academy-catalogue", false)
}
