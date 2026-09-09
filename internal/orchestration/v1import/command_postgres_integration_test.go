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

	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestV1ImportCommandAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	source := newSourceFixture(t)
	target := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	sourcePool, targetPool := source.OpenPool(t), target.OpenPool(t)
	config := validConfig()
	config.SourceDatabase = source.Name()
	config.TargetDatabase = target.Name()
	seedActor(t, targetPool, config.ActorID)
	if _, err := sourcePool.Exec(ctx, `INSERT INTO public.contacts(first_name,last_name,email,message,created_at,id) VALUES ('Live','Verifier','live@example.test','Verify the actual importer executable.',$1,'10')`, config.CutoverAt.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Build and run the same executable an operator uses, including signature
	// files, trusted review key, environment selection and process exit status.
	directory := t.TempDir()
	binary := filepath.Join(directory, "import-v1")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../../cmd/import-v1")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build importer: %v %s", err, output)
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	environment := make([]string, 0)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "KYBERN_V1_DATABASE_URL=") && !strings.HasPrefix(entry, "KYBERN_IMPORT_") {
			environment = append(environment, entry)
		}
	}
	environment = append(environment, "KYBERN_V1_DATABASE_URL="+source.URL(), "KYBERN_IMPORT_DATABASE_URL="+target.URL(), "KYBERN_IMPORT_REVIEW_KEY="+base64.StdEncoding.EncodeToString(public))
	run := func(args ...string) ([]byte, error) {
		command := exec.CommandContext(ctx, binary, args...)
		command.Env = environment
		return command.CombinedOutput()
	}
	inspection, err := run("inspect")
	if err != nil {
		t.Fatalf("inspect: %v %s", err, inspection)
	}
	var snapshot Snapshot
	if err := json.Unmarshal(inspection, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Rows != 1 {
		t.Fatalf("inspect count=%d", snapshot.Rows)
	}
	config.SourceRows = snapshot.Rows
	config.SourceSHA256 = snapshot.SHA256
	raw, _ := json.MarshalIndent(config, "", "  ")
	configPath, signaturePath := filepath.Join(directory, "reviewed.json"), filepath.Join(directory, "reviewed.sig")
	if err := os.WriteFile(configPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(signaturePath, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(private, raw))), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"validate", "apply", "apply"} {
		output, err := run(mode, configPath, signaturePath)
		if err != nil {
			t.Fatalf("%s: %v %s", mode, err, output)
		}
		var report Report
		if err := json.Unmarshal(output, &report); err != nil {
			t.Fatal(err)
		}
		if report.FullMigrationComplete || report.Validated != 1 {
			t.Fatalf("invalid CLI report %s", output)
		}
		t.Logf("live CLI %s: %s", mode, output)
	}
	var count, mappings, events int
	if err := targetPool.QueryRow(ctx, `SELECT (SELECT count(*) FROM consulting.leads),(SELECT count(*) FROM shared.legacy_id_mappings),(SELECT count(*) FROM shared.outbox_events)`).Scan(&count, &mappings, &events); err != nil {
		t.Fatal(err)
	}
	if count != 1 || mappings != 1 || events != 0 {
		t.Fatalf("live counts=%d/%d/%d", count, mappings, events)
	}
	// New processes resume durable receipts, not in-memory runner state. The
	// first row already exists from v1 mode; the next batch fails and is retried.
	if _, err := sourcePool.Exec(ctx, `INSERT INTO public.contacts(first_name,last_name,email,message,created_at,id) VALUES ('Second','Verifier','second@example.test','Verify checkpoint recovery.',$1,'20')`, config.CutoverAt.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	inspection, err = run("inspect")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(inspection, &snapshot); err != nil {
		t.Fatal(err)
	}
	config.Version, config.BatchSize = 2, 1
	config.SourceRows, config.SourceSHA256 = snapshot.Rows, snapshot.SHA256
	raw, _ = json.MarshalIndent(config, "", "  ")
	if err := os.WriteFile(configPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(signaturePath, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(private, raw))), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := targetPool.Exec(ctx, `ALTER TABLE consulting.leads ADD CONSTRAINT cli_fail_batch CHECK(first_name <> 'Second')`); err != nil {
		t.Fatal(err)
	}
	output, err := run("apply", configPath, signaturePath)
	if err == nil {
		t.Fatal("forced CLI batch failure succeeded")
	}
	var partial Report
	if err := json.Unmarshal(bytes.SplitN(output, []byte("\n"), 2)[0], &partial); err != nil {
		t.Fatalf("failed CLI report: %v %s", err, output)
	}
	if partial.Status != "interrupted" || partial.Replayed != 1 || partial.Processed != 1 || partial.CommittedBatches != 1 {
		t.Fatalf("failed CLI counts: %s", output)
	}
	t.Logf("live CLI interrupted: %s", output)
	if _, err := targetPool.Exec(ctx, `ALTER TABLE consulting.leads DROP CONSTRAINT cli_fail_batch`); err != nil {
		t.Fatal(err)
	}
	output, err = run("apply", configPath, signaturePath)
	if err != nil {
		t.Fatalf("CLI resume: %v %s", err, output)
	}
	var resumed Report
	if err := json.Unmarshal(output, &resumed); err != nil {
		t.Fatal(err)
	}
	if resumed.Resumed != 1 || resumed.Inserted != 1 || resumed.Processed != 2 || resumed.CommittedBatches != 2 {
		t.Fatalf("CLI resume report: %s", output)
	}
	t.Logf("live CLI resumed: %s", output)
	if err := targetPool.QueryRow(ctx, `SELECT (SELECT count(*) FROM consulting.leads),(SELECT count(*) FROM shared.legacy_id_mappings),(SELECT count(*) FROM shared.outbox_events)`).Scan(&count, &mappings, &events); err != nil {
		t.Fatal(err)
	}
	if count != 2 || mappings != 2 || events != 0 {
		t.Fatalf("resumed CLI counts=%d/%d/%d", count, mappings, events)
	}
	if err := os.WriteFile(configPath, append(raw, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := run("apply", configPath, signaturePath); err == nil || !strings.Contains(string(output), ErrConfig.Error()) {
		t.Fatalf("tampered configuration accepted: %v %s", err, output)
	}
	// The source remains untouched by all command modes.
	again, err := run("inspect")
	if err != nil || string(again) != string(inspection) {
		t.Fatalf("source changed: %v", err)
	}
}
