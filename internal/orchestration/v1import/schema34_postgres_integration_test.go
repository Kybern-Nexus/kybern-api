package v1import

import (
	"errors"
	"testing"
	"time"
)

func TestSchema34SourcePinAgainstPostgreSQL(t *testing.T) {
	source := newSourceFixture(t)
	ctx := t.Context()
	pool := source.OpenPool(t)
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	legacy, err := Inspect(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	cutoff := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	legacyAssignments, err := InspectAcademyAssignments(ctx, source.URL(), cutoff)
	if err != nil {
		t.Fatal(err)
	}
	exec(`ALTER TABLE public.capstone_projects
		ALTER COLUMN architecture_diagram_url TYPE text,
		ALTER COLUMN live_demo_url TYPE text, ALTER COLUMN repo_url TYPE text,
		ADD COLUMN student_comment text, ADD COLUMN updated_at timestamptz;
		ALTER TABLE public.students ALTER COLUMN linkedin_url TYPE text, ALTER COLUMN github_url TYPE text;
		ALTER TABLE public.alumni_profiles ALTER COLUMN linkedin_url TYPE text, ALTER COLUMN github_url TYPE text;
		UPDATE public.schema_migrations SET version=34`)
	current, err := Inspect(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	currentAssignments, err := InspectAcademyAssignments(ctx, source.URL(), cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if currentAssignments.Snapshot.SHA256 == legacyAssignments.Snapshot.SHA256 {
		t.Fatal("schema-34 assignment digest must differ even for identical input rows")
	}
	c := validConfig()
	if !legacy.matchesPin(c) || current.matchesPin(c) || current.SHA256 != legacy.SHA256 {
		t.Fatal("identical content digest must not authorize a different source revision")
	}
	pin := productionSourceManifest()
	c.SourceCommit, c.MigrationTree, c.SourceDatabase = pin.Commit, pin.MigrationTree, current.Database
	c.SourceRows, c.SourceSHA256 = current.Rows, current.SHA256
	if !current.matchesPin(c) {
		t.Fatal("schema-34 pin was not reported")
	}
	original := c
	original.SourceCommit, original.MigrationTree = legacy.SourceCommit, legacy.MigrationTree
	if _, err := Run(ctx, signConfig(t, original), source.URL(), "", false); !errors.Is(err, ErrSource) {
		t.Fatalf("schema-32 signature crossed the live source pin check: %v", err)
	}
	if _, err := Run(ctx, signConfig(t, c), source.URL(), "", false); !errors.Is(err, ErrTarget) {
		t.Fatalf("correct pin did not reach the target guard: %v", err)
	}
	c.MigrationTree = legacy.MigrationTree
	if c.validate(original.ExpiresAt.Add(-1)) == nil {
		t.Fatal("accepted a mixed commit and migration tree")
	}
	exec(`INSERT INTO public.cohorts(id,name,status) SELECT '1','Schema 34 fixture','active'
		WHERE NOT EXISTS (SELECT FROM public.cohorts WHERE id::text='1');
		INSERT INTO public.students(id,username,first_name,last_name,email,password_hash,cohort_id,status)
		VALUES('10000000-0000-4000-8000-000000000001','fixture','Fixture','Learner','schema34@example.test','disabled',1,'active');
		INSERT INTO public.capstone_projects(id,student_id,project_title,description,status,created_at,student_comment,updated_at)
		VALUES(1,'10000000-0000-4000-8000-000000000001','Fixture capstone','Fixture','pending','2026-01-01T00:00:00Z','redacted fixture comment','2026-01-02T00:00:00Z')`)
	one, err := InspectCapstoneHistory(ctx, source.URL())
	if err != nil || one.StudentCommentRows != 1 || one.SourceUpdatedRows != 1 {
		t.Fatalf("schema-34 extension evidence missing: %v", err)
	}
	exec(`UPDATE public.capstone_projects SET student_comment='different redacted fixture comment'`)
	two, err := InspectCapstoneHistory(ctx, source.URL())
	if err != nil || one.Snapshot.SHA256 == two.Snapshot.SHA256 {
		t.Fatal("capstone comment was not bound to the snapshot")
	}
	exec(`UPDATE public.capstone_projects SET updated_at='2026-01-03T00:00:00Z'`)
	three, err := InspectCapstoneHistory(ctx, source.URL())
	if err != nil || two.Snapshot.SHA256 == three.Snapshot.SHA256 {
		t.Fatal("capstone timestamp was not bound to the snapshot")
	}
	exec(`ALTER TABLE public.capstone_projects ALTER COLUMN student_comment TYPE varchar(255)`)
	if _, err := Inspect(ctx, source.URL()); !errors.Is(err, ErrSource) {
		t.Fatal("incorrect schema-34 column type accepted", err)
	}
	exec(`ALTER TABLE public.capstone_projects ALTER COLUMN student_comment TYPE text;
		ALTER TABLE public.capstone_projects ADD COLUMN unexpected text`)
	if _, err := Inspect(ctx, source.URL()); !errors.Is(err, ErrSource) {
		t.Fatal("unexpected schema-34 column accepted", err)
	}
	exec(`ALTER TABLE public.capstone_projects DROP COLUMN unexpected; UPDATE public.schema_migrations SET dirty=true`)
	if _, err := Inspect(ctx, source.URL()); !errors.Is(err, ErrSource) {
		t.Fatal("dirty schema-34 source accepted", err)
	}
}
