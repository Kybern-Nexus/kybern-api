package identity

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestSecurityAuditRecordAcceptsOnlyBoundedSafeMetadata(t *testing.T) {
	userID := testUserID
	credentialID := testCredentialID
	sessionID := testSessionID
	familyID := testSessionFamilyID
	record := SecurityAuditRecord{
		Operation:       SecurityOperationLogin,
		Outcome:         SecurityOutcomeSuccess,
		Reason:          SecurityReasonAuthenticated,
		UserID:          &userID,
		CredentialID:    &credentialID,
		SessionID:       &sessionID,
		SessionFamilyID: &familyID,
		ClientIP:        "192.0.2.10",
		UserAgent:       "Kybern security test",
		OccurredAt:      testTime(),
	}
	if err := record.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("marshal security audit record: %v", err)
	}
	for _, sensitive := range []string{
		"submitted@example.com",
		"correct horse battery staple",
		"raw-session-secret",
		"raw-csrf-secret",
		"one-time-token",
	} {
		if strings.Contains(string(encoded), sensitive) {
			t.Errorf("security audit payload contains sensitive value %q", sensitive)
		}
	}
}

func TestSecurityAuditRecordRejectsUnboundedOrInvalidValues(t *testing.T) {
	valid := SecurityAuditRecord{
		Operation:  SecurityOperationLogin,
		Outcome:    SecurityOutcomeFailure,
		Reason:     SecurityReasonInvalidCredentials,
		OccurredAt: testTime(),
	}
	tests := []struct {
		name   string
		mutate func(*SecurityAuditRecord)
	}{
		{"operation", func(record *SecurityAuditRecord) { record.Operation = "unknown" }},
		{"outcome", func(record *SecurityAuditRecord) { record.Outcome = "unknown" }},
		{"reason", func(record *SecurityAuditRecord) { record.Reason = "unknown_reason" }},
		{"client IP", func(record *SecurityAuditRecord) { record.ClientIP = "not-an-ip" }},
		{"user agent", func(record *SecurityAuditRecord) { record.UserAgent = strings.Repeat("x", maxUserAgentLength+1) }},
		{"revoked sessions", func(record *SecurityAuditRecord) { record.RevokedSessions = -1 }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			record := valid
			test.mutate(&record)
			if err := record.Validate(); !errors.Is(err, ErrInvalidModel) {
				t.Fatalf("Validate() error = %v, want ErrInvalidModel", err)
			}
		})
	}
}

func TestSecurityAuditAnonymousSubjectDoesNotContainLoginAddress(t *testing.T) {
	if got := securityAuditSubject(nil); got != securityAnonymousSubject {
		t.Fatalf("anonymous subject = %q", got)
	}
	if strings.Contains(securityAuditSubject(nil), "@") {
		t.Error("anonymous security subject resembles an email address")
	}
}
