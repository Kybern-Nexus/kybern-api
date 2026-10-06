package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

func TestWorkforceRosterImportCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	ic := reviewConfig()
	ic.Version = 2
	ic.BatchSize = 2
	ic.SourceDatabase = source.Name()
	ic.TargetDatabase = target.Name()
	ic.SourceRows = 2
	ic.Principals = nil
	seedActor(t, tp, ic.ActorID)
	grant := func() {
		t.Helper()
		if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key IN ('identity.legacy_import.apply','workforce.member.manage','workforce.arm_membership.manage','workforce.legacy_import.apply') ON CONFLICT DO NOTHING`); err != nil {
			t.Fatal(err)
		}
	}
	grant()
	c := rosterConfig()
	c.Version = 2
	c.ActorID = ic.ActorID
	c.TargetDatabase = target.Name()
	template := c.Members[0]
	c.Members = nil
	for i := 1; i <= 2; i++ {
		id := fmt.Sprint(i)
		email := "roster-import-" + id + "@example.test"
		if _, err := sp.Exec(ctx, `INSERT INTO public.users(id,username,email,password_hash,first_name,last_name,created_at,role,is_first_login) VALUES($1,$2,$3,'unused','Synthetic','Staff',$4,'instructor',true)`, id, "roster-import-"+id, email, ic.CutoverAt.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		ref := SourcePrincipalRef{Table: "users", ID: id}
		ic.Principals = append(ic.Principals, PrincipalReview{Canonical: ref, Sources: []SourcePrincipalRef{ref}, RequirePasswordSetup: true, AddressControl: &AddressControlReview{EvidenceRef: "synthetic-control", VerifiedAt: ic.CutoverAt}})
		r := template
		r.UserID = uuid.NewSHA1(uuid.MustParse(ic.Namespace), []byte("kybern-v1/identity/principal/v1\x00users\x00"+id)).String()
		c.Members = append(c.Members, r)
	}
	snap, err := InspectIdentity(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	ic.SourceSHA256 = snap.SHA256
	if _, err := ApplyIdentity(ctx, signReview(t, ic), source.URL(), target.URL()); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); err != nil {
		t.Fatalf("build %v %s", err, out)
	}
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	path, sig := filepath.Join(dir, "roster.json"), filepath.Join(dir, "roster.sig")
	env := []string{}
	for _, s := range os.Environ() {
		if !strings.HasPrefix(s, "KYBERN_IMPORT_") && !strings.HasPrefix(s, "KYBERN_V1_DATABASE_URL=") {
			env = append(env, s)
		}
	}
	env = append(env, "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(public))
	fingerprint := func(tables ...string) string {
		t.Helper()
		result := ""
		for _, table := range tables {
			var hash string
			if err := tp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(row_to_json(t)::text,E'\n' ORDER BY row_to_json(t)::text),'')) FROM `+table+` t`).Scan(&hash); err != nil {
				t.Fatal(err)
			}
			result += hash
		}
		return result
	}
	allTables := []string{"workforce.members", "workforce.arm_memberships", "workforce.legacy_import_receipts", "workforce.legacy_arm_import_receipts", "shared.import_runs", "shared.import_checkpoints", "shared.import_completions", "auth.users", "auth.credentials", "auth.role_assignments", "auth.one_time_secrets", "auth.sessions", "shared.outbox_events"}
	run := func(mode string, wantSuccess, unchanged bool) WorkforceRosterReport {
		t.Helper()
		raw, _ := json.Marshal(c)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sig, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(private, raw))), 0600); err != nil {
			t.Fatal(err)
		}
		url := target.URL()
		if mode == "validate-workforce-roster" {
			url += "&default_transaction_read_only=on"
		}
		before := fingerprint(allTables...)
		cmd := exec.CommandContext(ctx, binary, mode, path, sig)
		cmd.Env = append(append([]string{}, env...), "KYBERN_IMPORT_DATABASE_URL="+url)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if (err == nil) != wantSuccess {
			t.Fatalf("%s success=%t err=%v stdout=%s stderr=%s", mode, wantSuccess, err, stdout.String(), stderr.String())
		}
		var report WorkforceRosterReport
		if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
			t.Fatalf("report: %v %s", err, stdout.String())
		}
		if report.AccessGranted || report.FullMigrationComplete {
			t.Fatal("overclaimed completion")
		}
		if !wantSuccess && (report.RecordsWritten != 0 || report.ImportedMembers != 0) {
			t.Fatal("rolled-back records counted")
		}
		for _, r := range c.Members {
			if strings.Contains(stdout.String()+stderr.String(), r.UserID) || strings.Contains(stdout.String()+stderr.String(), r.EvidenceRef) {
				t.Fatal("private roster data leaked")
			}
		}
		if unchanged && before != fingerprint(allTables...) {
			t.Fatal("unexpected database mutation")
		}
		return report
	}
	apply := "apply-workforce-roster"
	validate := "validate-workforce-roster"
	c.Version = 1
	run(apply, false, true)
	c.Version = 2
	run(validate, true, true)
	if _, err := tp.Exec(ctx, `DELETE FROM auth.role_permissions WHERE permission_id=(SELECT id FROM auth.permissions WHERE permission_key='workforce.legacy_import.apply')`); err != nil {
		t.Fatal(err)
	}
	run(apply, false, true)
	grant()
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='suspended',status_changed_at=now(),updated_at=now() WHERE id=$1::uuid`, c.Members[0].UserID); err != nil {
		t.Fatal(err)
	}
	run(apply, false, true)
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='active',status_changed_at=now(),updated_at=now() WHERE id=$1::uuid`, c.Members[0].UserID); err != nil {
		t.Fatal(err)
	}
	// Inject a late arm-write failure after member and receipt insertion. Every
	// write, including the run journal, must disappear with the transaction.
	if _, err := tp.Exec(ctx, `CREATE FUNCTION workforce.test_fail_import() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic failure'; END $$; CREATE TRIGGER test_fail_import BEFORE INSERT ON workforce.arm_memberships FOR EACH ROW EXECUTE FUNCTION workforce.test_fail_import()`); err != nil {
		t.Fatal(err)
	}
	run(apply, false, true)
	if _, err := tp.Exec(ctx, `DROP TRIGGER test_fail_import ON workforce.arm_memberships; DROP FUNCTION workforce.test_fail_import()`); err != nil {
		t.Fatal(err)
	}
	// Hold the import advisory lock in another session; a concurrent invocation
	// must fail without creating a journal or partially importing staff.
	if locked, err := tp.WithAdvisoryLock(ctx, 730003, 4, func(*database.LockedSession) error { run(apply, false, true); return nil }); err != nil || !locked {
		t.Fatalf("lock: %t %v", locked, err)
	}
	// A live writer holding the table must not be raced; the bounded lock wait
	// fails the import and rolls back the journal before any domain writes.
	if err := tp.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `LOCK TABLE workforce.members IN ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		run(apply, false, true)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	quietTables := []string{"auth.users", "auth.credentials", "auth.role_assignments", "auth.one_time_secrets", "auth.sessions", "shared.outbox_events"}
	quiet := fingerprint(quietTables...)
	report := run(apply, true, false)
	if report.ImportedMembers != 2 || report.RecordsWritten != 4 || report.ReplayedMembers != 0 {
		t.Fatalf("first apply: %+v", report)
	}
	if quiet != fingerprint(quietTables...) {
		t.Fatal("historical import emitted messages or changed Identity")
	}
	run(validate, true, true)
	report = run(apply, true, true)
	if report.ImportedMembers != 0 || report.ReplayedMembers != 2 || report.RecordsWritten != 0 {
		t.Fatalf("replay: %+v", report)
	}
	// Version-1 review retains strict existing-record rejection.
	c.Version = 1
	run(validate, false, true)
	c.Version = 2
	// Immutable initial evidence and exact run intent cannot be rewritten.
	oldEvidence := c.Members[0].EvidenceRef
	c.Members[0].EvidenceRef = "different-review"
	run(apply, false, true)
	oldRun := c.RunID
	c.RunID = uuid.NewString()
	run(apply, false, true) // A new run cannot bypass immutable member intent.
	c.RunID = oldRun
	c.Members[0].EvidenceRef = oldEvidence
	if _, err := tp.Exec(ctx, `UPDATE workforce.legacy_import_receipts SET initial_digest=initial_digest`); err == nil {
		t.Fatal("mutable member receipt")
	}
	if _, err := tp.Exec(ctx, `DELETE FROM workforce.legacy_arm_import_receipts`); err == nil {
		t.Fatal("deletable arm receipt")
	}
	// Drive real live lifecycle operations, then ensure replay does not restore
	// old active state or delete arms added after the import.
	service, err := workforce.NewPostgreSQLService(tp)
	if err != nil {
		t.Fatal(err)
	}
	m := c.member(c.Members[0])
	actor := workforce.UserID(c.ActorID)
	if _, err := service.AssignArm(ctx, workforce.AssignArmInput{ActorID: actor, MemberID: m.ID, Arm: workforce.BusinessArmConsulting, StartsAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Suspend(ctx, workforce.ChangeMemberStatusInput{ActorID: actor, MemberID: m.ID, ExpectedVersion: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='suspended',status_changed_at=now(),updated_at=now() WHERE id=$1::uuid`, m.UserID); err != nil {
		t.Fatal(err)
	}
	run(apply, true, true)
	run(validate, true, true)
	if _, err := service.Offboard(ctx, workforce.ChangeMemberStatusInput{ActorID: actor, MemberID: m.ID, ExpectedVersion: 2}); err != nil {
		t.Fatal(err)
	}
	run(apply, true, true)
	c.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	run(apply, true, true)
	c.RunID = uuid.NewString()
	report = run(apply, true, false)
	if report.ReplayedMembers != 2 || report.RecordsWritten != 0 {
		t.Fatal("new run did not replay receipts")
	}
	// Corrupted original links cannot be silently repaired. Only temporary test
	// data is changed; the immutable receipt remains untouched.
	if _, err := tp.Exec(ctx, `UPDATE workforce.arm_memberships SET arm='staffing' WHERE id=$1::uuid`, c.arm(m, c.Members[0].Arms[0]).ID); err != nil {
		t.Fatal(err)
	}
	run(apply, false, true)
	// Schema rollback removes only import metadata, never staff history. After
	// re-up, missing provenance must block replay rather than adopt old rows.
	staffBefore := fingerprint("workforce.members", "workforce.arm_memberships")
	engine, err := migration.New(target.URL(), migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if result, err := engine.Run(ctx, migration.Command{Direction: migration.DirectionDown, Steps: AcademyApplyTargetVersion - 37}); err != nil || result.Version != 37 {
		t.Fatalf("down: %+v %v", result, err)
	}
	if fingerprint("workforce.members", "workforce.arm_memberships") != staffBefore {
		t.Fatal("down removed staff")
	}
	if result, err := engine.Run(ctx, migration.Command{Direction: migration.DirectionUp}); err != nil || result.Version != AcademyApplyTargetVersion {
		t.Fatalf("up: %+v %v", result, err)
	}
	grant()
	run(apply, false, true)
}
