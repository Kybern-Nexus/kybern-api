package v1import

import (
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

	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

func TestWorkforceRosterCommandAgainstPostgreSQL(t *testing.T) {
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
	if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key IN ('identity.legacy_import.apply','workforce.member.manage','workforce.arm_membership.manage')`); err != nil {
		t.Fatal(err)
	}
	created := ic.CutoverAt.Add(-time.Hour)
	if _, err := sp.Exec(ctx, `INSERT INTO public.users(id,username,email,password_hash,first_name,last_name,created_at,role,is_first_login) VALUES('1','roster','roster@example.test','unused','Synthetic','Staff',$1,'instructor',true)`, created); err != nil {
		t.Fatal(err)
	}
	ic.Principals[0].AddressControl = &AddressControlReview{EvidenceRef: "synthetic-review", VerifiedAt: ic.CutoverAt}
	snap, err := InspectIdentity(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	ic.SourceSHA256 = snap.SHA256
	if _, err := ApplyIdentity(ctx, signReview(t, ic), source.URL(), target.URL()); err != nil {
		t.Fatal(err)
	}
	c := rosterConfig()
	c.ActorID = ic.ActorID
	c.TargetDatabase = target.Name()
	c.Members[0].UserID = uuid.NewSHA1(uuid.MustParse(ic.Namespace), []byte("kybern-v1/identity/principal/v1\x00users\x001")).String()
	dir := t.TempDir()
	binary := filepath.Join(dir, "import-v1")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	path, sig := filepath.Join(dir, "roster.json"), filepath.Join(dir, "roster.sig")
	env := []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "KYBERN_IMPORT_") && !strings.HasPrefix(v, "KYBERN_V1_DATABASE_URL=") {
			env = append(env, v)
		}
	}
	env = append(env, "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(public), "KYBERN_IMPORT_DATABASE_URL="+target.URL()+"&default_transaction_read_only=on")
	fingerprint := func() string {
		t.Helper()
		s := ""
		for _, table := range []string{"auth.users", "auth.credentials", "auth.one_time_secrets", "auth.sessions", "auth.role_assignments", "auth.legacy_import_receipts", "shared.legacy_id_mappings", "shared.import_runs", "shared.import_checkpoints", "shared.import_completions", "workforce.members", "workforce.arm_memberships", "shared.outbox_events"} {
			var hash string
			if err := tp.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(row_to_json(t)::text,E'\n' ORDER BY row_to_json(t)::text),'')) FROM `+table+` t`).Scan(&hash); err != nil {
				t.Fatal(err)
			}
			s += hash
		}
		return s
	}
	run := func(wantSuccess bool) {
		t.Helper()
		raw, _ := json.Marshal(c)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sig, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(private, raw))), 0600); err != nil {
			t.Fatal(err)
		}
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, "validate-workforce-roster", path, sig)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if (err == nil) != wantSuccess {
			t.Fatalf("success=%v err=%v output=%s", wantSuccess, err, out)
		}
		if wantSuccess && (!strings.Contains(string(out), `"status":"validated_read_only"`) || !strings.Contains(string(out), `"records_written":0`)) {
			t.Fatalf("report=%s", out)
		}
		if strings.Contains(string(out), c.Members[0].UserID) || strings.Contains(string(out), c.Members[0].EvidenceRef) {
			t.Fatal("private roster fields leaked")
		}
		if fingerprint() != before {
			t.Fatal("read-only command mutated database")
		}
	}
	run(true)
	run(true)
	if _, err := tp.Exec(ctx, `UPDATE public.schema_migrations SET dirty=true`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := tp.Exec(ctx, `UPDATE public.schema_migrations SET dirty=false`); err != nil {
		t.Fatal(err)
	}
	user := c.Members[0].UserID
	c.Members[0].UserID = ic.ActorID
	run(false)
	c.Members[0].UserID = user
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='suspended',status_changed_at=now(),updated_at=now() WHERE id=$1::uuid`, user); err != nil {
		t.Fatal(err)
	}
	run(false)
	c.Members[0].Status = "suspended"
	c.Members[0].SuspendedAt = &c.CutoverAt
	c.Members[0].StatusChangedAt = c.CutoverAt
	run(true)
	if _, err := tp.Exec(ctx, `DELETE FROM auth.role_permissions WHERE permission_id=(SELECT id FROM auth.permissions WHERE permission_key='workforce.arm_membership.manage')`); err != nil {
		t.Fatal(err)
	}
	run(false)
	if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='workforce.arm_membership.manage'`); err != nil {
		t.Fatal(err)
	}
	run(true)
	c.TargetDatabase = "kybern_rehearsal_wrong"
	run(false)
	c.TargetDatabase = target.Name()
	if _, err := tp.Exec(ctx, `INSERT INTO workforce.members(id,identity_user_id,relationship_kind,status,status_changed_at,version,created_at,updated_at) VALUES($1::uuid,$2::uuid,'employee','pending',$3,1,$3,$3)`, uuid.NewString(), user, c.Members[0].CreatedAt); err != nil {
		t.Fatal(err)
	}
	run(false)
}
