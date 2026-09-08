package migration_test

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

type v1SchemaManifest struct {
	Repository          string              `json:"repository"`
	Commit              string              `json:"commit"`
	MigrationTree       string              `json:"migration_tree"`
	MaterializedVersion int                 `json:"materialized_version"`
	Tables              map[string][]string `json:"tables"`
}

func TestV1FieldMappingCoversPinnedSchema(t *testing.T) {
	t.Parallel()

	repositoryRoot := migrationRepositoryRoot(t)
	manifestPath := filepath.Join(repositoryRoot, "docs", "migration", "v1-schema-manifest.json")
	mappingPath := filepath.Join(repositoryRoot, "docs", "migration", "v1-to-v2-field-map.tsv")
	v2Tables := migrationV2Tables(t, repositoryRoot)

	manifestData, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read V1 schema manifest: %v", err)
	}

	var manifest v1SchemaManifest
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatalf("decode V1 schema manifest: %v", err)
	}
	if manifest.Repository == "" || len(manifest.Commit) != 40 || len(manifest.MigrationTree) != 40 || manifest.MaterializedVersion <= 0 {
		t.Fatalf("schema manifest must pin repository, commit, migration tree, and positive version: %+v", manifest)
	}

	expected := make(map[string]struct{})
	for table, columns := range manifest.Tables {
		if table == "" || len(columns) == 0 {
			t.Fatalf("schema manifest contains an empty table entry: %q", table)
		}
		for _, column := range columns {
			key := table + "." + column
			if _, duplicate := expected[key]; duplicate {
				t.Fatalf("schema manifest contains duplicate field %s", key)
			}
			expected[key] = struct{}{}
		}
	}

	mappingFile, err := os.Open(mappingPath)
	if err != nil {
		t.Fatalf("open V1-to-V2 field mapping: %v", err)
	}
	defer mappingFile.Close()

	reader := csv.NewReader(mappingFile)
	reader.Comma = '\t'
	reader.FieldsPerRecord = 5
	reader.ReuseRecord = false

	header, err := reader.Read()
	if err != nil {
		t.Fatalf("read mapping header: %v", err)
	}
	wantHeader := []string{"source_table", "source_column", "action", "v2_target", "rule"}
	if !reflect.DeepEqual(header, wantHeader) {
		t.Fatalf("unexpected mapping header: got %q want %q", header, wantHeader)
	}

	allowedActions := map[string]struct{}{
		"archive":   {},
		"derive":    {},
		"discard":   {},
		"map":       {},
		"reconcile": {},
		"reference": {},
	}
	actual := make(map[string]struct{})
	for line := 2; ; line++ {
		record, readErr := reader.Read()
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			t.Fatalf("read mapping line %d: %v", line, readErr)
		}

		table, column, action, targets, rule := record[0], record[1], record[2], record[3], record[4]
		key := table + "." + column
		if table == "" || column == "" || strings.TrimSpace(rule) == "" {
			t.Fatalf("mapping line %d has an empty required value: %q", line, record)
		}
		if _, ok := allowedActions[action]; !ok {
			t.Fatalf("mapping line %d has unsupported action %q", line, action)
		}
		if _, duplicate := actual[key]; duplicate {
			t.Fatalf("mapping contains duplicate source field %s", key)
		}
		actual[key] = struct{}{}
		if _, known := expected[key]; !known {
			t.Fatalf("mapping contains field outside the pinned V1 schema: %s", key)
		}
		if err := validateMigrationTargets(action, targets, v2Tables); err != nil {
			t.Fatalf("mapping line %d (%s): %v", line, key, err)
		}
	}

	missing := setDifference(expected, actual)
	extra := setDifference(actual, expected)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("mapping does not exactly cover pinned schema; missing=%v extra=%v", missing, extra)
	}
	if len(manifest.Tables) != 30 || len(actual) != 243 {
		t.Fatalf("unexpected pinned V1 schema size: tables=%d fields=%d", len(manifest.Tables), len(actual))
	}
}

func migrationRepositoryRoot(t *testing.T) string {
	t.Helper()
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve mapping contract test path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(currentFile), "..", "..", ".."))
}

func validateMigrationTargets(action, targets string, v2Tables map[string]struct{}) error {
	if action == "discard" {
		if targets != "none" {
			return fmt.Errorf("discard action must target none, got %q", targets)
		}
		return nil
	}
	if targets == "" || targets == "none" {
		return fmt.Errorf("action %q requires an explicit target", action)
	}
	for _, target := range strings.Split(targets, ";") {
		if target == "legacy_id_map" || strings.HasPrefix(target, "legacy_") {
			continue
		}
		parts := strings.Split(target, ".")
		if len(parts) < 2 {
			return fmt.Errorf("target %q must identify a V2 schema object or named legacy artifact", target)
		}
		switch parts[0] {
		case "academy", "auth", "billing", "consulting", "content", "workforce":
		default:
			return fmt.Errorf("target %q uses an unknown V2 schema", target)
		}
		table := parts[0] + "." + parts[1]
		if _, exists := v2Tables[table]; !exists {
			return fmt.Errorf("target %q names table %q, which is absent from V2 migrations", target, table)
		}
	}
	return nil
}

func migrationV2Tables(t *testing.T, repositoryRoot string) map[string]struct{} {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(repositoryRoot, "migrations", "*.up.sql"))
	if err != nil {
		t.Fatalf("list V2 migrations: %v", err)
	}
	if len(paths) == 0 {
		t.Fatal("no V2 up migrations found")
	}

	createTablePattern := regexp.MustCompile(`(?i)CREATE\s+TABLE(?:\s+IF\s+NOT\s+EXISTS)?\s+([a-z_]+\.[a-z_]+)`)
	tables := make(map[string]struct{})
	for _, path := range paths {
		contents, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("read V2 migration %s: %v", path, readErr)
		}
		for _, match := range createTablePattern.FindAllSubmatch(contents, -1) {
			tables[strings.ToLower(string(match[1]))] = struct{}{}
		}
	}
	return tables
}

func setDifference(left, right map[string]struct{}) []string {
	difference := make([]string, 0)
	for key := range left {
		if _, exists := right[key]; !exists {
			difference = append(difference, key)
		}
	}
	sort.Strings(difference)
	return difference
}
