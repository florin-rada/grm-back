# grm-back Roadmap: Implementation Plan Index

> **For agentic workers:** every phase file is self-contained **together with this index and the ADRs it cites**. Read this file in full before starting any phase. REQUIRED SUB-SKILL: superpowers:subagent-driven-development (recommended) or superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

**Source of requirements:** `../todo.md` (workspace root), the decisions below (agreed with the owner on 2026-12-08), and `docs/adr/0001`–`0014`.

## 1. Decisions (summary; ADRs are authoritative)

| Topic | Decision | ADR |
|---|---|---|
| Layout | Everything under `internal/`. Constructor injection, no I/O in `init()`, `ctx` first. | 0002 |
| Config | `caarlos0/env/v11` typed config, validated at start-up | 0003 |
| Migrations | golang-migrate, SQL files, `cmd/migrate`. Fresh schema, no data kept. | 0004 |
| Auth | Keycloak **and** GitLab OAuth. Local `users.id` is canonical. Accounts are linked on **verified** email. | 0005 |
| GitLab API | OAuth token by default, optional PAT override, AES-GCM encrypted | 0006 |
| Runners | Owned by teams. Every user has a personal team. `team_runners.is_shared` controls exclusivity. A sync user is chosen per runner. The team owner's offer caps the number of runners. | 0007 |
| AuthZ | Team roles owner/admin/member, and `users.is_admin` for global cost models | 0008 |
| API | `/api/v1`, `{data, meta}` / `{error:{code,message}}`, page/per_page, UTC RFC 3339 | 0009 |
| Cost | Per minute of job duration. Most specific model wins, highest rate on a tie. Computed at query time. Totals grouped by currency. | 0010 |
| Insights/alerts | Scheduler in the synchronizer, pure detectors, one open insight per (runner, type), at most one email per (rule, insight) | 0011 |
| Email | SMTP (`wneessen/go-mail`) behind a `Mailer` interface | 0012 |
| Tests | Unit tests plus testcontainers MySQL behind the `integration` build tag | 0013 |
| Sync | Per-runner job-id cursor, backfill, refresh of unfinished jobs | 0014 |
| Kept legacy | Offers and Tracking are kept (moved and adapted). **Removed:** mock_data and MOCK_DATA.csv; Profile/Billing; local passwords (UserCredential, UserToken); Registration, PasswordReset, RequestDeletion; `gitlab_details`; the `synchronized` table. | — |

### Defaults I chose without asking (please check during review)
1. Insight thresholds: zombie 24h, idle 24h, underutilized < 5 jobs in 7 days, failure rate > 25 % with at least 10 finished jobs, cost spike > 50 % compared with the previous 7 days (ADR-0011).
2. Cost anomaly: a day's cost is above its trailing 7-day mean × 1.5, with a minimum baseline of 1.00 (ADR-0010).
3. A shared runner's cost counts **fully** for each team it belongs to (no proration) (ADR-0010).
4. Time buckets use UTC, and weeks start on Monday (ADR-0009).
5. The todo's `GET /insights/:runner_id` becomes `GET /api/v1/runners/:id/insights` plus `GET /api/v1/insights?runner_id=`, because `/insights/:runner_id` would clash with `/insights/:id/resolve` (Gin needs the same wildcard name, and the two ids mean different things).
6. A system admin is granted only through the CLI: `migrate admin grant <email>`.
7. A PAT's instance URL must be in `GITLAB_ALLOWED_INSTANCES` (default: only `GITLAB_API_URL`) to prevent SSRF (plan 03).
8. Exports are capped at 100 000 rows (HTTP 422 beyond that, asking the caller to narrow the filter).
9. Synchronization strategy (ADR-0014) replaces the date-range binary search.
10. Only **one** `global` cost model can exist in total (its `scope_key` ignores currency) (plan 07).
11. A new alert rule emails insights that are already open, once (ADR-0011, plan 09).
12. The breaking API change (`/authorized/*` → `/api/v1/*`) means the frontend has to be updated. That work isn't in this plan.

## 2. Phases and dependency graph

