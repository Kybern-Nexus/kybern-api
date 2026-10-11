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

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/google/uuid"
)

// Included in each full-payment/installment/reissue real compiled-CLI journey.
func testStudentAccessCLI(t *testing.T, v VerifiedFinancialWriteIntent, binary string, env, approval, paths []string, key ed25519.PrivateKey, source, target *database.Pool, beforeEnrollment bool) {
	t.Helper()
	ctx := t.Context()
	graphRaw, e := os.ReadFile(approval[0])
	if e != nil {
		t.Fatal(e)
	}
	g, e := VerifyAcademyApplyApproval(graphRaw, ed25519.Sign(key, graphRaw), key.Public().(ed25519.PublicKey), v, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	c := studentAccessConfig(g)
	if e := target.QueryRow(ctx, `SELECT id::text FROM auth.roles WHERE role_key='academy.student'`).Scan(&c.RoleID); e != nil {
		t.Fatal(e)
	}
	rows, e := target.Query(ctx, `SELECT p.permission_key FROM auth.permissions p JOIN auth.role_permissions rp ON p.id=rp.permission_id WHERE rp.role_id=$1::uuid ORDER BY p.permission_key COLLATE "C"`, c.RoleID)
	if e != nil {
		t.Fatal(e)
	}
	for rows.Next() {
		var p string
		if rows.Scan(&p) != nil {
			t.Fatal("permission scan")
		}
		c.ExpectedPermissions = append(c.ExpectedPermissions, p)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(c)
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "access.json"), filepath.Join(dir, "access.sig")}
	for i, data := range [][]byte{raw, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, raw)))} {
		if os.WriteFile(files[i], data, 0600) != nil {
			t.Fatal("write test artifact")
		}
	}
	args := append([]string{"apply-student-access"}, files...)
	args = append(args, approval...)
	args = append(args, paths...)
	q := func(sql string, args ...any) {
		t.Helper()
		if _, e := target.Exec(ctx, sql, args...); e != nil {
			t.Fatal(e)
		}
	}
	fingerprint := func() string {
		t.Helper()
		var s string
		if e := target.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(r)::text v FROM auth.role_assignments r UNION ALL SELECT row_to_json(r)::text FROM auth.legacy_role_import_receipts r UNION ALL SELECT row_to_json(r)::text FROM shared.import_runs r UNION ALL SELECT row_to_json(r)::text FROM shared.import_checkpoints r UNION ALL SELECT row_to_json(r)::text FROM shared.import_completions r UNION ALL SELECT row_to_json(r)::text FROM shared.legacy_id_mappings r) s`).Scan(&s); e != nil {
			t.Fatal(e)
		}
		return s
	}
	silent := func() string {
		t.Helper()
		var s string
		if e := target.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(r)::text v FROM auth.credentials r UNION ALL SELECT row_to_json(r)::text FROM auth.one_time_secrets r UNION ALL SELECT row_to_json(r)::text FROM shared.outbox_events r) s`).Scan(&s); e != nil {
			t.Fatal(e)
		}
		return s
	}
	beforeSilent := silent()
	sourceFingerprint := func() string {
		t.Helper()
		var s string
		if e := source.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(r)::text v FROM public.students r UNION ALL SELECT row_to_json(r)::text FROM public.student_billing r UNION ALL SELECT row_to_json(r)::text FROM public.payment_history r) s`).Scan(&s); e != nil {
			t.Fatal(e)
		}
		return s
	}
	beforeSource := sourceFingerprint()
	run := func(success, writes bool) StudentAccessReport {
		t.Helper()
		before := fingerprint()
		command := exec.CommandContext(ctx, binary, args...)
		command.Env = env
		var out, diag bytes.Buffer
		command.Stdout, command.Stderr = &out, &diag
		err := command.Run()
		if (err == nil) != success {
			t.Fatalf("student access success=%t: %v %s", success, err, diag.String())
		}
		if !writes && before != fingerprint() {
			t.Fatal("failed/replayed access mutated data")
		}
		if silent() != beforeSilent {
			t.Fatal("access created credential, token or outbox")
		}
		if sourceFingerprint() != beforeSource {
			t.Fatal("student access changed V1 source")
		}
		for _, private := range []string{c.ActorID, c.Students[0].SourceStudentID, c.RoleID} {
			if strings.Contains(out.String()+diag.String(), private) {
				t.Fatal("private output")
			}
		}
		var r StudentAccessReport
		if success && (json.Unmarshal(out.Bytes(), &r) != nil || r.TargetWritten != writes || r.NotificationsSent || r.FullMigrationComplete) {
			t.Fatal("incorrect access report", out.String())
		}
		return r
	}
	run(false, false) // Paid-graph authority alone cannot grant student access.
	q(`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key=$1`, PermissionApplyStudentAccess)
	if beforeEnrollment {
		var user string
		if target.QueryRow(ctx, `SELECT target_id::text FROM shared.legacy_id_mappings WHERE source_entity_type='students' AND source_id=$1 AND target_entity_type='auth.users'`, c.Students[0].SourceStudentID).Scan(&user) != nil {
			t.Fatal("mapped user")
		}
		q(`UPDATE auth.users SET status='active',email_verified_at=clock_timestamp(),status_changed_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1::uuid`, user)
		run(false, false) // Even eligible users cannot acquire a role before graph import.
		q(`UPDATE auth.users SET status='pending',email_verified_at=NULL,status_changed_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1::uuid`, user)
		q(`DELETE FROM auth.role_permissions rp USING auth.permissions p WHERE rp.permission_id=p.id AND p.permission_key=$1`, PermissionApplyStudentAccess)
		return
	}
	run(false, false) // Pending imported account cannot bypass verification.
	// Explicit holds can be recorded for pending subjects without granting roles.
	writeApproval := func(c StudentAccessApproval) []byte {
		t.Helper()
		raw, _ := json.Marshal(c)
		if os.WriteFile(files[0], raw, 0600) != nil || os.WriteFile(files[1], []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, raw))), 0600) != nil {
			t.Fatal("write approval")
		}
		return raw
	}
	held := c
	held.Students = append([]StudentAccessDecision(nil), c.Students...)
	held.Students[0].Disposition = "hold"
	writeApproval(held)
	if r := run(true, true); r.Held != 1 || r.Granted != 0 || r.PasswordSetupRequired != 0 {
		t.Fatal("hold granted access")
	}
	run(true, false)
	c.RunID = uuid.NewString()
	raw = writeApproval(c)
	var user string
	if e := target.QueryRow(ctx, `SELECT target_id::text FROM shared.legacy_id_mappings WHERE source_entity_type='students' AND source_id=$1 AND target_entity_type='auth.users'`, c.Students[0].SourceStudentID).Scan(&user); e != nil {
		t.Fatal(e)
	}
	// Test fixture simulates successful normal Identity verification. Production
	// migration code contains no account-status or verification writes.
	q(`UPDATE auth.users SET status='active',email_verified_at=clock_timestamp(),status_changed_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1::uuid`, user)
	// Role catalogue changes are not silently promoted into wider access.
	c.ExpectedPermissions = append(c.ExpectedPermissions, "z.changed.permission")
	bad, _ := json.Marshal(c)
	if os.WriteFile(files[0], bad, 0600) != nil || os.WriteFile(files[1], []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, bad))), 0600) != nil {
		t.Fatal("write drift")
	}
	run(false, false)
	if os.WriteFile(files[0], raw, 0600) != nil || os.WriteFile(files[1], []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, raw))), 0600) != nil {
		t.Fatal("restore approval")
	}
	// Independent concurrent processes create one grant and one verified replay.
	type result struct {
		report      StudentAccessReport
		err         error
		diagnostics string
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			command := exec.CommandContext(ctx, binary, args...)
			command.Env = env
			var out, diag bytes.Buffer
			command.Stdout, command.Stderr = &out, &diag
			err := command.Run()
			var r StudentAccessReport
			if err == nil {
				err = json.Unmarshal(out.Bytes(), &r)
			}
			results <- result{r, err, diag.String()}
		}()
	}
	grants, replays := 0, 0
	for range 2 {
		r := <-results
		if r.err != nil {
			t.Fatal("concurrent access", r.err, r.diagnostics)
		}
		if r.report.PasswordSetupRequired != 1 || r.report.ExistingPassword != 0 || r.report.NotificationsSent || r.report.FullMigrationComplete {
			t.Fatal("setup policy counts", r.report)
		}
		grants += r.report.Granted
		replays += r.report.Replayed
	}
	if grants != 1 || replays != 1 || silent() != beforeSilent || sourceFingerprint() != beforeSource {
		t.Fatal("concurrent grant duplicated or emitted")
	}
	r := run(true, false)
	if r.Replayed != 1 || r.Granted != 0 {
		t.Fatal("duplicated access")
	}
	// Replay preserves later security decisions; it never restores access.
	q(`UPDATE auth.role_assignments SET revoked_at=GREATEST(clock_timestamp(),granted_at) WHERE user_id=$1::uuid AND role_id=$2::uuid`, user, c.RoleID)
	q(`UPDATE auth.users SET status='suspended',status_changed_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1::uuid`, user)
	run(true, false)
	var active int
	if target.QueryRow(ctx, `SELECT count(*) FROM auth.role_assignments WHERE user_id=$1::uuid AND role_id=$2::uuid AND revoked_at IS NULL`, user, c.RoleID).Scan(&active) != nil || active != 0 {
		t.Fatal("replay regranted access")
	}
	q(`DELETE FROM auth.role_permissions rp USING auth.permissions p WHERE rp.permission_id=p.id AND p.permission_key=$1`, PermissionApplyStudentAccess)
	run(false, false)
}
