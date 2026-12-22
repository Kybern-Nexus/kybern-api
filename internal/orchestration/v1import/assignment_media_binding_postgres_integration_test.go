package v1import

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/httpapi"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/media"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"
)

func testAssignmentMediaBindingCLI(t *testing.T, staging AssignmentMediaManifest, binary string, env []string, key ed25519.PrivateKey, target *database.Pool, stagePath, stageSig, endpoint string, contents []byte, corrupt func(bool)) {
	t.Helper()
	ctx := t.Context()
	held := 0
	filesStatus := "verified"
	for _, f := range staging.Files {
		if f.Disposition == "hold" {
			held++
			filesStatus = "partially_migrated"
		}
	}
	raw, _ := os.ReadFile(stagePath)
	sig, _ := os.ReadFile(stageSig)
	signature, _ := base64.StdEncoding.DecodeString(string(sig))
	proof, err := VerifyAssignmentMedia(raw, signature, key.Public().(ed25519.PublicKey), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c := AssignmentMediaBindingReview{Config: staging.Config, TargetSchemaVersion: AcademyApplyTargetVersion, ReviewedAt: time.Now().UTC().Add(-time.Millisecond), StagingIntentSHA256: hex.EncodeToString(proof.digest[:])}
	c.Scope = AssignmentMediaBindingScope
	c.RunID = uuid.NewString()
	c.Version = 1
	dir := t.TempDir()
	path, sigPath := filepath.Join(dir, "binding.json"), filepath.Join(dir, "binding.sig")
	write := func() {
		t.Helper()
		raw, _ := json.Marshal(c)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sigPath, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, raw))), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	fingerprint := func() string {
		t.Helper()
		var s string
		if err := target.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(a)::text v FROM academy.legacy_assignment_files a UNION ALL SELECT row_to_json(a)::text FROM academy.legacy_assignment_results a UNION ALL SELECT row_to_json(a)::text FROM shared.legacy_id_mappings a UNION ALL SELECT row_to_json(a)::text FROM shared.import_runs a UNION ALL SELECT row_to_json(a)::text FROM shared.import_checkpoints a UNION ALL SELECT row_to_json(a)::text FROM shared.import_completions a UNION ALL SELECT row_to_json(a)::text FROM shared.outbox_events a) s`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	run := func(command string, success, writes bool) AssignmentMediaBindingReport {
		t.Helper()
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, command, path, sigPath, stagePath, stageSig)
		cmd.Env = append([]string{}, env...)
		if command == "bind-assignment-media" {
			for i, e := range cmd.Env {
				if strings.HasPrefix(e, "KYBERN_IMPORT_DATABASE_URL=") {
					cmd.Env[i] = strings.TrimSuffix(e, "&default_transaction_read_only=on")
				}
			}
		}
		var out, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diag
		err := cmd.Run()
		if (err == nil) != success {
			t.Fatalf("binding %s success=%t: %v out=%s diag=%s", command, success, err, &out, &diag)
		}
		if !writes && fingerprint() != before {
			t.Fatal("failed/read-only binding mutated database")
		}
		for _, secret := range []string{"private-assignment-file", staging.Files[0].ResultSourceID, "history.pdf"} {
			if strings.Contains(out.String()+diag.String(), secret) {
				t.Fatal("private binding output")
			}
		}
		var r AssignmentMediaBindingReport
		if out.Len() > 0 && json.Unmarshal(out.Bytes(), &r) != nil {
			t.Fatal("invalid binding report")
		}
		return r
	}
	run("bind-assignment-media", false, false)
	run("validate-assignment-media-binding", true, false)
	c.Version = 2
	write()
	if _, err := target.Exec(ctx, `CREATE FUNCTION academy.reject_file_binding_fixture() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test binding rollback'; END $$;CREATE TRIGGER reject_file_binding_fixture BEFORE INSERT ON academy.legacy_assignment_files FOR EACH ROW EXECUTE FUNCTION academy.reject_file_binding_fixture()`); err != nil {
		t.Fatal(err)
	}
	run("bind-assignment-media", false, false)
	if _, err := target.Exec(ctx, `DROP TRIGGER reject_file_binding_fixture ON academy.legacy_assignment_files;DROP FUNCTION academy.reject_file_binding_fixture()`); err != nil {
		t.Fatal(err)
	}
	r := run("bind-assignment-media", true, true)
	if r.Bound != 1 || r.Held != held || !r.TargetWritten || r.SelectedFilesBound != (held == 0) || r.FullMigrationComplete {
		t.Fatalf("binding report: %+v", r)
	}
	run("bind-assignment-media", true, false)
	r = run("reconcile-assignment-media-binding", true, false)
	if r.Compared != 1 || r.Held != held {
		t.Fatalf("reconcile: %+v", r)
	}
	c.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	write()
	run("bind-assignment-media", true, false)
	for _, q := range []string{`UPDATE academy.legacy_assignment_files SET filename='changed.pdf'`, `DELETE FROM academy.legacy_assignment_files`} {
		if _, err := target.Exec(ctx, q); err == nil {
			t.Fatal("historical binding mutable")
		}
	}
	corrupt(true)
	run("bind-assignment-media", false, false)
	run("reconcile-assignment-media-binding", false, false)
	corrupt(false)
	storage, err := media.NewS3(s3.New(s3.Options{Region: "us-east-1", BaseEndpoint: aws.String(endpoint), UsePathStyle: true, Credentials: credentials.NewStaticCredentialsProvider("synthetic", "synthetic-secret", "")}), staging.TargetBucket)
	if err != nil {
		t.Fatal(err)
	}
	var fileID, resultID, owner, enrollment string
	if err := target.QueryRow(ctx, `SELECT f.id::text,a.id::text,a.user_id::text,a.enrollment_id::text FROM academy.legacy_assignment_files f JOIN academy.legacy_assignment_results a ON a.id=f.result_id`).Scan(&fileID, &resultID, &owner, &enrollment); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	policy, err := httpapi.NewBrowserPolicy(httpapi.BrowserPolicyConfig{Environment: "local", SessionCookie: httpapi.DefaultLocalSessionCookieName, SameSite: "lax", TrustedOrigins: []string{"http://localhost:3000"}})
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := httpapi.NewSessionMiddleware(logger, policy, learningHistorySessionVerifier{owner: owner, other: c.ActorID})
	if err != nil {
		t.Fatal(err)
	}
	unused := unusedLearningRoutes{}
	api, err := httpapi.NewAcademyAPI(logger, sessions, unused, unused, unused, nil)
	if err != nil {
		t.Fatal(err)
	}
	service := academy.NewLearningHistoryService(target)
	service.ConfigureMedia(storage, staging.TargetBucket)
	if err := api.ConfigureHistoricalFiles(service); err != nil {
		t.Fatal(err)
	}
	if err := api.ConfigureAssignmentHistory(service); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mux)
	defer server.Close()
	get := func(path, secret string, want int) []byte {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, "GET", server.URL+path, nil)
		if secret != "" {
			req.AddCookie(&http.Cookie{Name: httpapi.DefaultLocalSessionCookieName, Value: secret})
		}
		response, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		if response.StatusCode != want {
			t.Fatalf("historical file HTTP %d want %d: %s", response.StatusCode, want, body)
		}
		if !strings.Contains(response.Header.Get("Cache-Control"), "no-store") {
			t.Fatal("cacheable historical response")
		}
		if want == 200 && bytes.Equal(body, contents) {
			if response.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(response.Header.Get("Content-Security-Policy"), "sandbox") || !strings.Contains(response.Header.Get("Content-Disposition"), "attachment") {
				t.Fatal("unsafe file headers")
			}
		}
		if want != 200 && bytes.Contains(body, []byte("Synthetic historical")) {
			t.Fatal("unverified file bytes released")
		}
		return body
	}
	url := "/v1/academy/history/assignment-results/" + resultID + "/files/" + fileID
	get(url, "", 401)
	get(url, strings.Repeat("b", 43), 404)
	if !bytes.Equal(get(url, strings.Repeat("a", 43), 200), contents) {
		t.Fatal("download bytes changed")
	}
	get("/v1/academy/history/assignment-results/"+uuid.NewString()+"/files/"+fileID, strings.Repeat("a", 43), 404)
	page := get("/v1/academy/enrollments/"+enrollment+"/history/assignments", strings.Repeat("a", 43), 200)
	var p struct {
		Data academy.HistoricalAssignmentPage `json:"data"`
	}
	if json.Unmarshal(page, &p) != nil || len(p.Data.Items) != 1 || p.Data.Items[0].Result == nil || p.Data.Items[0].Result.FilesStatus != filesStatus || len(p.Data.Items[0].Result.Files) != 1 || p.Data.Items[0].Result.Files[0].Position != 1 || p.Data.Items[0].Result.Files[0].DownloadPath != url || bytes.Contains(page, []byte("legacy-imports/")) {
		t.Fatalf("verified file metadata missing/private: %s", page)
	}
	for _, f := range staging.Files {
		if bytes.Contains(page, []byte(f.SourceKey)) {
			t.Fatal("history leaked a source key")
		}
	}
	if held > 0 {
		t.Log("fixture binding: one bound file, one held position, partially_migrated; owner 200, other 404, anonymous 401")
	}
	corrupt(true)
	get(url, strings.Repeat("a", 43), 503)
	corrupt(false)
	service.ConfigureMedia(storage, "wrong-bucket")
	get(url, strings.Repeat("a", 43), 503)
	service.ConfigureMedia(storage, staging.TargetBucket)
	t.Log("historical file binding: real CLI rollback/replay/reconcile + S3 byte checks + private authenticated download, metadata, corruption and cross-owner denial verified")
}