| # | File | Delivers | Depends on |
|---|------|----------|------------|
| 01 | `01-phase-stabilize.md` | Green build on the current layout, middleware `Abort` security fix, no secrets in logs | — |
| 02 | `02-phase-foundations.md` | `internal/` layout, config, DB without globals, migrations and the full core schema, new models, httpapi envelope and router, test harness, legacy removal | 01 |
| 03 | `03-phase-identity-auth.md` | Crypto, users and personal team, Keycloak and GitLab login, account linking, GitLab credentials and PAT, `RequireAuth`, `/me` | 02 |
| 04 | `04-phase-teams-access.md` | Access policy, team CRUD, members, runner register/list/update, team runner assignment, `GET /runners` | 03 |
| 05 | `05-phase-synchronizer.md` | Scheduler, cursor sync of runners, jobs, pipelines and projects, synchronizer binary | 04 |
| 06 | `06-phase-read-apis-reports.md` | Jobs, pipelines, projects and statistics (with tag filter) endpoints, the reports engine and the 5 report endpoints | 04 |
| 07 | `07-phase-cost.md` | Cost models CRUD, resolver, cost report, trends, top lists, anomalies | 06 |
| 08 | `08-phase-insights.md` | Insights table, detectors, scheduled run, endpoints, DB sync-failure reporter | 05, 07 |
| 09 | `09-phase-alerts-email.md` | Mailer, alert rules CRUD, evaluator and digest | 08 |
| 10 | `10-phase-dashboard-export.md` | Dashboard overview, utilization, top offenders, CSV/JSON exports | 07 |

```
01 → 02 → 03 → 04 ─┬─ 05 ───────────────┐
                    └─ 06 → 07 ─┬─ 08 → 09
                                └─ 10
```
Phases that can run at the same time: **05 ∥ 06**, and **08 ∥ 10** (09 waits for 08).

## 3. Reserved migration numbers (do not use any other)

| DB | Version | Name | Phase |
|----|---------|------|-------|
| public | 000001 | `init` | 02 |
| private | 000001 | `init` | 02 |
| private | 000002 | `sessions` (gormstore table; server never auto-creates) | 02 |
| public | 000002 | `cost_models` | 07 |
| public | 000003 | `insights` | 08 |
| public | 000004 | `alerts` | 09 |

`database.ExpectedPublicVersion` / `ExpectedPrivateVersion` (constants in `internal/database/version.go`) are raised by the phase that adds a migration.

## 4. Shared contracts (names every phase must use exactly)

Module path: `github.com/florin-rada/grm-back`. Every package below is under `internal/`.

| Package | Exported names | Owner phase |
|---|---|---|
| `apperr` | `Error{Code string; Status int; Message string; Err error}`, `ErrNotFound`, `ErrForbidden`, `ErrUnauthorized`, `ErrConflict`, `ErrValidation`, `ErrNoGitlabCredentials`, `ErrUpstream`, `Validation(msg string) error`, `Wrap(base *Error, msg string, cause error) error` | 02 |
| `config` | `Config`, `Load() (*Config, error)`, `LoadFrom(map[string]string) (*Config, error)` | 02 (sub-structs added later by 05, 07, 08, 09) |
| `database` | `Open(cfg config.DB) (*gorm.DB, error)`, `Migrate(ctx context.Context, db *sql.DB, fsys fs.FS, path string, direction Direction, steps int) error`, `RequireVersion(db *sql.DB, want uint) error`, `ExpectedPublicVersion`, `ExpectedPrivateVersion`, `WithTx(ctx, db *gorm.DB, fn func(tx *gorm.DB) error) error` | 02 |
| `models/user` | `User` | 02 |
| `models/team` | `Team`, `Member`, `RunnerAssignment`, `Role` (`RoleMember`,`RoleAdmin`,`RoleOwner`), `(Role) AtLeast(min Role) bool`, `ParseRole(string) (Role, error)` | 02 |
| `models/runner` | `Runner`, `Tag` | 02 |
| `models/job` | `Job`, `SearchArgs`, `OpenStatuses []string`, `FinishedStatuses []string` | 02 |
| `models/pipeline`, `models/project` | `Pipeline`, `Project` | 02 |
| `models/offer`, `models/tracking` | `Offer`, `UserOffer`, `Event`, `Visitor` | 02 |
| `models/report` | `Filter{From, To time.Time; TeamIDs, RunnerIDs, ProjectIDs []uint64; Tags, Statuses, Branches, Names []string; Bucket Bucket}`, `Bucket` (`BucketHour`,`BucketDay`,`BucketWeek`,`BucketMonth`) | 02 |
| `httpapi` | `OK`, `List`, `Fail`, `Page{Page, PerPage int}`, `(Page) Offset() int`, `ParsePage`, `ParseID`, `ParseFilter(c, now time.Time) (report.Filter, error)`, `CurrentUser(c) (*user.User, bool)`, `SetCurrentUser(c, *user.User)`, `UserID(c) uint64`, `RouteRegistrar` interface `{ Register(public, authed *gin.RouterGroup) }`, `Deps`, `NewRouter(Deps) *gin.Engine` | 02 |
| `testutil` | `Main(m *testing.M)`, `NewDB(t) *TestDB{Public, Private *gorm.DB}`, fixtures `User`, `Team`, `Member`, `Runner`, `Assign`, `Job`, `Project`, `Pipeline`; `LoginAs(t, h, userID) *http.Cookie` (tags `integration testauth`) | 02; `LoginAs` 03 |
| `crypto` | `Sealer`, `NewSealer(key []byte) (*Sealer, error)`, `Seal`, `Open` | 03 |
| `services/users` | `Repository`, `Service`, `ExternalIdentity`, `(*Service) ResolveLogin`, `(*Service) Get` | 03 |
| `services/credentials` | `Repository`, `Credentials` | 03 |
| `gitlabx` | `ClientFactory` with `ForUser(ctx, userID uint64) (*gl.Client, string /*instanceURL*/, error)`, `IsAuthError(err) bool` | 03 |
| `services/access` | `Service` with `Role`, `Require`, `RequireRunner`, `VisibleRunnerIDs`, `IsAdmin` | 04 |
| `services/teams` | `Service`, `Repository` | 04 |
| `services/runners` | `Service`, `Repository` | 04 |
| `scheduler` | `Scheduler`, `Task{Name string; Interval time.Duration; Run func(ctx) error; After string}` | 05 |
| `services/syncer` (package `syncer`; not `sync`, which would shadow the stdlib) | `Service`, `FailureReporter` interface, `LogFailureReporter` | 05 |
| `services/reports` | `Scoper` `ScopeRunners(ctx, userID uint64, f report.Filter) ([]uint64, error)`, `Repository.Aggregate(ctx, AggQuery) ([]AggRow, error)`, `RunnerMeta{Runner runner.Runner; TeamIDs []uint64; Tags []string}`, `Repository.LoadRunnerMeta(ctx, ids []uint64) (map[uint64]RunnerMeta, error)`, `Stats`, `FoldStats` | 06 |
| `services/cost` | `Resolve(meta reports.RunnerMeta, models []costmodel.CostModel) (costmodel.CostModel, bool)`, `Calculator`, `Money{Currency string; Amount decimal.Decimal}` | 07 |
| `models/costmodel` | `CostModel`, `Type` (`TypePerRunner`,`TypePerTag`,`TypePerTeam`,`TypeGlobal`) | 07 |
| `models/insight`, `models/alert` | `Insight`, `Type`, `Severity`; `Rule`, `RuleType` | 08, 09 |
| `services/insights` | `Service.Run(ctx) error`, `RunnerFacts`, `Detect(f RunnerFacts, th config.Insights, now time.Time) []Finding`, `DBFailureReporter` | 08 |
| `email` | `Mailer`, `Message`, `SMTPMailer`, `LogMailer`; `emailtest.RecordingMailer` | 09 |

