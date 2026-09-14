package identity

import (
	"testing"
	"time"
)

func TestPasswordAccountReadiness(t *testing.T) {
	at := time.Now()
	for _, tc := range []struct {
		status   UserStatus
		verified bool
		want     PasswordReadiness
	}{
		{UserStatusSuspended, false, PasswordReadinessSuspended}, {UserStatusSuspended, true, PasswordReadinessSuspended},
		{UserStatusDeactivated, false, PasswordReadinessDeactivated}, {UserStatusDeactivated, true, PasswordReadinessDeactivated},
		{UserStatusPending, false, PasswordReadinessVerificationRequired}, {UserStatusPending, true, PasswordReadinessManualReview},
		{UserStatusActive, false, PasswordReadinessVerificationRequired}, {UserStatusActive, true, ""},
		{"unexpected", true, PasswordReadinessManualReview},
	} {
		u := User{Status: tc.status}
		if tc.verified {
			u.EmailVerifiedAt = &at
		}
		if got := passwordAccountReadiness(u); got != tc.want {
			t.Fatalf("status=%s verified=%v got=%s want=%s", tc.status, tc.verified, got, tc.want)
		}
	}
	if _, err := InspectPasswordReadiness(t.Context(), nil, "invalid"); err != ErrRepositoryUnavailable {
		t.Fatal("nil transaction accepted")
	}
}
