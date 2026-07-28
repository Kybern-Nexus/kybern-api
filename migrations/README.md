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

## Tracked migrations

- `000001_platform_schemas` creates the seven domain schemas and the shared
  transactional outbox table.
- `000002_identity_models` creates the Identity persistence model in `auth`:
  users, credentials, roles, permissions, role grants, session families,
  sessions, and one-time secrets.
- `000003_identity_invitations` binds an invitation-purpose secret to its exact
  privileged role and inviter.
- `000004_identity_recovery` binds password-reset secrets to the active
  credential version and email-verification secrets to the exact normalized
  address. It also enforces at most one active secret per user and purpose.

The Identity migration stores password hashes as protected text and opaque
session, CSRF, and one-time-secret digests as fixed 32-byte `BYTEA` values. Its
foreign keys prevent sessions from crossing user, credential, or rotation-family
boundaries. Partial unique indexes prevent multiple active password credentials
or unrevoked copies of the same role assignment. Check constraints enforce the
domain states, terminal metadata, and timestamp ordering documented in
[`identity-models.md`](../docs/architecture/identity-models.md).

Rolling back `000002` removes only Identity tables and leaves the `auth` schema
owned by `000001`. Rolling back `000001` then removes the empty domain schemas.

## PostgreSQL validation

Run `make test-migrations` while the repository's Compose PostgreSQL service is
available on port 5435. The integration test creates a uniquely named temporary
database, validates the complete apply, partial rollback, full rollback, and
reapply lifecycle plus the resulting schemas, tables, indexes, and constraints,
and removes that database after the test. Override
`MIGRATION_TEST_DATABASE_URL` when validating against another PostgreSQL
instance.
