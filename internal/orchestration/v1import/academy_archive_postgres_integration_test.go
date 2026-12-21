package v1import

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestAcademyArchiveCommandAgainstPostgreSQL(t *testing.T) {
	t.Run("v1", func(t *testing.T) { testAcademyArchiveCommand(t, false) })
	t.Run("v2_history", func(t *testing.T) { testAcademyArchiveCommand(t, true) })
}

func testAcademyArchiveCommand(t *testing.T, withHistory bool) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	c, key, pub, priv := archiveReviewFixture(t)
	if withHistory {
		c.Version = 2
		c.ContentPolicy = DeferredAcademyHistoryPolicy
	}
	c.SourceDatabase = source.Name()
	c.TargetDatabase = target.Name()
	c.CurriculumRows = 2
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
	sourceSQL(`TRUNCATE public.cohorts,public.cohort_weeks CASCADE`)
	sourceSQL(`INSERT INTO public.cohorts(id,name,status,created_at,telegram_chat_id) VALUES('1','Private cohort','active',$1,'private-routing')`, c.CutoverAt.Add(-time.Hour))
	sourceSQL(`INSERT INTO public.cohort_weeks(id,cohort_id,week_number,title,materials,created_at,updated_at,transcript,assignment_instructions) VALUES('1','1','1','Not archived title','[]',$1,$1,'Private transcript with unicode — and newline
preserved','Do not archive assignment text'),('2','1','2','Another title','[]',$1,$1,'',NULL)`, c.CutoverAt.Add(-time.Minute))
	if withHistory {
		sourceSQL(`UPDATE public.cohort_weeks SET recording_url='http://private.invalid/recording?token=restricted',assignment_due_date=$1 WHERE id='1'`, c.CutoverAt.Add(time.Hour))
	}
	s, e := InspectAcademyCohorts(ctx, source.URL(), c.CutoverAt)
	if e != nil {
		t.Fatal(e)
	}
	c.SourceSHA256 = s.Snapshot.SHA256
	w, e := InspectAcademyCurriculum(ctx, source.URL(), c.CutoverAt)
	if e != nil {
		t.Fatal(e)
	}
	c.CurriculumSHA256 = w.Snapshot.SHA256
	dir := privateArchiveDir(t)
	build := t.TempDir()
	binary := filepath.Join(build, "import-v1")
	review := filepath.Join(build, "review.json")
	signature := filepath.Join(build, "review.sig")
	if out, e := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); e != nil {
		t.Fatalf("build %v %s", e, out)
	}
	env := []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "KYBERN_IMPORT_") && !strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") {
			env = append(env, v)
		}
	}
	env = append(env, "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(pub), "KYBERN_IMPORT_ARCHIVE_KEY="+base64.StdEncoding.EncodeToString(key), "KYBERN_IMPORT_ARCHIVE_DIR="+dir, "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL="+target.URL())
	fingerprint := func() string {
		t.Helper()
		result := ""
		for _, table := range []string{"auth.users", "auth.role_permissions", "auth.role_assignments", "academy.cohorts", "academy.courses", "academy.migration_approvals", "shared.legacy_id_mappings", "shared.import_runs", "shared.outbox_events"} {
			var h string
			if e := tp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(row_to_json(t)::text,E'\n' ORDER BY row_to_json(t)::text),'')) FROM `+table+` t`).Scan(&h); e != nil {
				t.Fatal(e)
			}
			result += h
		}
		return result
	}
	run := func(mode string, success bool) AcademyArchiveReport {
		t.Helper()
		raw, _ := json.Marshal(c)
		if e := os.WriteFile(review, raw, 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(signature, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))), 0600); e != nil {
			t.Fatal(e)
		}
		args := []string{mode, c.RunID}
		if mode == "archive-academy" {
			args = []string{mode, review, signature}
		}
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Env = env
		out, e := cmd.CombinedOutput()
		if (e == nil) != success {
			t.Fatalf("%s success=%t %v %s", mode, success, e, out)
		}
		if before != fingerprint() {
			t.Fatal("archive command mutated target")
		}
		for _, secret := range []string{"Private transcript", "private-routing", "Do not archive assignment", "private.invalid", c.ActorID, base64.StdEncoding.EncodeToString(key)} {
			if bytes.Contains(out, []byte(secret)) {
				t.Fatal("sensitive output")
			}
		}
		var r AcademyArchiveReport
		if success && json.Unmarshal(out, &r) != nil {
			t.Fatal("invalid report")
		}
		return r
	}
	// Source materialization is read-only in the real subprocess; export must
	// additionally have current explicitly provisioned migration authority.
	run("archive-academy", false)
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatal("unauthorized file write")
	}
	targetSQL(`INSERT INTO auth.permissions(permission_key,name) VALUES('academy.cohort.administer','Cohorts'),('academy.course.administer','Courses'),('academy.curriculum.review','Review') ON CONFLICT DO NOTHING; INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key IN ('identity.legacy_import.apply','academy.cohort.administer','academy.course.administer','academy.curriculum.review','academy.legacy_approval.record') ON CONFLICT DO NOTHING`)
	r := run("archive-academy", true)
	if r.Status != "archive_written" || !r.ArchiveWritten || r.RoutingRows != 1 || r.TranscriptRows != 2 || r.TargetWritten || r.FullMigrationComplete || !r.DeleteAt.Equal(c.CreatedAt.Add(180*24*time.Hour)) {
		t.Fatalf("report %+v", r)
	}
	if withHistory && (r.RecordingRows != 1 || r.AssignmentRows != 1 || r.DueDateRows != 1) {
		t.Fatalf("wrong deferred counts: %+v", r)
	}
	path := filepath.Join(dir, c.RunID+".karchive")
	encrypted, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	plain, e := unsealArchive(key, encrypted)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Contains(plain, []byte("Private transcript")) || !bytes.Contains(plain, []byte("private-routing")) || bytes.Contains(plain, []byte("Not archived title")) || bytes.Contains(plain, []byte("Do not archive assignment")) != withHistory || bytes.Contains(plain, []byte("private.invalid")) != withHistory {
		t.Fatal("incorrect field allow-list")
	}
	clear(plain)
	r = run("archive-academy", true)
	if r.ArchiveWritten || r.Status != "archive_replayed" {
		t.Fatal("replay wrote again")
	}
	r = run("verify-academy-archive", true)
	if !r.ArchiveMaterialized || r.RetentionDays != 180 {
		t.Fatal("verification failed")
	}
	run("purge-academy-archive", false)
	// Changing signed retention or source cannot overwrite the first export.
	c.RetentionDays = 181
	run("archive-academy", false)
	c.RetentionDays = 180
	sourceSQL(`UPDATE public.cohort_weeks SET transcript='Changed source' WHERE id='1'`)
	run("archive-academy", false)
	targetSQL(`UPDATE auth.users SET status='suspended' WHERE id=$1::uuid`, c.ActorID)
	sourceSQL(`UPDATE public.cohort_weeks SET transcript='Private transcript with unicode — and newline
preserved' WHERE id='1'`)
	run("archive-academy", false)
	unchanged, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(encrypted, unchanged) {
		t.Fatal("blocked export changed archive")
	}
}
