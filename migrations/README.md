# Database Migrations

Migrations are applied only by the dedicated `cmd/migrate` process. The API and
worker must never run migrations automatically during startup.

The SQL files are embedded into the executable at build time, so the deployed
binary and its migrations are one immutable artifact. Run `cmd/migrate up` for
all pending migrations, `cmd/migrate up N` for a bounded rollout,
`cmd/migrate version` to inspect state, or `cmd/migrate down N` for an explicit
bounded rollback.

Rules:

- Migrations are immutable after production use.
- Every migration has matching up and down files.
- PostgreSQL migrations use explicit transactions when their statements permit.
- Each domain owns changes inside its schema.
- Destructive changes require an expand-and-contract rollout.
- CI must apply all up migrations to an empty database.
- Migration rehearsals must also run against production-shaped V1 snapshots.

## PostgreSQL validation

Run `make test-migrations` while the repository's Compose PostgreSQL service is
available on port 5435. The integration test creates a uniquely named temporary
database, validates the complete up/down/up lifecycle and the resulting schema,
and removes that database after the test. Override
`MIGRATION_TEST_DATABASE_URL` when validating against another PostgreSQL
instance.
