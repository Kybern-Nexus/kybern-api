# Database Migrations

Migrations are applied by the dedicated `cmd/migrate` process once its runner is
introduced. The API must never run migrations automatically during startup.

Rules:

- Migrations are immutable after production use.
- Each domain owns changes inside its schema.
- Destructive changes require an expand-and-contract rollout.
- CI must apply all up migrations to an empty database.
- Migration rehearsals must also run against production-shaped V1 snapshots.
