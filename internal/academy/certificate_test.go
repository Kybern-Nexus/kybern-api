package academy

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

type certificateStoreStub struct {
	id    string
	actor *UserID
	calls int
}

func (s *certificateStoreStub) FindCertificate(_ context.Context, id string, actor *UserID) (Certificate, error) {
	s.id, s.actor = id, actor
	s.calls++
	return Certificate{ID: id}, nil
}
func TestCertificateServiceScopesAndValidatesReads(t *testing.T) {
	store := &certificateStoreStub{}
	service := NewCertificateService(store)
	id := "c1000000-0000-4000-8000-000000000001"
	actor := UserID("c1000000-0000-4000-8000-000000000002")
	if _, err := service.Mine(context.Background(), actor, EnrollmentID(id)); err != nil || store.actor == nil || *store.actor != actor {
		t.Fatalf("owner scope: %v", err)
	}
	if _, err := service.Verify(context.Background(), id); err != nil || store.actor != nil {
		t.Fatalf("public scope: %v", err)
	}
	calls := store.calls
	if _, err := service.Verify(context.Background(), "invalid"); !errors.Is(err, ErrCapstoneNotFound) || store.calls != calls {
		t.Fatalf("invalid lookup: %v", err)
	}
	if _, err := service.Mine(context.Background(), actor, "invalid"); !errors.Is(err, ErrInvalidModel) || store.calls != calls {
		t.Fatalf("invalid enrollment: %v", err)
	}
}
func TestCertificatePDF(t *testing.T) {
	value := Certificate{ID: "c1000000-0000-4000-8000-000000000001", GraduateName: "Tómi Adéyẹmí", CourseName: "Cloud & DevOps Engineering", AwardedAt: time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)}
	data, err := CertificatePDF(value)
	if err != nil || !bytes.HasPrefix(data, []byte("%PDF-")) || !bytes.Contains(data, []byte("/Type /Page")) {
		t.Fatalf("PDF render: %v", err)
	}
	// Opt-in synthetic artifact for visual inspection; never writes a real award.
	if path := os.Getenv("CERTIFICATE_PREVIEW_PATH"); path != "" {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	value.GraduateName = "Unsupported \U0001f680"
	if _, err := CertificatePDF(value); !errors.Is(err, ErrCapstoneUnavailable) {
		t.Fatalf("unsupported name glyph did not fail safely: %v", err)
	}
}
