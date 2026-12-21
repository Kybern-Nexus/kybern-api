package main

import (
	"context"
	"testing"
)

func TestAssignmentMediaRuntimeFailsClosed(t *testing.T) {
	for _, endpoint := range []string{"http://storage.example.test", "http://localhost:9000", "https://user:secret@storage.example.test", "https://storage.example.test?key=secret", "https://storage.example.test/prefix", "file:///private/file"} {
		t.Run(endpoint, func(t *testing.T) {
			env := map[string]string{"KYBERN_IMPORT_MEDIA_ENABLED": "true", "AWS_REGION": "us-east-1", "KYBERN_IMPORT_MEDIA_SOURCE_BUCKET": "legacy-source", "KYBERN_IMPORT_MEDIA_SOURCE_PREFIX": "legacy/", "KYBERN_IMPORT_MEDIA_TARGET_BUCKET": "legacy-target", "KYBERN_IMPORT_MEDIA_TARGET_PREFIX": "legacy-imports/", "KYBERN_IMPORT_MEDIA_ENDPOINT": endpoint}
			if _, _, _, err := assignmentMediaStorage(context.Background(), func(k string) string { return env[k] }); err == nil {
				t.Fatal("unsafe runtime endpoint accepted")
			}
		})
	}
	if _, _, _, err := assignmentMediaStorage(context.Background(), func(string) string { return "" }); err == nil {
		t.Fatal("disabled migration media enabled implicitly")
	}
}
