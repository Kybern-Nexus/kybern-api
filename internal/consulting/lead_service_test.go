package consulting

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParseSubmissionKey(t *testing.T) {
	raw := make([]byte, 32)
	for index := range raw {
		raw[index] = 0x42
	}
	canonical := base64.RawURLEncoding.EncodeToString(raw)
	if _, err := ParseSubmissionKey(canonical); err != nil {
		t.Fatalf("ParseSubmissionKey() error = %v", err)
	}
	for _, invalid := range []string{"", canonical + "=", canonical[:42], strings.Repeat("!", 43)} {
		if _, err := ParseSubmissionKey(invalid); !errors.Is(err, ErrInvalidSubmissionKey) {
			t.Errorf("ParseSubmissionKey(%q) error = %v", invalid, err)
		}
	}
}

func TestLeadServiceNormalizesAndCaptures(t *testing.T) {
	store := &leadStoreStub{}
	service, err := NewLeadService(store, fixedLeadIDs{"65000000-0000-4000-8000-000000000001"}, fixedLeadClock{time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	submission, _ := ParseSubmissionKey(base64.RawURLEncoding.EncodeToString(make([]byte, 32)))
	result, err := service.Submit(context.Background(), SubmitLeadInput{
		FirstName: " Ada ", LastName: " Lovelace ", Email: " Ada@Example.com ",
		Company: " Analytical Engines ", Role: " Founder ",
		Message: " We need help designing a reliable platform. ", Submission: submission,
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	if result.Replayed || result.Lead.NormalizedEmail != "ada@example.com" || result.Lead.Status != LeadStatusNew || result.Lead.Version != 1 {
		t.Fatalf("Submit() result = %+v", result)
	}
	if store.value.FirstName != "Ada" || store.value.Message != "We need help designing a reliable platform." || store.value.Payload == (PayloadDigest{}) {
		t.Fatalf("captured lead = %+v", store.value)
	}
}

func TestLeadServiceRejectsInvalidInput(t *testing.T) {
	valid := SubmitLeadInput{FirstName: "Ada", LastName: "Lovelace", Email: "ada@example.com", Message: "We need help designing a reliable platform."}
	tests := []struct {
		name   string
		mutate func(*SubmitLeadInput)
	}{
		{"first name", func(value *SubmitLeadInput) { value.FirstName = "" }},
		{"last name newline", func(value *SubmitLeadInput) { value.LastName = "Love\nlace" }},
		{"email", func(value *SubmitLeadInput) { value.Email = "Ada <ada@example.com>" }},
		{"company", func(value *SubmitLeadInput) { value.Company = strings.Repeat("c", 201) }},
		{"role", func(value *SubmitLeadInput) { value.Role = strings.Repeat("r", 161) }},
		{"message", func(value *SubmitLeadInput) { value.Message = "too short" }},
		{"message control", func(value *SubmitLeadInput) { value.Message = "A valid length message with \x00 control." }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := valid
			test.mutate(&input)
			service, _ := NewLeadService(&leadStoreStub{}, fixedLeadIDs{"65000000-0000-4000-8000-000000000001"}, fixedLeadClock{time.Now()})
			if _, err := service.Submit(context.Background(), input); !errors.Is(err, ErrInvalidLead) {
				t.Fatalf("Submit() error = %v, want ErrInvalidLead", err)
			}
		})
	}
}

type leadStoreStub struct{ value Lead }

func (store *leadStoreStub) CaptureLead(_ context.Context, value Lead) (SubmitLeadResult, error) {
	store.value = value
	return SubmitLeadResult{Lead: value}, nil
}

type fixedLeadIDs struct{ value string }

func (ids fixedLeadIDs) NewID() string { return ids.value }

type fixedLeadClock struct{ value time.Time }

func (clock fixedLeadClock) Now() time.Time { return clock.value }
