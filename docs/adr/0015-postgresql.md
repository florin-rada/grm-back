# 0015. PostgreSQL instead of MySQL

- Status: Accepted
- Date: 2026-12-10
- Deciders: project owner

## Context and Problem Statement

The application stored its data in MySQL 8 (ADR-0004, ADR-0013). The synchronizer (ADR-0014) is a write-heavy workload: many runners are synced concurrently, each in a transaction that upserts projects, pipelines and jobs, while the API reads the same tables. InnoDB's gap locks under REPEATABLE READ produced deadlocks between concurrent writers (see the retry comments in `internal/services/runners` and `internal/services/teams`). No production deployment exists yet, so the schema can still be rewritten.

## Decision Drivers

- Better behaviour for concurrent writers: MVCC with row-level locks only, no gap locks, readers that never block writers.
- Real conflict targets for upserts, partial unique indexes and expression indexes instead of generated-column workarounds.
- No data has to be migrated.

## Considered Options

1. Stay on MySQL 8.
2. PostgreSQL through `gorm.io/driver/postgres` on the pgx v5 driver.

## Decision Outcome

Chosen option: **2, PostgreSQL** (tested on 18, 14 or later required), because it fits the concurrent-writer workload better.

- Driver: pgx v5 (`github.com/jackc/pgx/v5`, `database/sql` driver `pgx`). `gorm.io/gorm` was upgraded (v1.23 to v1.31) because the current GORM PostgreSQL driver requires it. Migrations use golang-migrate's `database/pgx/v5` driver.
- Configuration: `DB_PORT` defaults to 5432; `DB_SSLMODE` / `TOKENS_DB_SSLMODE` (default `prefer`) set the libpq sslmode. The connection URL is built with `net/url`, and the session time zone is UTC.
- Migrations `000001` to `000004` (public) and `000001`, `000002` (private) were **rewritten in place** as PostgreSQL; the version numbers are unchanged. Existing MySQL dev databases must be recreated.
- Package `internal/database` owns the driver-specific error handling: `IsUniqueViolation` (23505), `IsForeignKeyViolation` (23503), `ConstraintName`, and `IsRetryable` (40P01, 40001, 55P03). `RedactError` prints `postgres error <SQLSTATE>` because server messages quote row values. Services do not import the driver.
- `database.NewPool` converts every `time.Time` read from `timestamptz` columns to UTC (pgx otherwise returns the process's local zone).

### Consequences

- Good: fewer deadlocks; constraints expressed directly (partial unique indexes replace the `default_key` and `open_key` generated columns; CHECK constraints replace ENUM).
- Bad / to know: behaviour that MySQL provided implicitly is now explicit.
  - **Case sensitivity.** Text comparison is case-sensitive. Case-insensitive uniqueness is kept for `users.email` and `teams (owner_id, name)` with unique indexes on `lower(...)`; the code looks emails up with `lower(email) = lower(?)`. Free-text searches (jobs name/stage/branch, projects name/path) use `ILIKE`. Runner tags, job names and branches in exact filters are now case-sensitive (this matches GitLab).
  - **Upserts** need a conflict target (`ON CONFLICT (cols) DO UPDATE`), and `VALUES(col)` is `EXCLUDED.col`. `INSERT IGNORE` is `ON CONFLICT DO NOTHING`.
  - **`ON UPDATE CURRENT_TIMESTAMP`** columns are maintained by `BEFORE UPDATE` triggers that fire only when the row changes and the column was not assigned explicitly.
  - **Locking reads**: `FOR SHARE` / `FOR UPDATE` cannot be combined with `COUNT` or `DISTINCT`; the code plucks keys instead.
  - **`RowsAffected`** counts matched rows, not changed rows.
  - **Aborted transactions**: after a failed statement a transaction can only be rolled back. No code continues a transaction after a caught constraint error.
  - Default isolation is READ COMMITTED (MySQL: REPEATABLE READ).
- Follow-up: upserts rewrite unchanged rows; adding `WHERE ... IS DISTINCT FROM` to the synchronizer's `DO UPDATE` would reduce write amplification.
