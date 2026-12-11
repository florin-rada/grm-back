# 0004. Schema migrations with golang-migrate

- Status: Proposed
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

The schema is created by `AutoMigrate` calls in `init()` functions across nine packages, so their order depends on imports. AutoMigrate never drops or renames anything, can't express data changes, and keeps no history. There are two databases: *public* (application data) and *private* (credentials, sessions). The data model is being redesigned (ADR-0005, 0007), and no production data has to be kept.

## Decision Drivers

- Changes that are explicit, reviewable and reversible.
- The same schema in dev, tests and prod.
- Several agents add tables in parallel, so version numbers must not collide.

## Considered Options

1. golang-migrate with plain SQL up/down files.
2. goose.
3. GORM AutoMigrate run from an explicit command.

## Decision Outcome

Chosen option: **1, `github.com/golang-migrate/migrate/v4`** with the `pgx/v5` database driver (originally `mysql`; see ADR-0015) and the `iofs` source.

- Files: `migrations/public/NNNNNN_name.up.sql` / `.down.sql`, and the same under `migrations/private`. They're embedded through `migrations/embed.go` (`//go:embed public/*.sql` → `var Public embed.FS`, likewise `Private`).
- Runner: `internal/database/migrate.go` provides `Migrate(ctx context.Context, db *sql.DB, fsys fs.FS, path string, direction Direction, steps int) error` (`steps` is used only for `down`; 0 means all), and `cmd/migrate` exposes `up`, `down N` and `version` for each database (`-db public|private|all`).
- The server and synchronizer **never** migrate. At start-up they check that the schema version is the expected one (`database.RequireVersion`) and exit if it isn't.
- Migration numbers are **reserved in `docs/plans/00-index.md`**. A phase may only use the numbers reserved for it.
- Because no data has to be kept, `000001_init` creates the whole redesigned core schema from scratch. Legacy tables aren't migrated: dev databases are dropped and recreated.
- The session table belongs to `gormstore` and is created by it in the private DB (`gormstore.New(db, …)` with auto-migrate). This is the only automatic schema change allowed, because the table is owned by the library.
- PostgreSQL 14 or later is required (identity columns, partial and expression indexes). *Superseded detail: the first version of this ADR required MySQL 8.0; ADR-0015 moved the schema to PostgreSQL by rewriting the migration files in place.*

### Consequences

- Good: a reviewable schema history, with down migrations.
- Bad: struct tags and SQL can drift apart. Repository integration tests (ADR-0013) run against the migrated schema, so a mismatch fails CI.
