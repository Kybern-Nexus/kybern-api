// Package mediastore supplies an isolated S3 HTTP fixture, never a real bucket.
package mediastore

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/media"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type object struct {
	body    []byte
	headers http.Header
}

func New(t *testing.T) media.Storage {
	t.Helper()
	var mu sync.Mutex
	objects := map[string]object{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") == "" {
			http.Error(w, "unsigned", 403)
			return
		}
		key := r.URL.Path
		o, exists := objects[key]
		switch r.Method {
		case "PUT":
			if r.Header.Get("If-None-Match") != "*" || r.Header.Get("X-Amz-Server-Side-Encryption") != "AES256" {
				http.Error(w, "unsafe write", 400)
				return
			}
			if exists {
				http.Error(w, "exists", 412)
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "read failed", 400)
				return
			}
			headers := http.Header{}
			for _, name := range []string{"Content-Type", "X-Amz-Meta-Filename", "X-Amz-Meta-Sha256"} {
				headers.Set(name, r.Header.Get(name))
			}
			hash := sha256.Sum256(body)
			headers.Set("ETag", fmt.Sprintf("\"%x\"", hash))
			objects[key] = object{body: body, headers: headers}
			w.WriteHeader(200)
		case "HEAD", "GET":
			if !exists {
				http.Error(w, "missing", 404)
				return
			}
			if r.Method == "GET" && r.Header.Get("If-Match") != o.headers.Get("ETag") {
				http.Error(w, "precondition required", 412)
				return
			}
			for k, v := range o.headers {
				w.Header()[k] = v
			}
			w.Header().Set("Content-Length", fmtSize(len(o.body)))
			w.WriteHeader(200)
			if r.Method == "GET" {
				_, _ = w.Write(o.body)
			}
		default:
			http.Error(w, "method", 405)
		}
	}))
	t.Cleanup(server.Close)
	client := s3.New(s3.Options{Region: "us-east-1", BaseEndpoint: aws.String(server.URL), UsePathStyle: true, Credentials: credentials.NewStaticCredentialsProvider("synthetic-key", "synthetic-secret", "")})
	storage, err := media.NewS3(client, "test-private")
	if err != nil {
		t.Fatal(err)
	}
	return storage
}

// Keep this fixture independent of application clocks, databases and credentials.
func fmtSize(n int) string { return strconv.Itoa(n) }
