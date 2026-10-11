package integration_test

import (
	"context"
	"errors"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"sync"
	"testing"
	"time"
)

func TestAccountProfileAgainstPostgreSQL(t *testing.T) {
	db := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := db.OpenPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	setupAcademyAdministrationIdentity(t, ctx, pool, time.Now().UTC().Add(-time.Hour))
	service, _ := identity.NewAccountProfileService(pool)
	user := identity.UserID(academyLeadUserID)
	other := identity.UserID(academyAdminUserID)
	p, err := service.Get(ctx, user)
	if err != nil || p.Version != 0 || p.UpdatedAt != nil {
		t.Fatalf("empty: %+v %v", p, err)
	}
	draft := identity.ReplaceAccountProfileInput{FirstName: "Tomi", LastName: "Adeyemi", DisplayName: "Tomi A."}
	p, err = service.Replace(ctx, user, draft)
	if err != nil || p.Version != 1 || p.UpdatedAt == nil {
		t.Fatalf("create: %+v %v", p, err)
	}
	if _, err = service.Replace(ctx, user, draft); !errors.Is(err, identity.ErrProfileConflict) {
		t.Fatalf("stale create: %v", err)
	}
	draft.ExpectedVersion = 1
	draft.DisplayName = "Tomi"
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := service.Replace(ctx, user, draft); results <- err }()
	}
	wg.Wait()
	close(results)
	wins, conflicts := 0, 0
	for err = range results {
		if err == nil {
			wins++
		} else if errors.Is(err, identity.ErrProfileConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("concurrency: %d %d", wins, conflicts)
	}
	p, err = service.Get(ctx, other)
	if err != nil || p.Version != 0 {
		t.Fatalf("cross-owner leak: %+v %v", p, err)
	}
	if _, err = service.Replace(ctx, other, draft); !errors.Is(err, identity.ErrProfileConflict) {
		t.Fatalf("nonzero initial version: %v", err)
	}
	if _, err = pool.Exec(ctx, `UPDATE auth.users SET status='suspended',status_changed_at=NOW(),updated_at=NOW() WHERE id=$1::uuid`, user); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Get(ctx, user); !errors.Is(err, identity.ErrProfileForbidden) {
		t.Fatalf("suspended read: %v", err)
	}
	if _, err = service.Replace(ctx, user, draft); !errors.Is(err, identity.ErrProfileForbidden) {
		t.Fatalf("suspended write: %v", err)
	}
	// An active account with a required first-login password change is gated.
	if _, err = pool.Exec(ctx, `INSERT INTO auth.credentials(id,user_id,kind,password_algorithm,password_hash,must_change_at_next_login) VALUES(gen_random_uuid(),$1::uuid,'password','argon2id','$argon2id$test-only',true)`, other); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Get(ctx, other); !errors.Is(err, identity.ErrProfileForbidden) {
		t.Fatalf("first-login gate: %v", err)
	}
	var profiles, applicationProfiles int
	if err = pool.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM auth.account_profiles),(SELECT COUNT(*) FROM academy.application_profiles)`).Scan(&profiles, &applicationProfiles); err != nil || profiles != 1 || applicationProfiles != 0 {
		t.Fatalf("domain mutation: %d %d %v", profiles, applicationProfiles, err)
	}
	engine, err := migration.New(db.URL(), migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	state, err := engine.Run(ctx, migration.Command{Direction: migration.DirectionVersion})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = engine.Run(ctx, migration.Command{Direction: migration.DirectionDown, Steps: int(state.Version) - 49}); err == nil {
		t.Fatal("downgrade erased saved names")
	}
	var preserved int
	if err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM auth.account_profiles`).Scan(&preserved); err != nil || preserved != 1 {
		t.Fatalf("profile preservation: %d %v", preserved, err)
	}

}
