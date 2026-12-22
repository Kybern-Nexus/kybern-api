// Package media supplies private object storage without product authorization rules.
package media

import (
	"context"
	"errors"
	"io"
)

var ErrMismatch = errors.New("stored media does not match the submission")
var ErrNotFound = errors.New("stored media is absent")

type Metadata struct {
	Filename              string
	ContentType           string
	SizeBytes             int64
	SHA256                string
	MigrationRunID        string
	MigrationIntentSHA256 string
}

// Storage objects are immutable: Put must reject an existing key. No browser
// receives write credentials or a reusable object URL.
type Storage interface {
	Put(context.Context, string, Metadata, io.ReadSeeker) error
	Verify(context.Context, string, Metadata) error
	Open(context.Context, string, Metadata) (io.ReadCloser, error)
}
