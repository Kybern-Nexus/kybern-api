package migration_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	platformmigration "github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestLegacyIDRepositoryAgainstPostgreSQL(t *testing.T) {
	postgres := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := postgres.OpenPool(t)
	repository := platformmigration.NewLegacyIDRepository(pool)
	ctx := context.Background()

	request := platformmigration.LegacyIDMappingRequest{
		Key: platformmigration.LegacyIDKey{
			SourceSystem: "kybern_v1",
			SourceEntity: "cohort_applications",
			SourceID:     "42",
			TargetEntity: "academy.applications",
		},
		TargetID:       "11111111-1111-4111-8111-111111111111",
		Method:         platformmigration.LegacyIDMappingGenerated,
		CreatedByRunID: "22222222-2222-4222-8222-222222222222",
	}

	created, err := repository.Resolve(ctx, request)
	if err != nil {
		t.Fatalf("Resolve() create error = %v", err)
	}
	if created.Replayed || created.Mapping.ID == "" {
		t.Fatalf("Resolve() create = %+v", created)
	}

	replayRequest := request
	replayRequest.CreatedByRunID = "33333333-3333-4333-8333-333333333333"
	replayed, err := repository.Resolve(ctx, replayRequest)
	if err != nil {
		t.Fatalf("Resolve() replay error = %v", err)
	}
	if !replayed.Replayed || replayed.Mapping.ID != created.Mapping.ID || replayed.Mapping.CreatedByRunID != request.CreatedByRunID {
		t.Fatalf("Resolve() replay = %+v, created = %+v", replayed, created)
	}

	loaded, err := repository.Lookup(ctx, request.Key)
	if err != nil {
		t.Fatalf("Lookup() error = %v", err)
	}
	if loaded.ID != created.Mapping.ID || loaded.TargetID != request.TargetID {
		t.Fatalf("Lookup() = %+v, created = %+v", loaded, created.Mapping)
	}

	conflict := request
	conflict.TargetID = "44444444-4444-4444-8444-444444444444"
	if _, err := repository.Resolve(ctx, conflict); !errors.Is(err, platformmigration.ErrLegacyIDMappingConflict) {
		t.Fatalf("Resolve() conflict error = %v, want ErrLegacyIDMappingConflict", err)
	}
	conflictingMethod := request
	conflictingMethod.Method = platformmigration.LegacyIDMappingAlias
	if _, err := repository.Resolve(ctx, conflictingMethod); !errors.Is(err, platformmigration.ErrLegacyIDMappingConflict) {
		t.Fatalf("Resolve() method conflict error = %v, want ErrLegacyIDMappingConflict", err)
	}

	secondTargetType := request
	secondTargetType.Key.TargetEntity = "academy.enrollments"
	secondTargetType.TargetID = "44444444-4444-4444-8444-444444444444"
	if result, err := repository.Resolve(ctx, secondTargetType); err != nil || result.Replayed {
		t.Fatalf("Resolve() second target type = %+v, error = %v", result, err)
	}

	alias := request
	alias.Key.SourceID = "43"
	alias.Method = platformmigration.LegacyIDMappingAlias
	alias.CreatedByRunID = replayRequest.CreatedByRunID
	if result, err := repository.Resolve(ctx, alias); err != nil || result.Replayed {
		t.Fatalf("Resolve() alias = %+v, error = %v", result, err)
	}

	aliases, err := repository.MappingsForTarget(ctx, platformmigration.LegacyIDTarget{
		Entity: request.Key.TargetEntity,
		ID:     request.TargetID,
	}, 10)
	if err != nil {
		t.Fatalf("MappingsForTarget() error = %v", err)
	}
	if len(aliases) != 2 || aliases[0].Key.SourceID != "42" || aliases[1].Key.SourceID != "43" {
		t.Fatalf("MappingsForTarget() = %+v", aliases)
	}

	if _, err := repository.Lookup(ctx, platformmigration.LegacyIDKey{
		SourceSystem: "kybern_v1",
		SourceEntity: "cohort_applications",
		SourceID:     "missing",
		TargetEntity: "academy.applications",
	}); !errors.Is(err, platformmigration.ErrLegacyIDMappingNotFound) {
		t.Fatalf("Lookup() missing error = %v, want ErrLegacyIDMappingNotFound", err)
	}

	assertConcurrentLegacyIDReplay(t, ctx, repository)
	assertCompetingLegacyIDTargets(t, ctx, repository)
	assertLegacyIDMappingsImmutable(t, ctx, pool, created.Mapping.ID)
}

