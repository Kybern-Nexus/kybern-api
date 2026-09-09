package v1import

import (
	"errors"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestV1BatchesAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	c := validConfig()
	c.Version, c.BatchSize = 2, 2
	c.SourceDatabase, c.TargetDatabase = source.Name(), target.Name()
	seedActor(t, tp, c.ActorID)
	if _, err := sp.Exec(ctx, `INSERT INTO public.contacts(id,first_name,last_name,email,message,created_at)
		VALUES('1','Ada','One','a@example.test','Historical enquiry one.',$1),
		('2','Grace','Two','b@example.test','Historical enquiry two.',$1),
		('3','Middle','Three','c@example.test','Historical enquiry three.',$1),
		('4','Final','Four','d@example.test','Historical enquiry four.',$1),
		('5','Tail','Five','e@example.test','Historical enquiry five.',$1)`, c.CutoverAt.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	snapshot, err := Inspect(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	c.SourceRows, c.SourceSHA256 = snapshot.Rows, snapshot.SHA256
	run := func(config Config) (Report, error) {
		return Run(ctx, signConfig(t, config), source.URL(), target.URL(), true)
	}
	counts := func(leads, checkpoints, completions int) {
		t.Helper()
		var a, b, d, e int
		if err := tp.QueryRow(ctx, `SELECT (SELECT count(*) FROM consulting.leads),
		(SELECT count(*) FROM shared.legacy_id_mappings),(SELECT count(*) FROM shared.import_checkpoints),
		(SELECT count(*) FROM shared.import_completions)`).Scan(&a, &b, &d, &e); err != nil {
			t.Fatal(err)
		}
		if a != leads || b != leads || d != checkpoints || e != completions {
			t.Fatalf("counts=%d/%d/%d/%d", a, b, d, e)
		}
	}
	if _, err := tp.Exec(ctx, `ALTER TABLE consulting.leads ADD CONSTRAINT force_last_batch_failure CHECK (first_name <> 'Final')`); err != nil {
		t.Fatal(err)
	}
	report, err := run(c)
	if !errors.Is(err, ErrUnavailable) || report.Status != "interrupted" || report.Inserted != 2 || report.Processed != 2 || report.CommittedBatches != 1 {
		t.Fatalf("partial run=%+v err=%v", report, err)
	}
	counts(2, 1, 0) // Row three was attempted, but rolled back with row four.
	changed := c
	changed.BatchSize = 1
	if _, err := run(changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed batch intent=%v", err)
	}
	// Previously committed data must be checked, not trusted just because a
	// receipt exists. A drifted prefix cannot advance the unfinished suffix.
	// Test-only privileged corruption in an isolated target; normal application
	// writes cannot alter intake because the existing trigger rejects them.
	if _, err := tp.Exec(ctx, `ALTER TABLE consulting.leads DISABLE TRIGGER consulting_leads_protect_intake;
		UPDATE consulting.leads SET company='unexpected drift' WHERE first_name='Ada';
		ALTER TABLE consulting.leads ENABLE TRIGGER consulting_leads_protect_intake`); err != nil {
		t.Fatal(err)
	}
	if _, err := run(c); !errors.Is(err, ErrConflict) {
		t.Fatalf("prefix drift=%v", err)
	}
	counts(2, 1, 0)
	if _, err := tp.Exec(ctx, `ALTER TABLE consulting.leads DISABLE TRIGGER consulting_leads_protect_intake;
		UPDATE consulting.leads SET company='',status='contacted',version=2 WHERE first_name='Ada';
		ALTER TABLE consulting.leads ENABLE TRIGGER consulting_leads_protect_intake;
		ALTER TABLE consulting.leads DROP CONSTRAINT force_last_batch_failure`); err != nil {
		t.Fatal(err)
	}
	// A fresh signature may renew expiry, but not the reviewed import intent.
	c.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	report, err = run(c)
	if err != nil || report.Status != "stage_completed" || report.Resumed != 2 || report.Inserted != 3 || report.Processed != 5 || report.CommittedBatches != 3 {
		t.Fatalf("resume=%+v err=%v", report, err)
	}
	counts(5, 3, 1)
	report, err = run(c)
	if err != nil || report.Resumed != 5 || report.Inserted != 0 || report.Replayed != 0 || report.CommittedBatches != 3 {
		t.Fatalf("completed replay=%+v err=%v", report, err)
	}
	counts(5, 3, 1)
	var version int
	var events int
	if err := tp.QueryRow(ctx, `SELECT version,(SELECT count(*) FROM shared.outbox_events) FROM consulting.leads WHERE first_name='Ada'`).Scan(&version, &events); err != nil || version != 2 || events != 0 {
		t.Fatalf("operational data changed: %d/%d err=%v", version, events, err)
	}
	// Session-scoped batch locks also exclude the original whole-stage runner.
	locked, err := tp.WithAdvisoryLock(ctx, 730003, 1, func(*database.LockedSession) error {
		if _, err := run(c); !errors.Is(err, ErrBusy) {
			t.Fatalf("batch contention=%v", err)
		}
		old := c
		old.Version, old.BatchSize = 1, 0
		if _, err := run(old); !errors.Is(err, ErrBusy) {
			t.Fatalf("whole-stage contention=%v", err)
		}
		return nil
	})
	if err != nil || !locked {
		t.Fatalf("lock test=%t %v", locked, err)
	}
	if _, err := run(c); err != nil {
		t.Fatalf("lock leaked after callback=%v", err)
	}
	// A lost target in a checkpointed prefix is not silently recreated.
	if _, err := tp.Exec(ctx, `ALTER TABLE consulting.leads DISABLE TRIGGER consulting_leads_protect_intake;
		DELETE FROM consulting.leads WHERE first_name='Tail';
		ALTER TABLE consulting.leads ENABLE TRIGGER consulting_leads_protect_intake`); err != nil {
		t.Fatal(err)
	}
	if _, err := run(c); !errors.Is(err, ErrConflict) {
		t.Fatalf("missing checkpoint target=%v", err)
	}
	var remaining int
	if err := tp.QueryRow(ctx, `SELECT count(*) FROM consulting.leads`).Scan(&remaining); err != nil || remaining != 4 {
		t.Fatalf("missing target was repaired: %d %v", remaining, err)
	}
}
