package integration

import "testing"

func TestDeriveDatabaseURL(t *testing.T) {
	got, err := deriveDatabaseURL(
		"postgres://user:password@localhost:5435/admin?sslmode=disable",
		"kybern_test_example",
	)
	if err != nil {
		t.Fatalf("derive database URL: %v", err)
	}
	want := "postgres://user:password@localhost:5435/" +
		"kybern_test_example?sslmode=disable"
	if got != want {
		t.Fatalf("database URL = %q, want %q", got, want)
	}
}

func TestDeriveDatabaseURLRejectsNonPostgreSQLScheme(t *testing.T) {
	if _, err := deriveDatabaseURL(
		"mysql://localhost/admin",
		"kybern_test_example",
	); err == nil {
		t.Fatal("derive database URL error is nil")
	}
}