func assertConcurrentLegacyIDReplay(
	t *testing.T,
	ctx context.Context,
	repository *platformmigration.LegacyIDRepository,
) {
	t.Helper()
	request := platformmigration.LegacyIDMappingRequest{
		Key: platformmigration.LegacyIDKey{
			SourceSystem: "kybern_v1",
			SourceEntity: "users",
			SourceID:     "99",
			TargetEntity: "auth.users",
		},
		TargetID:       "55555555-5555-4555-8555-555555555555",
		Method:         platformmigration.LegacyIDMappingGenerated,
		CreatedByRunID: "66666666-6666-4666-8666-666666666666",
	}

	const workers = 8
	var created atomic.Int32
	var wait sync.WaitGroup
	errorsByWorker := make(chan error, workers)
	ids := make(chan string, workers)
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			result, err := repository.Resolve(ctx, request)
			if err != nil {
				errorsByWorker <- err
				return
			}
			if !result.Replayed {
				created.Add(1)
			}
			ids <- result.Mapping.ID
		}()
	}
	wait.Wait()
	close(errorsByWorker)
	close(ids)
	for err := range errorsByWorker {
		t.Errorf("concurrent Resolve() error = %v", err)
	}
	if created.Load() != 1 {
		t.Errorf("concurrent created count = %d, want 1", created.Load())
	}
	var first string
	for id := range ids {
		if first == "" {
			first = id
		}
		if id != first {
			t.Errorf("concurrent mapping ID = %q, want %q", id, first)
		}
	}
}

func assertCompetingLegacyIDTargets(
	t *testing.T,
	ctx context.Context,
	repository *platformmigration.LegacyIDRepository,
) {
	t.Helper()
	base := platformmigration.LegacyIDMappingRequest{
		Key: platformmigration.LegacyIDKey{
			SourceSystem: "kybern_v1",
			SourceEntity: "projects",
			SourceID:     "7",
			TargetEntity: "content.projects",
		},
		Method:         platformmigration.LegacyIDMappingGenerated,
		CreatedByRunID: "77777777-7777-4777-8777-777777777777",
	}
	targets := []string{
		"88888888-8888-4888-8888-888888888888",
		"99999999-9999-4999-8999-999999999999",
	}

	start := make(chan struct{})
	results := make(chan error, len(targets))
	var wait sync.WaitGroup
	for _, target := range targets {
		wait.Add(1)
		go func(targetID string) {
			defer wait.Done()
			<-start
			request := base
			request.TargetID = targetID
			_, err := repository.Resolve(ctx, request)
			results <- err
		}(target)
	}
	close(start)
	wait.Wait()
	close(results)

	var succeeded, conflicted int
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, platformmigration.ErrLegacyIDMappingConflict):
			conflicted++
		default:
			t.Fatalf("competing Resolve() error = %v", err)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("competing Resolve() success/conflict = %d/%d, want 1/1", succeeded, conflicted)
	}
}

type databaseExecutor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func assertLegacyIDMappingsImmutable(
	t *testing.T,
	ctx context.Context,
	database databaseExecutor,
	mappingID string,
) {
	t.Helper()
	for _, query := range []string{
		`UPDATE shared.legacy_id_mappings SET source_id='different' WHERE id=$1::uuid`,
		`DELETE FROM shared.legacy_id_mappings WHERE id=$1::uuid`,
	} {
		_, err := database.Exec(ctx, query, mappingID)
		var postgresError *pgconn.PgError
		if !errors.As(err, &postgresError) || postgresError.Code != "23514" {
			t.Fatalf("immutable mapping error = %v, want PostgreSQL 23514", err)
		}
	}
}
