# 0002. Project layout (`internal/`) and explicit dependency injection

- Status: Proposed
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

Packages sit at the repository root. `database` opens two database connections in `init()`, `models/keycloak` builds a client in `init()`, and nine model packages run `AutoMigrate` in `init()`. So importing a model package connects to the database and changes the schema. Nothing can be unit-tested, and the start-up order is implicit. Responsibilities are also mixed: `models/user/user.go` holds structs, queries, Keycloak calls and Gin middleware.

## Decision Drivers

- Testability: tests need to build any component with fakes or a test database.
- The compiler should stop external modules importing implementation packages.
- Keep the existing layering (controller → service → repository → model) that the refactor branch started.

## Considered Options

1. Keep root-level packages and package-level globals.
2. Move to `internal/` with constructor injection, wired in `cmd/*/main.go`.
3. Adopt a DI framework (wire, fx).

## Decision Outcome

Chosen option: **2**.

Layout:

```
cmd/server/main.go          # wiring only: config → db → repos → services → controllers → router
cmd/synchronizer/main.go    # wiring only
cmd/migrate/main.go         # runs migrations (ADR-0004)
migrations/{public,private}/NNNNNN_name.{up,down}.sql  (+ embed.go)
internal/config             # ADR-0003
internal/database           # Open(cfg) (*gorm.DB, error): no globals
internal/apperr             # typed application errors (replaces const_errors)
internal/httpapi            # router, envelope helpers, middleware (ADR-0009)
internal/models/<entity>    # plain structs + gorm tags, no DB access, no init()
internal/services/<name>    # <name>_repository.go (DB) + <name>_service.go (logic)
internal/controllers/<name> # Gin handlers: bind → call service → render
internal/gitlabx            # GitLab client factory and token refresh (ADR-0006)
internal/mapper             # GitLab DTO → model mapping
internal/testutil           # test DB and fixtures (ADR-0013)
```

Rules:

- No `init()` may do I/O. Package-level mutable globals are not allowed. The only exception is registering `gob` types for sessions, which is done in `internal/httpapi`.
- Every component takes its dependencies through a `NewX(...)` constructor. A service depends on the interfaces it uses. Each interface is declared in the consuming package and kept minimal.
- Every service and repository method takes `ctx context.Context` as its first parameter. Repositories call `db.WithContext(ctx)`.
- Internal entity IDs are `uint64`. GitLab-side IDs are `int64` and their columns are named `gitlab_*_id`.
- Logging uses `log/slog` (stdlib). `fmt.Printf` debugging is removed.

### Consequences

- Good: each layer can be tested on its own, start-up order is explicit, and secrets are no longer printed at start-up.
- Bad: every import path changes and `main.go` gets longer. That's acceptable.
- Follow-up: the README build instructions are updated.
