package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/google/uuid"
)

type copyFixtureObject struct {
	body    []byte
	headers http.Header
}

func testAssignmentMediaCopyCLI(t *testing.T, parent AcademyAssignmentHistoryReview, binary string, env []string, key ed25519.PrivateKey, target *database.Pool) {
	t.Helper()
	testAssignmentMediaFixture(t, parent, binary, env, key, target, []byte("%PDF-1.7\nSynthetic historical evidence\n%%EOF"), "legacy/private-assignment-file", "history.pdf", "application/pdf", "")
}

func testAssignmentMediaFixture(t *testing.T, parent AcademyAssignmentHistoryReview, binary string, env []string, key ed25519.PrivateKey, target *database.Pool, body []byte, sourceKey, filename, contentType, missingKey string) {
	t.Helper()
	ctx := t.Context()
	hash := sha256.Sum256(body)
	etag := fmt.Sprintf(`"%x"`, hash)
	c := AssignmentMediaManifest{Config: parent.Config, TargetSchemaVersion: AcademyApplyTargetVersion, ParentRunID: parent.RunID, ReviewedAt: time.Now().UTC().Add(-time.Millisecond), SourceBucket: "legacy-source", SourcePrefix: "legacy/", TargetBucket: "legacy-target", TargetPrefix: "legacy-imports/", ResultSourceIDs: []string{parent.Submissions[0].SourceID}}
	c.Version = 1
	c.Scope = AssignmentMediaScope
	c.RunID = uuid.NewString()
	c.SourceRows = 1
	c.Files = []AssignmentMediaDecision{{ResultSourceID: c.ResultSourceIDs[0], Position: 1, SourceKey: sourceKey, Disposition: "copy", EvidenceRef: "fixture/document-1", SourceETag: etag, SourceVersionID: "source-v1", SourceContentType: "application/octet-stream", Filename: filename, ContentType: contentType, SizeBytes: int64(len(body)), SHA256: hex.EncodeToString(hash[:])}}
	holdCount := 0
	if missingKey != "" {
		c.SourceRows++
		c.Files = append(c.Files, AssignmentMediaDecision{ResultSourceID: c.ResultSourceIDs[0], Position: 2, SourceKey: missingKey, Disposition: "hold", HoldReason: "missing_evidence", EvidenceRef: "fixture/intentionally-missing"})
		holdCount = 1
	}
	var mu sync.Mutex
	objects := map[string]copyFixtureObject{}
	sourceGets, sourceWrites, puts, missingRequests := 0, 0, 0, 0
	failAfterPut, corruptGet := false, false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") == "" {
			http.Error(w, "unsigned", 403)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/legacy-source/") {
			if missingKey != "" && r.URL.Path == "/legacy-source/"+missingKey {
				missingRequests++
				http.Error(w, "missing fixture", 404)
				return
			}
			if r.Method != "GET" {
				sourceWrites++
				http.Error(w, "read only", 403)
				return
			}
			sourceGets++
			if r.URL.Path != "/legacy-source/"+sourceKey || r.Header.Get("If-Match") != etag || r.URL.Query().Get("versionId") != "source-v1" {
				http.Error(w, "source precondition", 412)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("ETag", etag)
			w.Header().Set("X-Amz-Version-Id", "source-v1")
			_, _ = w.Write(body)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/legacy-target/legacy-imports/") {
			http.Error(w, "outside boundary", 403)
			return
		}
		o, exists := objects[r.URL.Path]
		switch r.Method {
		case "PUT":
			puts++
			if exists {
				http.Error(w, "immutable", 412)
				return
			}
			if r.Header.Get("If-None-Match") != "*" || r.Header.Get("X-Amz-Server-Side-Encryption") != "AES256" || r.Header.Get("X-Amz-Meta-Migration-Run-Id") == "" || r.Header.Get("X-Amz-Meta-Migration-Intent-Sha256") == "" || r.Header.Get("X-Amz-Checksum-Sha256") != base64.StdEncoding.EncodeToString(hash[:]) {
				http.Error(w, "unsafe write", 400)
				return
			}
			data, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "body", 400)
				return
			}
			headers := http.Header{}
			for k, v := range r.Header {
				if strings.HasPrefix(strings.ToLower(k), "x-amz-meta-") || k == "Content-Type" || strings.EqualFold(k, "X-Amz-Server-Side-Encryption") {
					headers[k] = v
				}
			}
			headers.Set("ETag", etag)
			objects[r.URL.Path] = copyFixtureObject{body: data, headers: headers}
			if failAfterPut {
				failAfterPut = false
				http.Error(w, "ambiguous response", 500)
				return
			}
			w.WriteHeader(200)
		case "HEAD", "GET":
			if !exists {
				http.Error(w, "missing", 404)
				return
			}
			if r.Method == "GET" && r.Header.Get("If-Match") != o.headers.Get("ETag") {
				http.Error(w, "target precondition", 412)
				return
			}
			for k, v := range o.headers {
				w.Header()[k] = v
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(o.body)))
			w.WriteHeader(200)
			if r.Method == "GET" {
				data := append([]byte{}, o.body...)
				if corruptGet {
					data[0] ^= 1
				}
				_, _ = w.Write(data)
			}
		default:
			http.Error(w, "method", 405)
		}
	}))
	defer server.Close()
	var mediaEnv []string
	for _, e := range env {
		if !strings.HasPrefix(e, "AWS_") {
			mediaEnv = append(mediaEnv, e)
		}
	}
	mediaEnv = append(mediaEnv, "KYBERN_IMPORT_MEDIA_ENABLED=true", "KYBERN_IMPORT_MEDIA_ENVIRONMENT=development", "KYBERN_IMPORT_MEDIA_SOURCE_BUCKET=legacy-source", "KYBERN_IMPORT_MEDIA_SOURCE_PREFIX=legacy/", "KYBERN_IMPORT_MEDIA_TARGET_BUCKET=legacy-target", "KYBERN_IMPORT_MEDIA_TARGET_PREFIX=legacy-imports/", "KYBERN_IMPORT_MEDIA_ENDPOINT="+server.URL, "AWS_ACCESS_KEY_ID=synthetic-key", "AWS_SECRET_ACCESS_KEY=synthetic-secret", "AWS_REGION=us-east-1", "AWS_EC2_METADATA_DISABLED=true", "AWS_MAX_ATTEMPTS=1", "AWS_CONFIG_FILE=/dev/null", "AWS_SHARED_CREDENTIALS_FILE=/dev/null")
	for i, e := range mediaEnv {
		if strings.HasPrefix(e, "KYBERN_IMPORT_DATABASE_URL=") {
			mediaEnv[i] = e + "&default_transaction_read_only=on"
		}
	}
	dir := t.TempDir()
	manifest, signature := filepath.Join(dir, "media.json"), filepath.Join(dir, "media.sig")
	write := func() {
		t.Helper()
		raw, _ := json.Marshal(c)
		if err := os.WriteFile(manifest, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(signature, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, raw))), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	fingerprint := func() string {
		t.Helper()
		var s string
		if err := target.QueryRow(ctx, `SELECT md5(COALESCE(string_agg(v,E'\n' ORDER BY v),'')) FROM (SELECT row_to_json(a)::text v FROM academy.legacy_assignment_results a UNION ALL SELECT row_to_json(a)::text FROM academy.legacy_assignment_definitions a UNION ALL SELECT row_to_json(a)::text FROM shared.legacy_id_mappings a UNION ALL SELECT row_to_json(a)::text FROM shared.import_runs a UNION ALL SELECT row_to_json(a)::text FROM shared.import_checkpoints a UNION ALL SELECT row_to_json(a)::text FROM shared.import_completions a UNION ALL SELECT row_to_json(a)::text FROM shared.outbox_events a) s`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	run := func(command string, success bool) AssignmentMediaCopyReport {
		t.Helper()
		before := fingerprint()
		cmd := exec.CommandContext(ctx, binary, command, manifest, signature)
		cmd.Env = mediaEnv
		var out, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diag
		err := cmd.Run()
		if (err == nil) != success {
			t.Fatalf("media %s success=%t: %v output=%s diagnostics=%s", command, success, err, &out, &diag)
		}
		if fingerprint() != before {
			t.Fatal("media command changed database")
		}
		for _, secret := range []string{"private-assignment-file", "history.pdf", c.ResultSourceIDs[0], "synthetic-secret"} {
			if strings.Contains(out.String()+diag.String(), secret) {
				t.Fatal("private CLI output")
			}
		}
		var r AssignmentMediaCopyReport
		if out.Len() > 0 && json.Unmarshal(out.Bytes(), &r) != nil {
			t.Fatal("invalid media aggregate report")
		}
		return r
	}
	run("copy-assignment-media", false)
	r := run("validate-assignment-media-copy", true)
	if r.SourceVerified != 1 || r.Copied != 0 || r.LearnerDeliveryEnabled || r.FullMigrationComplete {
		t.Fatalf("validation wrote or overclaimed: %+v", r)
	}
	c.Version = 2
	write()
	original := c.Files[0]
	c.Files[0].SourceETag = `"stale-etag"`
	write()
	run("copy-assignment-media", false)
	c.Files[0] = original
	c.Files[0].SourceVersionID = "wrong-version"
	write()
	run("copy-assignment-media", false)
	c.Files[0] = original
	c.Files[0].SourceContentType = "text/plain"
	write()
	run("copy-assignment-media", false)
	c.Files[0] = original
	c.Files[0].Disposition = "hold"
	c.Files[0].HoldReason = "missing_evidence"
	c.Files[0].SourceETag = ""
	c.Files[0].SourceVersionID = ""
	c.Files[0].SourceContentType = ""
	c.Files[0].Filename = ""
	c.Files[0].ContentType = ""
	c.Files[0].SizeBytes = 0
	c.Files[0].SHA256 = ""
	write()
	held := run("validate-assignment-media-copy", true)
	if held.Held != 1+holdCount || held.SelectedObjectsVerified {
		t.Fatal("held references claimed verified")
	}
	run("copy-assignment-media", false)
	c.Files[0] = original
	c.Files[0].SourceKey = "legacy/wrong-file"
	write()
	run("copy-assignment-media", false)
	c.Files[0] = original
	c.Files[0].SHA256 = strings.Repeat("0", 64)
	write()
	run("copy-assignment-media", false)
	c.Files[0] = original
	write()
	mu.Lock()
	if puts != 0 || sourceWrites != 0 {
		t.Fatal("validation/rejection wrote objects")
	}
	failAfterPut = true
	mu.Unlock()
	failed := run("copy-assignment-media", false) // object may exist despite a lost/failed response
	if !failed.PartialStagingPossible {
		t.Fatal("failed external write implied rollback")
	}
	mu.Lock()
	if len(objects) != 1 {
		t.Fatal("ambiguous object fixture missing")
	}
	mu.Unlock()
	r = run("copy-assignment-media", true)
	if r.Reused != 1 || r.Copied != 0 || r.Held != holdCount || r.SelectedObjectsVerified != (holdCount == 0) || !r.SubmissionReferencesVerified || r.LearnerDeliveryEnabled || r.FullMigrationComplete {
		t.Fatalf("retry failed or overclaimed: %+v", r)
	}
	r = run("verify-assignment-media-copy", true)
	if r.TargetVerified != 1 || r.SourceVerified != 0 {
		t.Fatalf("read-only verification: %+v", r)
	}
	c.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	write()
	run("verify-assignment-media-copy", true)
	mu.Lock()
	corruptGet = true
	mu.Unlock()
	run("verify-assignment-media-copy", false)
	run("copy-assignment-media", false)
	mu.Lock()
	corruptGet = false
	mu.Unlock()
	// A matching filename/size/hash is insufficient without this run's marker.
	objectKey := "/legacy-target/" + c.targetKey(c.Files[0])
	mu.Lock()
	object := objects[objectKey]
	saved := object.headers.Get("X-Amz-Meta-Migration-Intent-Sha256")
	object.headers.Set("X-Amz-Meta-Migration-Intent-Sha256", strings.Repeat("0", 64))
	objects[objectKey] = object
	mu.Unlock()
	run("copy-assignment-media", false)
	mu.Lock()
	object.headers.Set("X-Amz-Meta-Migration-Intent-Sha256", saved)
	objects[objectKey] = object
	mu.Unlock()
	mu.Lock()
	object.headers.Set("X-Amz-Server-Side-Encryption", "")
	objects[objectKey] = object
	mu.Unlock()
	run("verify-assignment-media-copy", false)
	mu.Lock()
	object.headers.Set("X-Amz-Server-Side-Encryption", "AES256")
	objects[objectKey] = object
	mu.Unlock()
	testAssignmentMediaBindingCLI(t, c, binary, mediaEnv, key, target, manifest, signature, server.URL, body, func(on bool) { mu.Lock(); corruptGet = on; mu.Unlock() })
	if _, err := target.Exec(ctx, `DELETE FROM auth.role_permissions rp USING auth.roles r,auth.permissions p WHERE rp.role_id=r.id AND rp.permission_id=p.id AND r.role_key='migration.reviewer' AND p.permission_key='academy.legacy_learning.apply'`); err != nil {
		t.Fatal(err)
	}
	run("verify-assignment-media-copy", false)
	if _, err := target.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT r.id,p.id FROM auth.roles r,auth.permissions p WHERE r.role_key='migration.reviewer' AND p.permission_key='academy.legacy_learning.apply'`); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if sourceWrites != 0 || puts != 1 || sourceGets < 2 || missingRequests != 0 {
		t.Fatalf("source mutation/overwrite detected: sourceWrites=%d puts=%d gets=%d", sourceWrites, puts, sourceGets)
	}
	if holdCount == 1 {
		t.Log("fixture media: one object written and byte-verified; held position was never requested")
	}
	t.Log("media: compiled CLI + read-only genuine parent PostgreSQL + real S3 SDK HTTP; physical source/target bytes, lost-response retry, corruption, provenance and current authority verified; no learner publication")
}
