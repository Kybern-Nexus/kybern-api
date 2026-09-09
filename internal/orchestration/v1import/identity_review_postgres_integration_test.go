package v1import

import (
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

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"golang.org/x/crypto/bcrypt"
)

func TestIdentityReviewAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sp, tp := source.OpenPool(t), target.OpenPool(t)
	c := reviewConfig()
	c.SourceDatabase, c.TargetDatabase = source.Name(), target.Name()
	c.SourceRows = 3
	seedActor(t, tp, c.ActorID)
	hash, err := bcrypt.GenerateFromPassword([]byte("synthetic password for preflight"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	student := SourcePrincipalRef{Table: "students", ID: "c7111111-1111-4111-8111-111111111111"}
	setup := SourcePrincipalRef{Table: "students", ID: "c7222222-2222-4222-8222-222222222222"}
	if _, err := sp.Exec(ctx, `INSERT INTO public.cohorts(id,name,status) SELECT '1','Synthetic cohort','active' WHERE NOT EXISTS(SELECT 1 FROM public.cohorts WHERE id::text='1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, `INSERT INTO public.users(id,username,email,password_hash,first_name,last_name,created_at,role,is_first_login)
		VALUES('1','synthetic-review',' Shared@Example.test ',$1,'Review','Person',$2,'admin',NULL)`, string(hash), c.CutoverAt.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, `INSERT INTO public.students(id,username,first_name,last_name,email,password_hash,is_first_login,created_at,cohort_id,role,status,reset_token,email_verify_token)
		VALUES($1,'synthetic-student','Review','Person','shared@example.test',$2,false,$3,'1','instructor','disqualified','obsolete-reset-secret','obsolete-verification-secret'),
		($4,'synthetic-setup','Setup','Person','setup@example.test','unknown-legacy-hash',NULL,NULL,'1','student','active',NULL,NULL)`, student.ID, string(hash), c.CutoverAt.Add(-2*time.Hour), setup.ID); err != nil {
		t.Fatal(err)
	}
	c.Principals[0].Sources = append(c.Principals[0].Sources, student)
	c.Principals[0].RequirePasswordSetup = false
	c.Principals[0].CredentialSource = &c.Principals[0].Canonical
	c.Principals[0].AddressControl = &AddressControlReview{EvidenceRef: "restricted-review-001", VerifiedAt: c.CutoverAt.Add(-10 * time.Minute)}
	c.Principals = append(c.Principals, PrincipalReview{Canonical: setup, Sources: []SourcePrincipalRef{setup}, RequirePasswordSetup: true})
	inspection, err := InspectIdentity(ctx, source.URL())
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Rows != 3 || inspection.Users != 1 || inspection.Students != 2 || inspection.DuplicateEmailRows != 1 || inspection.SupportedBcrypt != 2 || inspection.UnsupportedCredentials != 1 {
		t.Fatalf("inspection=%+v", inspection)
	}
	c.SourceSHA256 = inspection.SHA256
	run := func(c IdentityReviewConfig) (IdentityReviewReport, error) {
		return ValidateIdentity(ctx, signReview(t, c), source.URL()+"&default_transaction_read_only=on", target.URL()+"&default_transaction_read_only=on")
	}
	if _, err := run(c); !errors.Is(err, ErrTarget) {
		t.Fatalf("unprivileged reviewer=%v", err)
	}
	for _, query := range []string{
		`INSERT INTO auth.permissions(permission_key,name) VALUES('identity.admin.invite','Invite administrators') ON CONFLICT DO NOTHING`,
		`INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='identity.admin.invite'`,
	} {
		if _, err := tp.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	before := identityTargetCounts(t, tp)
	report, err := run(c)
	if err != nil || report.Status != "review_validated" || report.Imported != 0 || report.FullMigrationComplete || report.Principals != 2 || report.Aliases != 1 || report.BcryptSelected != 1 || report.PasswordSetupRequired != 1 || report.MustChangePassword != 1 || report.FirstLoginFallbacks != 1 || report.TimestampFallbacks != 1 || report.CredentialsExcluded != 2 || report.AddressControlReviewed != 1 || report.VerificationRequired != 1 {
		t.Fatalf("review=%+v error=%v", report, err)
	}
	clone := func() IdentityReviewConfig {
		raw, _ := json.Marshal(c)
		var copy IdentityReviewConfig
		if err := json.Unmarshal(raw, &copy); err != nil {
			t.Fatal(err)
		}
		return copy
	}
	testBlock := func(config IdentityReviewConfig, reason string) {
		t.Helper()
		report, err := run(config)
		if !errors.Is(err, ErrIdentityReview) || report.Reasons[reason] == 0 {
			t.Fatalf("expected %s, report=%+v error=%v", reason, report, err)
		}
	}
	separate := clone()
	separate.Principals[0].Sources = separate.Principals[0].Sources[:1]
	separate.Principals = append(separate.Principals, PrincipalReview{Canonical: student, Sources: []SourcePrincipalRef{student}, RequirePasswordSetup: true})
	testBlock(separate, "unreviewed_email_collision")
	unknown := clone()
	unknown.Principals[1].RequirePasswordSetup = false
	unknown.Principals[1].CredentialSource = &unknown.Principals[1].Canonical
	testBlock(unknown, "unsupported_selected_credential")
	proof := clone()
	proof.Principals[0].AddressControl.VerifiedAt = c.CutoverAt.Add(-3 * time.Hour)
	testBlock(proof, "invalid_address_control_time")
	mismatch := clone()
	mismatch.Principals[0].Sources = append(mismatch.Principals[0].Sources, setup)
	mismatch.Principals = mismatch.Principals[:1]
	testBlock(mismatch, "merge_email_mismatch")
	missing := clone()
	missing.Principals[1].Canonical.ID = "c7333333-3333-4333-8333-333333333333"
	missing.Principals[1].Sources[0] = missing.Principals[1].Canonical
	testBlock(missing, "missing_source")
	if identityTargetCounts(t, tp) != before {
		t.Fatal("read-only library preflight wrote target data")
	}
	// Build and execute the actual operator surface with detached signatures.
	directory := t.TempDir()
	binary := filepath.Join(directory, "import-v1")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, output)
	}
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	raw, _ := json.MarshalIndent(c, "", "  ")
	configPath, signaturePath := filepath.Join(directory, "review.json"), filepath.Join(directory, "review.sig")
	if err := os.WriteFile(configPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(signaturePath, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(private, raw))), 0600); err != nil {
		t.Fatal(err)
	}
	env := []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "KYBERN_V1_DATABASE_URL=") && !strings.HasPrefix(entry, "KYBERN_IMPORT_") {
			env = append(env, entry)
		}
	}
	env = append(env, "KYBERN_V1_DATABASE_URL="+source.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_DATABASE_URL="+target.URL()+"&default_transaction_read_only=on", "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(public))
	command := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Env = env
		return cmd.CombinedOutput()
	}
	for _, args := range [][]string{{"inspect-identity"}, {"validate-identity", configPath, signaturePath}, {"validate-identity", configPath, signaturePath}} {
		output, err := command(args...)
		if err != nil {
			t.Fatalf("live preflight: %v %s", err, output)
		}
		for _, secret := range []string{string(hash), "shared@example.test", "setup@example.test", student.ID, "obsolete-reset-secret", "obsolete-verification-secret", "unknown-legacy-hash", "restricted-review-001"} {
			if strings.Contains(strings.ToLower(string(output)), strings.ToLower(secret)) {
				t.Fatal("live CLI leaked private source/review data")
			}
		}
		t.Logf("live CLI %s: %s", args[0], output)
	}
	if _, err := command("apply", configPath, signaturePath); err == nil {
		t.Fatal("identity review accepted as contacts apply")
	}
	if _, err := command("apply-identity", configPath, signaturePath); err == nil {
		t.Fatal("unsupported identity write command accepted")
	}
	if err := os.WriteFile(configPath, append(raw, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := command("validate-identity", configPath, signaturePath); err == nil {
		t.Fatal("CLI accepted tampered signed review")
	}
	if identityTargetCounts(t, tp) != before {
		t.Fatal("live preflight wrote target data")
	}
	after, err := InspectIdentity(ctx, source.URL())
	if err != nil || after != inspection {
		t.Fatal("preflight changed source snapshot")
	}
	if _, err := sp.Exec(ctx, `UPDATE public.users SET password_hash='changed-source-credential' WHERE id::text='1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := run(c); !errors.Is(err, ErrSource) {
		t.Fatalf("changed credential snapshot=%v", err)
	}
	if _, err := sp.Exec(ctx, `UPDATE public.users SET password_hash=$1 WHERE id::text='1'`, string(hash)); err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Exec(ctx, `INSERT INTO auth.users(email,normalized_email) VALUES('shared@example.test','shared@example.test')`); err != nil {
		t.Fatal(err)
	}
	testBlock(c, "target_email_exists")
	if _, err := tp.Exec(ctx, `UPDATE auth.users SET status='suspended' WHERE id=$1::uuid`, c.ActorID); err != nil {
		t.Fatal(err)
	}
	if _, err := run(c); !errors.Is(err, ErrTarget) {
		t.Fatalf("suspended reviewer=%v", err)
	}
}

func identityTargetCounts(t *testing.T, pool *database.Pool) string {
	t.Helper()
	var counts string
	if err := pool.QueryRow(t.Context(), `SELECT json_build_array(
		(SELECT count(*) FROM auth.users),(SELECT count(*) FROM auth.credentials),
		(SELECT count(*) FROM auth.sessions),(SELECT count(*) FROM auth.role_assignments),
		(SELECT count(*) FROM shared.legacy_id_mappings),(SELECT count(*) FROM shared.import_runs),
		(SELECT count(*) FROM shared.import_checkpoints),(SELECT count(*) FROM shared.import_completions),
		(SELECT count(*) FROM shared.outbox_events),(SELECT count(*) FROM workforce.members))::text`).Scan(&counts); err != nil {
		t.Fatal(err)
	}
	return counts
}

func TestIdentityReviewRowLimitAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	pool := source.OpenPool(t)
	if _, err := pool.Exec(ctx, `INSERT INTO public.users(id,username,email,password_hash,first_name,last_name)
		SELECT n, 'limit-'||n, 'limit-'||n||'@example.test','unsupported','Synthetic','Limit'
		FROM generate_series(1,$1) AS n`, MaxIdentitySourceRows+1); err != nil {
		t.Fatal(err)
	}
	_, err := InspectIdentity(ctx, source.URL())
	if !errors.Is(err, ErrIdentityReviewLimit) {
		t.Fatalf("oversized source=%v", err)
	}
}