Routes are added only through each controller's `Register(public, authed *gin.RouterGroup)`, and `cmd/server/main.go` appends that controller to `Deps.Registrars`. This keeps merge conflicts between phases that run in parallel down to one line in `main.go`.

JSON field names in API responses are snake_case. Every model or DTO a handler returns has an explicit `json:"..."` tag on each field. Internal linking ids and secrets are tagged `json:"-"` (for example `user.User.KeycloakSub`, and anything credential-related). A phase that first exposes a model adds its tags and a JSON-shape unit test. This was added during phase 03, when `user.User` was first returned.

## 5. Working rules for every phase

- Base branch: `refactor`. Create one branch per phase: `phase-NN-<slug>`. Merge in dependency order.
- Use TDD: write the failing test first, as each phase file describes.
- Each task ends with all of these passing:
  ```
  go build ./... && go vet ./... && go test ./...
  go test -tags "integration testauth" ./...   # needs Docker running; testauth enables testutil.LoginAs (phase 03+)
  ```
- Never print secrets. Log with `slog`, and attach errors as `slog.Any("err", err)`.
- Repositories never decide access. Services call `access.Service` first, then pass the resulting runner-id scope to repositories.
- If a phase file conflicts with an ADR, **the ADR wins**. Stop and report the conflict; don't guess.
- When a phase is done, tick the matching items in `../todo.md`.

## 6. Coverage map: todo.md → phase

| todo section | Phase(s) |
|---|---|
| Team Management (models, CRUD, members, runners, middleware, global runners, is_shared) | 02 (schema), 04 |
| GitLab login and callback | 03 |
| CI/CD Pipeline Visibility | 05 (sync), 06 (endpoints) |
| Reporting & Analytics incl. tag filter on statistics | 06 |
| Cost Intelligence | 07 |
| Insights & Optimization | 08 |
| Alerts & Notifications, email package | 09 |
| Dashboard | 10 |
| Data Export | 10 |
| Projects Endpoint | 06 |
| Config package | 02 |
| Layer separation (runners, jobs, users) | 02–04 |
| Remove AutoMigrate from `init()`; migration step | 02 |
| Dead code (email), duplicate errors | 02 (errors), 09 (email) |
| Tests: runner repo, jobs, cost, insights, HTTP integration (login, runner CRUD, job search) | 04, 05, 06, 07, 08, 03/04/06 |
| Untick "Move packages into internal/" (it isn't done yet) | 02 |
