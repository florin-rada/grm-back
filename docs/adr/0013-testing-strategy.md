# 0013. Testing strategy

- Status: Proposed
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

The only test in the repo is `mock_data_test.go`. Several report queries rely on database behaviour (date bucketing, upserts, partial unique indexes), which neither mocks nor SQLite reproduce.

## Decision Outcome

- **Unit tests** (`go test ./...`, no Docker): pure logic (cost resolution, detectors, config, crypto, access policy, mappers), plus services tested with hand-written fakes of the repository interfaces they consume. `testify/require` and `testify/assert` are used for assertions.
- **Integration tests** carry the build tag `//go:build integration` and run with `go test -tags integration ./...`. They use `github.com/testcontainers/testcontainers-go/modules/postgres` (image `postgres:18-alpine`; originally MySQL, see ADR-0015). Setting `TEST_POSTGRES_DSN` uses an existing server instead of a container.
  - `internal/testutil.NewDB(t *testing.T) *TestDB` starts **one container per package** (through `TestMain` and `testutil.Main(m)`), creates a fresh database for each test (`CREATE DATABASE t_<rand>`, dropped with `DROP DATABASE ... WITH (FORCE)`), runs every public and private migration, and returns `TestDB{Public, Private *gorm.DB}`. Cleanup drops the database.
  - `internal/testutil/fixtures.go`: `fixtures.User(t, db, opts...)`, `fixtures.Team(...)`, `fixtures.Runner(...)`, `fixtures.Job(...)`. Each inserts a row with sensible defaults and returns the model.
- **HTTP integration tests** start the real router (`httpapi.NewRouter(deps)`) on `httptest`, with a test authentication helper `testutil.LoginAs(t, router, userID) *http.Cookie` that writes a session through a test-only route registered under a `testauth` build tag. A fake GitLab is an `httptest.Server` serving the endpoints that are used (`/api/v4/user`, `/runners/:id`, `/runners/:id/jobs`, `/oauth/token`).
- The goal isn't a coverage percentage. Every repository method and every endpoint gets at least one success test and one authorization-failure test.
- Pull requests must pass `go vet ./...`, `go test ./...` and `go test -tags integration ./...`.

### Consequences

- Good: tests check the real SQL.
- Bad: integration tests need Docker. CI needs a Docker-capable runner.
