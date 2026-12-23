// Package v1import coordinates reviewed V1 imports through domain-owned models.
// Contacts and explicitly reviewed Identity stages support isolated rehearsals.
package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	migrationdocs "github.com/Kybern-Nexus/kybern-api/docs/migration"
	"github.com/google/uuid"
)

const Scope = "consulting_contacts"
const MaxConfigBytes = 16384

var (
	ErrConfig      = errors.New("invalid or untrusted import configuration")
	ErrSource      = errors.New("source schema or snapshot does not match reviewed configuration")
	ErrTarget      = errors.New("target must be a migrated rehearsal database with an authorized actor")
	ErrInvalidRow  = errors.New("source contains invalid contacts; import blocked")
	ErrConflict    = errors.New("imported record or identifier conflicts with stored state")
	ErrBusy        = errors.New("another import for this stage is running")
	ErrUnavailable = errors.New("import dependency unavailable")
)

type Config struct {
	Version        int       `json:"version"`
	BatchSize      int       `json:"batch_size,omitempty"`
	Scope          string    `json:"scope"`
	RunID          string    `json:"run_id"`
	Namespace      string    `json:"namespace"`
	ActorID        string    `json:"actor_id"`
	SourceCommit   string    `json:"source_commit"`
	MigrationTree  string    `json:"migration_tree"`
	SourceDatabase string    `json:"source_database"`
	TargetDatabase string    `json:"target_database"`
	CutoverAt      time.Time `json:"cutover_at"`
	ExpiresAt      time.Time `json:"expires_at"`
	SourceRows     int64     `json:"source_rows"`
	SourceSHA256   string    `json:"source_sha256"`
}

func (config Config) sourcePin() (string, string) {
	return config.SourceCommit, config.MigrationTree
}

// VerifiedConfig can only be constructed by checking the exact signed bytes.
// The trusted key is supplied separately by the operator, never by the config.
type VerifiedConfig struct {
	config   Config
	verified bool
}

func VerifyConfig(raw, signature []byte, key ed25519.PublicKey, now time.Time) (VerifiedConfig, error) {
	if len(raw) == 0 || len(raw) > MaxConfigBytes || len(key) != ed25519.PublicKeySize ||
		len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, raw, signature) {
		return VerifiedConfig{}, ErrConfig
	}
	var config Config
	if !uniqueFields(raw) {
		return VerifiedConfig{}, ErrConfig
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return VerifiedConfig{}, ErrConfig
	}
	if decoder.Decode(new(any)) != io.EOF {
		return VerifiedConfig{}, ErrConfig
	}
	if err := config.validate(now); err != nil {
		return VerifiedConfig{}, err
	}
	return VerifiedConfig{config: config, verified: true}, nil
}

// Reject duplicate top-level fields so a reviewer cannot see a different
// run/target/expiry than the value the JSON decoder ultimately consumes.
func uniqueFields(raw []byte) bool {
	return uniqueFieldsAt(raw, 0)
}

func uniqueFieldsAt(raw []byte, depth int) bool {
	if depth > 16 {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if !uniqueObject(decoder, depth) {
		return false
	}
	return decoder.Decode(new(any)) == io.EOF
}

func uniqueObject(decoder *json.Decoder, depth int) bool {
	opening, err := decoder.Token()
	if err != nil || opening != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		key, ok := token.(string)
		if !ok || key != strings.ToLower(key) || seen[key] {
			return false
		}
		seen[key] = true
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return false
		}
		if !uniqueNested(value, depth+1) {
			return false
		}
	}
	closing, err := decoder.Token()
	return err == nil && closing == json.Delim('}')
}

func uniqueNested(raw json.RawMessage, depth int) bool {
	if depth > 16 {
		return false
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return false
	}
	if raw[0] == '{' {
		return uniqueFieldsAt(raw, depth)
	}
	if raw[0] == '[' {
		var values []json.RawMessage
		if json.Unmarshal(raw, &values) != nil {
			return false
		}
		for _, value := range values {
			if !uniqueNested(value, depth+1) {
				return false
			}
		}
	}
	return true
}

func (config Config) validate(now time.Time) error {
	digest, err := hex.DecodeString(config.SourceSHA256)
	validMode := config.Version == 1 && config.BatchSize == 0 || config.Version == 2 && config.BatchSize >= 1 && config.BatchSize <= 1000
	if !validMode || config.Scope != Scope || !canonicalUUID(config.RunID) ||
		!canonicalUUID(config.Namespace) || !canonicalUUID(config.ActorID) ||
		!supportedSourcePin(config.SourceCommit, config.MigrationTree) ||
		!validDatabaseName(config.SourceDatabase) || !rehearsalDatabase(config.TargetDatabase) ||
		config.SourceDatabase == config.TargetDatabase || config.CutoverAt.IsZero() ||
		now.IsZero() || !config.ExpiresAt.After(now) || config.ExpiresAt.Before(config.CutoverAt) ||
		config.SourceRows < 0 || err != nil || len(digest) != 32 ||
		hex.EncodeToString(digest) != config.SourceSHA256 {
		return ErrConfig
	}
	return nil
}

// Renewal requires a new valid signature, but may extend the approval window
// without changing the identity of an interrupted run. Every other field binds
// the checkpoint to its original reviewed source, target and transformation.
func (config Config) intentDigest() [32]byte {
	config.ExpiresAt = time.Time{}
	config.CutoverAt = config.CutoverAt.UTC()
	raw, _ := json.Marshal(config)
	return sha256.Sum256(append([]byte("kybern-v1/import-intent/v2\x00"), raw...))
}

func canonicalUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}

func validDatabaseName(value string) bool {
	if len(value) == 0 || len(value) > 63 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

func rehearsalDatabase(value string) bool {
	return validDatabaseName(value) && (strings.HasPrefix(value, "kybern_rehearsal_") || strings.HasPrefix(value, "kybern_test_"))
}

type manifest struct {
	Commit        string              `json:"commit"`
	MigrationTree string              `json:"migration_tree"`
	Version       int                 `json:"materialized_version"`
	Tables        map[string][]string `json:"tables"`
}

func sourceManifest() manifest {
	var value manifest
	if err := json.Unmarshal(migrationdocs.V1SchemaManifest, &value); err != nil {
		panic("invalid embedded V1 inventory")
	}
	return value
}

// Schema 34 is based on the deployed V1 API revision. Migrations 33–34
// widen URL types and add exactly two capstone fields; the old pin stays
// intact so existing synthetic reviews retain their original meaning.
func productionSourceManifest() manifest {
	m := sourceManifest()
	m.Commit = "402c4c6a111a1cf6acbf187213facf43f585edbd"
	m.MigrationTree = "095dbe4a31433d9e64513cb9713b610db76423c1"
	m.Version = 34
	m.Tables["capstone_projects"] = append(m.Tables["capstone_projects"], "student_comment", "updated_at")
	return m
}

func supportedSourcePin(commit, tree string) bool {
	for _, m := range []manifest{sourceManifest(), productionSourceManifest()} {
		if m.Commit == commit && m.MigrationTree == tree {
			return true
		}
	}
	return false
}
