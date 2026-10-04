package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestIdentityRolesCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	c := roleConfig()
	c.SourceDatabase, c.TargetDatabase = source.Name(), target.Name()
	c.SourceRows = 2
	second := SourcePrincipalRef{Table: "users", ID: "2"}
	c.Principals = append(c.Principals, PrincipalReview{Canonical: second, Sources: []SourcePrincipalRef{second}, RequirePasswordSetup: true})
	for i := range c.Principals {
		c.Principals[i].AddressControl = &AddressControlReview{EvidenceRef: "restricted-address-proof", VerifiedAt: c.CutoverAt}
	}
	secondRole := c.Assignments[0]
	secondRole.Principal = second
	secondRole.RoleID = uuid.NewString()
	secondRole.RoleKey = identity.PrivilegedRoleAdministrator
	c.Assignments = append(c.Assignments, secondRole)
	seedActor(t, tp, c.ActorID)
	if _, err := sp.Exec(ctx, `INSERT INTO public.users(id,username,email,password_hash,first_name,last_name,created_at,role) VALUES('1','role-one','role-one@example.test','unsupported','Role','One',$1,'student'),('2','role-two','role-two@example.test','unsupported','Role','Two',$1,'admin')`, c.CutoverAt.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	snapshot, err := InspectIdentity(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	c.SourceSHA256 = snapshot.SHA256
	for _, permission := range []string{identity.PermissionInviteAdministrator, identity.PermissionInviteInstructor} {
		if _, err := tp.Exec(ctx, `INSERT INTO auth.permissions(permission_key,name) VALUES($1,$1) ON CONFLICT DO NOTHING`, permission); err != nil {
			t.Fatal(err)
		}
	}
	grantActor := func(permission string) {
		t.Helper()
		if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key=$1 ON CONFLICT DO NOTHING`, permission); err != nil {
			t.Fatal(err)
		}
	}
	grantActor(identity.PermissionImportLegacyPrincipals)
	// Migration 40 owns these real privileged roles. Review their exact current
	// IDs/permission sets, rather than replacing or weakening the seeded catalogue.
	for i := range c.Assignments {
		if err := tp.QueryRow(ctx, `SELECT id::text FROM auth.roles WHERE role_key=$1`, c.Assignments[i].RoleKey).Scan(&c.Assignments[i].RoleID); err != nil {
			t.Fatal(err)
		}
		rows, err := tp.Query(ctx, `SELECT p.permission_key FROM auth.role_permissions rp JOIN auth.permissions p ON p.id=rp.permission_id WHERE rp.role_id=$1::uuid ORDER BY p.permission_key COLLATE "C"`, c.Assignments[i].RoleID)
		if err != nil {
			t.Fatal(err)
		}
		permissions, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		c.Assignments[i].ExpectedPermissions = permissions
	}
	secondRole = c.Assignments[1]
	if _, err := RunIdentityRoles(ctx, signRoles(t, c), source.URL(), target.URL(), true); !errors.Is(err, ErrTarget) {
		t.Fatalf("account permission authorized roles: %v", err)
	}
	grantActor(identity.PermissionImportLegacyRoles)
	if _, err := RunIdentityRoles(ctx, signRoles(t, c), source.URL(), target.URL(), true); !errors.Is(err, ErrTarget) {
		t.Fatalf("missing invitation authority: %v", err)
	}
	grantActor(identity.PermissionInviteAdministrator)
	grantActor(identity.PermissionInviteInstructor)
	if _, err := RunIdentityRoles(ctx, signRoles(t, c), source.URL(), target.URL(), true); !errors.Is(err, ErrConflict) {
		t.Fatalf("missing imported principals: %v", err)
	}
	pc := c.principalConfig()
	pc.RunID = uuid.NewString()
	if _, err := ApplyIdentity(ctx, signReview(t, pc), source.URL(), target.URL()); err != nil {
		t.Fatal(err)
	}
	// An empty approval cannot authorize the broader seeded privileged role.
	empty := c
	empty.Assignments = append([]IdentityRoleReview(nil), c.Assignments...)
	empty.Assignments[0].ExpectedPermissions = []string{}
	if _, err := RunIdentityRoles(ctx, signRoles(t, empty), source.URL(), target.URL(), false); !errors.Is(err, ErrConflict) {
		t.Fatalf("empty permission review adopted seeded privileges: %v", err)
	}
	directory := t.TempDir()
	binary := filepath.Join(directory, "import-v1")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	configPath, signaturePath := filepath.Join(directory, "review.json"), filepath.Join(directory, "review.sig")
	writeReview := func(v IdentityRolesConfig) {
		t.Helper()
		raw, _ := json.Marshal(v)
		if err := os.WriteFile(configPath, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(signaturePath, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(private, raw))), 0600); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "KYBERN_V1_DATABASE_URL=") && !strings.HasPrefix(entry, "KYBERN_IMPORT_") {
			env = append(env, entry)
		}
	}
	env = append(env, "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL="+target.URL(), "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(public))
	run := func(mode string, success bool) Report {
		t.Helper()
		cmd := exec.CommandContext(ctx, binary, mode, configPath, signaturePath)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if (err == nil) != success {
			t.Fatalf("CLI %s: %v %s", mode, err, out)
		}
		for _, secret := range []string{"role-one@example.test", c.Assignments[0].EvidenceRef, c.Assignments[0].RoleID} {
			if strings.Contains(string(out), secret) {
				t.Fatal("sensitive role review exposed")
			}
		}
		var r Report
		if err := json.Unmarshal(bytes.SplitN(out, []byte("\n"), 2)[0], &r); err != nil {
			t.Fatalf("report: %v %s", err, out)
		}
		t.Logf("live %s: %s", mode, out)
		return r
	}
	counts := func(want int) {
		t.Helper()
		var assignments, receipts, mappings int
		if err := tp.QueryRow(ctx, `SELECT (SELECT count(*)-1 FROM auth.role_assignments),(SELECT count(*) FROM auth.legacy_role_import_receipts),(SELECT count(*) FROM shared.legacy_id_mappings WHERE source_entity_type='identity_role_reviews')`).Scan(&assignments, &receipts, &mappings); err != nil {
			t.Fatal(err)
		}
		if assignments != want || receipts != want || mappings != want {
			t.Fatalf("role counts=%d/%d/%d want=%d", assignments, receipts, mappings, want)
		}
	}
	writeReview(c)
	run("validate-identity-roles", true)
	counts(0)
	firstUser := c.grant(c.Assignments[0]).Assignment.UserID
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='pending',email_verified_at=NULL WHERE id=$1::uuid`, firstUser); err != nil {
		t.Fatal(err)
	}
	if _, err := RunIdentityRoles(ctx, signRoles(t, c), source.URL(), target.URL(), false); !errors.Is(err, ErrConflict) {
		t.Fatalf("unverified role subject=%v", err)
	}
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='active',email_verified_at=$2 WHERE id=$1::uuid`, firstUser, c.CutoverAt); err != nil {
		t.Fatal(err)
	}
	// An unrelated current assignment is not adopted as historical provenance.
	unrelated := c.grant(c.Assignments[0]).Assignment
	unrelated.ID = identity.RoleAssignmentID(uuid.NewString())
	if _, err := identity.NewAuthorizationRepository(tp).AssignRole(ctx, unrelated); err != nil {
		t.Fatal(err)
	}
	if _, err := RunIdentityRoles(ctx, signRoles(t, c), source.URL(), target.URL(), false); !errors.Is(err, ErrConflict) {
		t.Fatalf("unrelated grant adopted=%v", err)
	}
	if _, err := tp.Exec(ctx, `DELETE FROM auth.role_assignments WHERE id=$1::uuid`, unrelated.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Exec(ctx, `ALTER TABLE auth.role_assignments ADD CONSTRAINT forced_role_failure CHECK (role_id <> '`+secondRole.RoleID+`'::uuid)`); err != nil {
		t.Fatal(err)
	}
	atomic := c
	atomic.RunID, atomic.BatchSize = uuid.NewString(), 2
	writeReview(atomic)
	failed := run("apply-identity-roles", false)
	if failed.Inserted != 0 || failed.Processed != 0 {
		t.Fatal("partial batch committed")
	}
	counts(0)
	writeReview(c)
	partial := run("apply-identity-roles", false)
	if partial.Inserted != 1 || partial.Processed != 1 {
		t.Fatalf("partial=%+v", partial)
	}
	counts(1)
	changed := c
	changed.BatchSize = 2
	if _, err := RunIdentityRoles(ctx, signRoles(t, changed), source.URL(), target.URL(), true); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed intent: %v", err)
	}
	if _, err := tp.Exec(ctx, `ALTER TABLE auth.role_assignments DROP CONSTRAINT forced_role_failure`); err != nil {
		t.Fatal(err)
	}
	c.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	writeReview(c)
	resumed := run("apply-identity-roles", true)
	if resumed.Resumed != 1 || resumed.Inserted != 1 || resumed.Processed != 2 {
		t.Fatalf("resume=%+v", resumed)
	}
	counts(2)
	first := c.grant(c.Assignments[0])
	if _, err := identity.NewAuthorizationRepository(tp).RevokeRoleAssignment(ctx, first.Assignment.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='suspended' WHERE id=$1::uuid`, first.Assignment.UserID); err != nil {
		t.Fatal(err)
	}
	finished := run("apply-identity-roles", true)
	if finished.Resumed != 2 || finished.Inserted != 0 {
		t.Fatal("completed rerun changed grants")
	}
	run("validate-identity-roles", true)
	newRun := c
	newRun.RunID = uuid.NewString()
	writeReview(newRun)
	replayed := run("apply-identity-roles", true)
	if replayed.Replayed != 2 || replayed.Inserted != 0 {
		t.Fatal("new run regranted roles")
	}
	counts(2)
	stored, err := identity.NewAuthorizationRepository(tp).FindRoleAssignmentByID(ctx, first.Assignment.ID)
	if err != nil || stored.RevokedAt == nil {
		t.Fatal("revocation reset")
	}
	if _, err := tp.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT $1::uuid,id FROM auth.permissions WHERE permission_key='consulting.lead.manage'`, first.Assignment.RoleID); err != nil {
		t.Fatal(err)
	}
	if _, err := RunIdentityRoles(ctx, signRoles(t, c), source.URL(), target.URL(), true); !errors.Is(err, ErrConflict) {
		t.Fatalf("catalogue drift: %v", err)
	}
	if _, err := tp.Exec(ctx, `DELETE FROM auth.role_permissions WHERE role_id=$1::uuid`, first.Assignment.RoleID); err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Exec(ctx, `UPDATE auth.legacy_role_import_receipts SET imported_at=NOW()`); err == nil {
		t.Fatal("mutable receipt")
	}
	if _, err := tp.Exec(ctx, `DELETE FROM auth.role_assignments WHERE id=$1::uuid`, first.Assignment.ID); err == nil {
		t.Fatal("original assignment deleted")
	}
	acquired, err := tp.WithAdvisoryLock(ctx, 730003, 2, func(*database.LockedSession) error {
		_, err := RunIdentityRoles(ctx, signRoles(t, c), source.URL(), target.URL(), true)
		if !errors.Is(err, ErrBusy) {
			t.Fatalf("concurrency=%v", err)
		}
		return nil
	})
	if err != nil || !acquired {
		t.Fatal("lock failed")
	}
	// A signed subset cannot silently leave an older synthetic role mapping.
	stale := c.mapping(c.Assignments[0])
	stale.Key.SourceID = "stale-reviewed-role"
	stale.TargetID = uuid.NewString()
	if err := tp.WithinTransaction(ctx, func(tx database.Transaction) error {
		_, err := migration.NewLegacyIDRepository(tx).Resolve(ctx, stale)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := RunIdentityRoles(ctx, signRoles(t, c), source.URL(), target.URL(), true); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale role mapping=%v", err)
	}
	if _, err := tp.Exec(ctx, `DELETE FROM auth.role_permissions WHERE role_id=(SELECT id FROM auth.roles WHERE role_key='migration.reviewer') AND permission_id=(SELECT id FROM auth.permissions WHERE permission_key='identity.admin.invite')`); err != nil {
		t.Fatal(err)
	}
	if _, err := RunIdentityRoles(ctx, signRoles(t, c), source.URL(), target.URL(), true); !errors.Is(err, ErrTarget) {
		t.Fatalf("revoked actor authority: %v", err)
	}
	var events, staff, access int
	if err := tp.QueryRow(ctx, `SELECT (SELECT count(*) FROM shared.outbox_events),(SELECT count(*) FROM workforce.members),(SELECT count(*) FROM auth.staff_application_access_grants)`).Scan(&events, &staff, &access); err != nil || events != 0 || staff != 0 || access != 0 {
		t.Fatalf("unexpected side effects=%d/%d/%d %v", events, staff, access, err)
	}
	after, err := InspectIdentity(ctx, source.URL())
	if err != nil || after != snapshot {
		t.Fatal("source changed")
	}
}
