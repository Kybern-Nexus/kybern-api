// Package migrationdocs embeds the pinned source inventory in the importer.
package migrationdocs

import _ "embed"

// V1SchemaManifest is the reviewed MIG-001 inventory, shared with the coverage test.
//
//go:embed v1-schema-manifest.json
var V1SchemaManifest []byte
