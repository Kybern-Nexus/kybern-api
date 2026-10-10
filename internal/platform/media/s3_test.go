package media_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/media"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/mediastore"
)

func TestS3PrivateImmutableRoundTrip(t *testing.T) {
	storage := mediastore.New(t)
	contents := []byte("%PDF-1.7\nSynthetic document\n%%EOF")
	hash := sha256.Sum256(contents)
	metadata := media.Metadata{Filename: "evidence – review.pdf", ContentType: "application/pdf", SizeBytes: int64(len(contents)), SHA256: hex.EncodeToString(hash[:])}
	key := "assignments/synthetic-learner/synthetic-assignment/synthetic-object"
	if err := storage.Put(t.Context(), key, metadata, bytes.NewReader(contents)); err != nil {
		t.Fatal(err)
	}
	if err := storage.Put(t.Context(), key, metadata, bytes.NewReader(contents)); err == nil {
		t.Fatal("overwriting an immutable key succeeded")
	}
	if err := storage.Verify(t.Context(), key, metadata); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*media.Metadata){func(m *media.Metadata) { m.SizeBytes++ }, func(m *media.Metadata) { m.ContentType = "text/html" }, func(m *media.Metadata) { m.Filename = "other.pdf" }, func(m *media.Metadata) { m.SHA256 = strings.Repeat("a", 64) }} {
		bad := metadata
		change(&bad)
		if err := storage.Verify(t.Context(), key, bad); !errors.Is(err, media.ErrMismatch) {
			t.Fatalf("metadata mismatch: %v", err)
		}
		if body, err := storage.Open(t.Context(), key, bad); err == nil {
			body.Close()
			t.Fatal("read with false metadata succeeded")
		}
	}
	body, err := storage.Open(t.Context(), key, metadata)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	got, err := io.ReadAll(body)
	if err != nil || !bytes.Equal(got, contents) {
		t.Fatal("private bytes changed")
	}
}
func TestS3ConfigurationFailsClosed(t *testing.T) {
	t.Setenv("MEDIA_S3_ENABLED", "false")
	t.Setenv("MEDIA_S3_BUCKET", "")
	t.Setenv("AWS_REGION", "")
	if storage, err := media.LoadS3(context.Background(), "production"); err != nil || storage != nil {
		t.Fatal("disabled media inspected missing config")
	}
	t.Setenv("MEDIA_S3_ENABLED", "yes")
	if _, err := media.LoadS3(context.Background(), "production"); err == nil {
		t.Fatal("invalid enable flag accepted")
	}
	t.Setenv("MEDIA_S3_ENABLED", "true")
	if _, err := media.LoadS3(context.Background(), "production"); err == nil {
		t.Fatal("missing bucket and region accepted")
	}
	t.Setenv("MEDIA_S3_BUCKET", "test-private")
	t.Setenv("AWS_REGION", "us-east-1")
	for _, endpoint := range []string{"http://storage.example.test", "http://localhost:9000", "https://user:secret@storage.example.test", "https://storage.example.test?key=secret"} {
		t.Setenv("MEDIA_S3_ENDPOINT", endpoint)
		if _, err := media.LoadS3(context.Background(), "production"); err == nil {
			t.Fatal("unsafe production endpoint accepted")
		}
	}
}
