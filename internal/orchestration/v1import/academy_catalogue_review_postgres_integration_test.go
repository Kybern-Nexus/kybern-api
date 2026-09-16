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
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

func TestAcademyCatalogueReviewCommandAgainstPostgreSQL(t *testing.T) {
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
	grant := func() {
		t.Helper()
		if _, err := tp.Exec(ctx, `INSERT INTO auth.permissions(permission_key,name) VALUES('academy.cohort.administer','Administer cohorts'),('academy.course.administer','Administer courses') ON CONFLICT DO NOTHING`); err != nil {
			t.Fatal(err)
		}
		if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key IN ('identity.legacy_import.apply','academy.cohort.administer','academy.course.administer') ON CONFLICT DO NOTHING`); err != nil {
			t.Fatal(err)
		}
	}
	grant()
	if _, err := sp.Exec(ctx, `INSERT INTO public.users(id,username,email,password_hash,first_name,last_name,created_at,role,is_first_login) VALUES('1','catalogue-owner','catalogue-owner@example.test','unused','Synthetic','Owner',$1,'instructor',true)`, ic.CutoverAt.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	is, err := InspectIdentity(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	ic.SourceSHA256 = is.SHA256
	if _, err := ApplyIdentity(ctx, signReview(t, ic), source.URL(), target.URL()); err != nil {
		t.Fatal(err)
	}
	owner := uuid.NewSHA1(uuid.MustParse(ic.Namespace), []byte("kybern-v1/identity/principal/v1\x00users\x001")).String()
	c := catalogueConfig()
	c.ActorID = ic.ActorID
	c.SourceDatabase = source.Name()
	c.TargetDatabase = target.Name()
	c.Cohorts[0].Course.LeadInstructorID = owner
	c.Cohorts[0].Course.CurriculumAuthorID = owner
	// All source modifications here are fixture setup in an automatically
	// created test database, not changes to the actual V1 source.
	if _, err := sp.Exec(ctx, `TRUNCATE public.cohorts CASCADE`); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, `INSERT INTO public.cohorts(id,name,status,created_at,telegram_chat_id) VALUES('1','Private Cohort','active',$1,'private-routing')`, c.Cohorts[0].Course.CreatedAt); err != nil {
		t.Fatal(err)
	}
	snap, err := InspectAcademyCohorts(ctx, source.URL(), c.CutoverAt)
	if err != nil {
		t.Fatal(err)
	}
	c.SourceSHA256 = snap.Snapshot.SHA256
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	path, sig := filepath.Join(dir, "review.json"), filepath.Join(dir, "review.sig")
	env := []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "KYBERN_IMPORT_") && !strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") {
			env = append(env, v)
		}
	}
	env = append(env, "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(public), "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL="+target.URL()+"&default_transaction_read_only=on")
	fingerprint := func(pool *database.Pool, tables ...string) string {
		t.Helper()
		s := ""
		for _, table := range tables {
			var h string
			if err := pool.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(row_to_json(t)::text,E'\n' ORDER BY row_to_json(t)::text),'')) FROM `+table+` t`).Scan(&h); err != nil {
				t.Fatal(err)
			}
			s += h
		}
		return s
	}
	tables := []string{"academy.cohorts", "academy.courses", "academy.course_instructor_assignments", "academy.curriculum_versions", "auth.users", "auth.credentials", "auth.role_assignments", "shared.legacy_id_mappings", "shared.import_runs", "shared.outbox_events"}
	run := func(success bool) {
		t.Helper()
		raw, _ := json.Marshal(c)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sig, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(private, raw))), 0600); err != nil {
			t.Fatal(err)
		}
		before := fingerprint(tp, tables...)
		beforeSource := fingerprint(sp, "public.cohorts")
		cmd := exec.CommandContext(ctx, binary, "validate-academy-catalogue", path, sig)
		cmd.Env = env
		var out, diagnostics bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diagnostics
		err := cmd.Run()
		if (err == nil) != success {
			t.Fatalf("success %t err %v out %s errors %s", success, err, out.String(), diagnostics.String())
		}
		if fingerprint(tp, tables...) != before || fingerprint(sp, "public.cohorts") != beforeSource {
			t.Fatal("preflight wrote data")
		}
		for _, secret := range []string{"Private Cohort", "private-routing", owner, c.Cohorts[0].EvidenceRef} {
			if strings.Contains(out.String()+diagnostics.String(), secret) {
				t.Fatal("source/review information exposed")
			}
		}
		if success {
			var r AcademyCatalogueReport
			if json.Unmarshal(out.Bytes(), &r) != nil || r.Status != "configuration_validated_read_only" || r.Cohorts != 1 || r.CourseConfigurations != 1 || r.InstructorAccessVerified || r.TargetWritten || r.FullMigrationComplete || !r.CurriculumReviewRequired {
				t.Fatalf("report: %s", out.String())
			}
		}
	}
	run(true)
	run(true)
	c.Cohorts[0].Capacity = 0
	run(false)
	c.Cohorts[0].Capacity = 40
	c.Cohorts[0].Course.TuitionAmountMinor = nil
	run(false)
	fee := int64(50000000)
	c.Cohorts[0].Course.TuitionAmountMinor = &fee
	c.Cohorts[0].Course.LeadInstructorID = uuid.NewString()
	run(false)
	c.Cohorts[0].Course.LeadInstructorID = owner
	if _, err := tp.Exec(ctx, `DELETE FROM auth.role_permissions WHERE permission_id=(SELECT id FROM auth.permissions WHERE permission_key='academy.course.administer')`); err != nil {
		t.Fatal(err)
	}
	run(false)
	grant()
	c.Cohorts[0].SourceID = "2"
	run(false)
	c.Cohorts[0].SourceID = "1"
	if _, err := sp.Exec(ctx, `UPDATE public.cohorts SET telegram_chat_id='changed-routing'`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := sp.Exec(ctx, `UPDATE public.cohorts SET telegram_chat_id='private-routing'`); err != nil {
		t.Fatal(err)
	}
	c.TargetDatabase = "kybern_rehearsal_wrong"
	run(false)
	c.TargetDatabase = target.Name()
	// Existing catalogue data must block rather than be adopted.
	id, name, status := "1", "Private Cohort", "active"
	created := c.Cohorts[0].Course.CreatedAt
	p, err := c.candidate(c.Cohorts[0], legacyCohort{ID: &id, Name: &name, Status: &status, CreatedAt: &created})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := academy.NewPostgreSQLAdministrationStore(tp).CreateCohort(ctx, p.cohort, academy.UserID(c.ActorID)); err != nil {
		t.Fatal(err)
	}
	run(false)
	// A mapping reservation also blocks even when its proposed target is absent.
	c.Cohorts[0].Code = "different-code"
	c.Namespace = uuid.NewString()
	if err := tp.WithinTransaction(ctx, func(tx database.Transaction) error {
		_, err := migration.NewLegacyIDRepository(tx).Resolve(ctx, migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: "cohorts", SourceID: "1", TargetEntity: "academy.cohorts"}, TargetID: uuid.NewString(), Method: migration.LegacyIDMappingGenerated, CreatedByRunID: c.RunID})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	run(false)
}
