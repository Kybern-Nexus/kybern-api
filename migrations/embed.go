// Package migrations exposes the repository's SQL migrations as an embedded
// filesystem. Embedding keeps the migration executable independent of its
// working directory and ensures the deployed binary contains the exact SQL it
// was built and tested with.
package migrations

import "embed"

// Files contains every versioned up and down SQL migration.
//
//go:embed *.sql
var Files embed.FS
