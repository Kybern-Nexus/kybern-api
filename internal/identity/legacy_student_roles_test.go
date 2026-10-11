package identity

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestLegacyStudentGrantDoesNotWidenPrivilegedImport(t *testing.T) {
	actor := UserID(uuid.NewString())
	g := LegacyRoleGrant{Assignment: RoleAssignment{ID: RoleAssignmentID(uuid.NewString()), UserID: UserID(uuid.NewString()), RoleID: RoleID(uuid.NewString()), GrantedBy: &actor, GrantedAt: time.Now()}, RoleKey: StudentRoleKey, ExpectedPermissions: []string{}, EvidenceDigest: [32]byte{1}}
	if g.Validate() != ErrLegacyImportConflict || g.validate(true) != nil {
		t.Fatal("student and privileged approval boundaries overlap")
	}
	for _, key := range []string{PrivilegedRoleAdministrator, PrivilegedRoleInstructor, "workforce.staff"} {
		g.RoleKey = key
		if g.validate(true) != ErrLegacyImportConflict {
			t.Fatal("non-student imported as student")
		}
	}
	g.RoleKey = StudentRoleKey
	g.Assignment.UserID = actor
	if g.validate(true) != ErrLegacyImportConflict {
		t.Fatal("self grant accepted")
	}
}
