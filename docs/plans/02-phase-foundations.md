# Phase 02: Foundations — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Read `docs/plans/00-index.md` first.

**Goal:** Move the code to `internal/`, add typed config, explicit DB connections, versioned migrations with the full redesigned core schema, new models, the HTTP envelope and router, and an integration-test harness. Remove the legacy layers that phases 03–06 rewrite.

**Architecture:** ADR-0002 (layout and DI), ADR-0003 (config), ADR-0004 (migrations), ADR-0009 (API conventions), ADR-0013 (tests). Schema per ADR-0005/0006/0007/0014.

**Tech Stack:** Go 1.26, Gin 1.8, GORM 1.23 + `gorm.io/driver/mysql`, `github.com/caarlos0/env/v11`, `github.com/golang-migrate/migrate/v4` (`database/mysql`, `source/iofs`), `github.com/testcontainers/testcontainers-go/modules/mysql`, `log/slog`, testify.

**Spec:** `docs/plans/00-index.md`, ADRs 0002–0004, 0009, 0013.

## Global Constraints
- No `init()` with I/O and no package-level DB, client or config globals.
- All SQL lives in `migrations/`. AutoMigrate is forbidden, except for gormstore's session table.
- MySQL connections use `parseTime=true&loc=UTC&charset=utf8mb4`. Only the migrate connection adds `multiStatements=true`.
- Model structs map their columns explicitly with `gorm:"column:<name>"`. The old tags such as `gorm:"email,uniqueIndex"` are invalid GORM syntax.
- Every public identifier listed in the index §4 for phase 02 uses exactly the name given there.

## Review Focus
1. **Migrations down then up again**: `migrate down` followed by `migrate up` must succeed on a fresh DB, so the integration test runs up → down → up.
2. **An unknown or dirty schema version at start-up**: the server must refuse to start with a clear message, and must never auto-migrate. A test covers `RequireVersion` for an older version, a dirty version and a missing table.
3. **A config value that is missing and one that is malformed in the same run**: `Load` must report both, not just the first. A test uses two bad keys.
4. **Errors that aren't `apperr` must not leak to clients**: `Fail` with `errors.New("dial tcp 10.0.0.5: secret")` must return 500 `internal` with a generic message. A test checks this.
5. **The time-range filter at its edges**: `from == to`, `from > to`, a range over 366 days, and a `to` in the future (allowed). The `ParseFilter` tests cover each.

---

### Task 1: Move packages under `internal/`, add `apperr`, remove mock_data

**Files:**
- Before moving anything, create the git tag `legacy-pre-phase02` on the current HEAD (`git tag legacy-pre-phase02`). Later phases read the old code from this tag.
- Move (`git mv`): `config, const_errors, controllers, database, mapper, models, services, utils` → `internal/<same>`. `cmd/` stays.
- Delete: `internal/controllers/mock_data/`, `MOCK_DATA.csv`, the `r.GET("/mock_data"...)` route.
- Create: `internal/apperr/apperr.go`, `internal/apperr/apperr_test.go`
- Delete: `internal/const_errors/` after replacing its uses. Remove the duplicate error vars in `internal/models/user/user.go:24-30` (use `apperr`).

**Interfaces:**
- Produces: `apperr.Error`, its sentinels and helpers exactly as in ADR-0009 and index §4. Each sentinel is a `*apperr.Error`. `Validation(msg)` returns `&Error{Code:"validation_failed", Status:422, Message:msg}`. `Wrap(base, msg, cause)` returns a copy of `base` with `Message=msg` and `Err=cause`. `(*Error).Is(target)` is true when `target` is an `*Error` with the same `Code`.
- Map the old `const_errors` values like this: validation errors (`ErrEmpty*`, `ErrInvalid*`, `ErrNoStartOrEndDate`, `ErrDateInFuture`, `ErrInvalidDateRange`, `ErrInvalidSearchCriteria`, `ErrNegative*`, `ErrZerodMaxSyncRate`, `ErrEmptyOfferName`, `ErrEmptyCurrency`) → `apperr.Validation("<old message>")`, defined as package vars in the package that uses them. `ErrNotLoggedIn` and `ErrNoToken` → `ErrUnauthorized`. `ErrNoGitToken`, `ErrNoGitClient` and `ErrInvalidGitClient` → `ErrNoGitlabCredentials`. `ErrRecordNotFound` → `ErrNotFound`.

- [ ] **Step 1: Write failing tests** in `internal/apperr/apperr_test.go`:
```go
func TestWrap_IsMatchesSentinel(t *testing.T) {
	err := apperr.Wrap(apperr.ErrNotFound, "team not found", sql.ErrNoRows)
	require.ErrorIs(t, err, apperr.ErrNotFound)
	require.ErrorIs(t, err, sql.ErrNoRows)
	var ae *apperr.Error
	require.ErrorAs(t, err, &ae)
	require.Equal(t, 404, ae.Status)
	require.Equal(t, "team not found", ae.Message)
}
func TestValidation(t *testing.T) {
	err := apperr.Validation("bad page")
	require.ErrorIs(t, err, apperr.ErrValidation)
}
```
- [ ] **Step 2:** `go test ./internal/apperr/` → FAIL (the package doesn't exist yet).
- [ ] **Step 3:** Implement `apperr`. Do the `git mv` moves, rewrite the imports (`github.com/florin-rada/grm-back/<pkg>` → `github.com/florin-rada/grm-back/internal/<pkg>`), and replace `consterrors.*` as mapped above.
- [ ] **Step 4:** `go build ./... && go vet ./... && go test ./...` → PASS.
- [ ] **Step 5:** Commit `refactor: move packages under internal/, introduce apperr, drop mock_data`.

### Task 2: Typed configuration

**Files:**
- Replace: `internal/config/config.go`
- Create: `internal/config/config_test.go`, `.env.example` (every key, with placeholder values and comments)

**Interfaces:**
- Produces:
```go
type Config struct {
	HTTP      HTTP     `envPrefix:"HTTP_"`
	PublicDB  DB       `envPrefix:"DB_"`
	PrivateDB DB       `envPrefix:"TOKENS_DB_"`
	Session   Session  `envPrefix:"SESSION_"`
	Keycloak  Keycloak `envPrefix:"KEYCLOAK_"`
	GitLab    GitLab   `envPrefix:"GITLAB_"`
}
type HTTP struct { Addr string `env:"ADDR" envDefault:":8080"`; CORSOrigins []string `env:"CORS_ORIGINS" envSeparator:"," envDefault:"http://localhost:5173"`; StaticDir string `env:"STATIC_DIR"` }
type DB struct { Host string `env:"HOST,required"`; Port int `env:"PORT" envDefault:"3306"`; User string `env:"USER,required"`; Password string `env:"PASS,required" secret:"true"`; Name string `env:"NAME,required"`; MaxOpenConns int `env:"MAX_OPEN_CONNS" envDefault:"20"` }
func (d DB) DSN(multiStatements bool) string
type Session struct { Secret string `env:"SECRET,required" secret:"true"`; Secure bool `env:"SECURE" envDefault:"true"`; MaxAge time.Duration `env:"MAX_AGE" envDefault:"24h"`; RevalidateInterval time.Duration `env:"REVALIDATE_INTERVAL" envDefault:"5m"` }
type Keycloak struct { Enabled bool `env:"ENABLED" envDefault:"true"`; Host, ClientID, Realm string; Secret, AdminCLISecret string /*secret*/ }  // env: HOST, CLIENT_ID, REALM, SECRET, ADMIN_CLI_SECRET
type GitLab struct { APIURL string `env:"API_URL" envDefault:"https://gitlab.com/api/v4"`; ClientID string `env:"API_KEY,required"`; ClientSecret string `env:"SECRET_KEY,required" secret:"true"`; AuthURL, TokenURL string /* AUTH_URL, TOKEN_URL */; RedirectURL string `env:"REDIRECT_URL,required"`; PostLoginRedirect string `env:"POST_LOGIN_REDIRECT" envDefault:"/"` }
func Load() (*Config, error)
func LoadFrom(env map[string]string) (*Config, error)   // uses env.ParseWithOptions(cfg, env.Options{Environment: env})
func (c *Config) Validate() error
func (c Config) LogValue() slog.Value                     // secret fields rendered as "[redacted]"
```
- `Validate` rules: `Session.Secret` must be at least 32 bytes. When `Keycloak.Enabled`, `Host`, `ClientID`, `Secret` and `Realm` are required. `GitLab.APIURL` must parse as an absolute URL. If `AuthURL` or `TokenURL` is empty, derive it from `strings.TrimSuffix(APIURL, "/api/v4")` + `/oauth/authorize` or `/oauth/token`. Collect every problem into one error with `errors.Join`.
- `LoadFrom`/`Load` return the env-parse errors and the `Validate` errors joined together.

- [ ] **Step 1: Write failing tests:**
```go
func validEnv() map[string]string // every required key with a valid value; SESSION_SECRET is 32 chars
func TestLoadFrom_Defaults(t *testing.T)            // HTTP.Addr==":8080", PublicDB.Port==3306, Session.MaxAge==24h, GitLab.AuthURL=="https://gitlab.com/oauth/authorize", GitLab.TokenURL=="https://gitlab.com/oauth/token"
func TestLoadFrom_ReportsAllErrors(t *testing.T)    // delete DB_HOST, set SESSION_SECRET="short" → err contains "DB_HOST" AND "SESSION_SECRET"
func TestLoadFrom_KeycloakOptionalWhenDisabled(t *testing.T) // KEYCLOAK_ENABLED=false, no KEYCLOAK_* keys → nil error
func TestDSN(t *testing.T)                           // DSN(false) == "u:p@tcp(h:3306)/n?charset=utf8mb4&parseTime=true&loc=UTC"; DSN(true) ends with "&multiStatements=true"
func TestLogValue_RedactsSecrets(t *testing.T)       // fmt.Sprint(slog.Any("c", cfg)) does not contain the DB_PASS value
```
- [ ] **Step 2:** `go test ./internal/config/` → FAIL.
- [ ] **Step 3:** Implement `config`. Update `internal/services/auth_service` and `controllers/auth` to read `cfg.GitLab`; both are deleted in Task 7.
- [ ] **Step 4:** Tests PASS, `go build ./...` PASS.
- [ ] **Step 5:** Commit `feat(config): typed env configuration with validation`.

### Task 3: Database package, migrations, `cmd/migrate`

**Files:**
- Create: `internal/database/open.go`, `internal/database/migrate.go`, `internal/database/version.go`, `internal/database/tx.go`
- Create: `migrations/embed.go`, `migrations/public/000001_init.up.sql`, `.down.sql`, `migrations/private/000001_init.up.sql`, `.down.sql`
- Create: `cmd/migrate/main.go`
- Test: `internal/database/migrate_integration_test.go` (`//go:build integration`). It uses `testutil` from Task 4, so write it there.

**Interfaces:**
- Produces:
```go
func Open(cfg config.DB) (*gorm.DB, error)                       // gorm logger → slog at Warn level; SetMaxOpenConns; Ping
func OpenSQL(cfg config.DB, multiStatements bool) (*sql.DB, error)
type Direction int; const (Up Direction = iota; Down)
func Migrate(ctx context.Context, db *sql.DB, fsys fs.FS, path string, direction Direction, steps int) error  // returns nil on migrate.ErrNoChange
func RequireVersion(db *sql.DB, want uint) error               // error if schema_migrations is missing, dirty, or version != want; message includes "run: migrate up"
const ExpectedPublicVersion uint = 1; const ExpectedPrivateVersion uint = 1
func WithTx(ctx context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error
```
- `migrations/embed.go`: `package migrations; //go:embed public/*.sql` → `var Public embed.FS`; `//go:embed private/*.sql` → `var Private embed.FS`.
- `cmd/migrate` usage: `migrate [-db public|private|all] up | down N | version | admin grant <email> | admin revoke <email>`. It loads config, opens the DBs with `OpenSQL(cfg, true)`, and runs. `admin grant` sets `users.is_admin=1 WHERE email=?`, exiting 1 if no row matched.

**Public schema `000001_init.up.sql`** (exact; all tables `ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`; `ts` = `DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`; `uts` = `DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3)`):

```sql
CREATE TABLE users (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  email VARCHAR(320) NOT NULL, username VARCHAR(255) NOT NULL, full_name VARCHAR(255) NOT NULL DEFAULT '',
  is_admin BOOLEAN NOT NULL DEFAULT FALSE,
  keycloak_sub VARCHAR(64) NULL, gitlab_user_id BIGINT NULL,
  created_at ts, updated_at uts,
  UNIQUE KEY uq_users_email (email), UNIQUE KEY uq_users_keycloak_sub (keycloak_sub), UNIQUE KEY uq_users_gitlab_user_id (gitlab_user_id));

CREATE TABLE teams (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  name VARCHAR(100) NOT NULL, description VARCHAR(1000) NOT NULL DEFAULT '',
  owner_id BIGINT UNSIGNED NOT NULL, is_personal BOOLEAN NOT NULL DEFAULT FALSE,
  created_at ts, updated_at uts,
  UNIQUE KEY uq_teams_owner_name (owner_id, name),
  CONSTRAINT fk_teams_owner FOREIGN KEY (owner_id) REFERENCES users(id));

CREATE TABLE team_members (
  team_id BIGINT UNSIGNED NOT NULL, user_id BIGINT UNSIGNED NOT NULL,
  role ENUM('owner','admin','member') NOT NULL, created_at ts,
  PRIMARY KEY (team_id, user_id), KEY ix_team_members_user (user_id),
  CONSTRAINT fk_tm_team FOREIGN KEY (team_id) REFERENCES teams(id) ON DELETE CASCADE,
  CONSTRAINT fk_tm_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE);

CREATE TABLE runners (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  instance_url VARCHAR(255) NOT NULL, gitlab_runner_id BIGINT NOT NULL,
  description VARCHAR(1000) NOT NULL DEFAULT '', active BOOLEAN NOT NULL DEFAULT FALSE, paused BOOLEAN NOT NULL DEFAULT FALSE,
  online BOOLEAN NOT NULL DEFAULT FALSE, status VARCHAR(32) NOT NULL DEFAULT '', runner_type VARCHAR(32) NOT NULL DEFAULT '',
  run_untagged BOOLEAN NOT NULL DEFAULT FALSE, gitlab_is_shared BOOLEAN NOT NULL DEFAULT FALSE, platform VARCHAR(64) NOT NULL DEFAULT '',
  locked BOOLEAN NOT NULL DEFAULT FALSE, maximum_timeout BIGINT NOT NULL DEFAULT 0, contacted_at DATETIME(3) NULL,
  max_concurrent BIGINT NOT NULL DEFAULT 0,
  sync_active BOOLEAN NOT NULL DEFAULT TRUE, sync_user_id BIGINT UNSIGNED NULL, registered_by BIGINT UNSIGNED NOT NULL,
  last_job_id BIGINT NULL, last_synced_at DATETIME(3) NULL,
  created_at ts, updated_at uts,
  UNIQUE KEY uq_runners_instance_gid (instance_url, gitlab_runner_id),
  CONSTRAINT fk_runners_sync_user FOREIGN KEY (sync_user_id) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_runners_registered_by FOREIGN KEY (registered_by) REFERENCES users(id));

CREATE TABLE runner_tags (
  runner_id BIGINT UNSIGNED NOT NULL, tag VARCHAR(255) NOT NULL,
  PRIMARY KEY (runner_id, tag), KEY ix_runner_tags_tag (tag),
  CONSTRAINT fk_rt_runner FOREIGN KEY (runner_id) REFERENCES runners(id) ON DELETE CASCADE);

CREATE TABLE team_runners (
  team_id BIGINT UNSIGNED NOT NULL, runner_id BIGINT UNSIGNED NOT NULL,
  is_shared BOOLEAN NOT NULL DEFAULT FALSE, assigned_by BIGINT UNSIGNED NOT NULL, assigned_at ts,
  PRIMARY KEY (team_id, runner_id), KEY ix_team_runners_runner (runner_id),
  CONSTRAINT fk_tr_team FOREIGN KEY (team_id) REFERENCES teams(id) ON DELETE CASCADE,
  CONSTRAINT fk_tr_runner FOREIGN KEY (runner_id) REFERENCES runners(id) ON DELETE CASCADE,
  CONSTRAINT fk_tr_assigned_by FOREIGN KEY (assigned_by) REFERENCES users(id));

CREATE TABLE projects (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  instance_url VARCHAR(255) NOT NULL, gitlab_project_id BIGINT NOT NULL,
  name VARCHAR(255) NOT NULL DEFAULT '', path_with_namespace VARCHAR(1000) NOT NULL DEFAULT '', web_url VARCHAR(1000) NOT NULL DEFAULT '',
  synced_at uts,
  UNIQUE KEY uq_projects_instance_gid (instance_url, gitlab_project_id));

CREATE TABLE pipelines (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  instance_url VARCHAR(255) NOT NULL, gitlab_pipeline_id BIGINT NOT NULL, project_id BIGINT UNSIGNED NULL,
  iid BIGINT NOT NULL DEFAULT 0, ref VARCHAR(255) NOT NULL DEFAULT '', status VARCHAR(32) NOT NULL DEFAULT '', web_url VARCHAR(1000) NOT NULL DEFAULT '',
  created_at DATETIME(3) NULL, updated_at DATETIME(3) NULL, synced_at uts,   -- created_at/updated_at are GitLab's values
  UNIQUE KEY uq_pipelines_instance_gid (instance_url, gitlab_pipeline_id),
  CONSTRAINT fk_pipelines_project FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE SET NULL);

CREATE TABLE jobs (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  runner_id BIGINT UNSIGNED NOT NULL, gitlab_job_id BIGINT NOT NULL,
  project_id BIGINT UNSIGNED NULL, pipeline_id BIGINT UNSIGNED NULL,
  name VARCHAR(255) NOT NULL DEFAULT '', stage VARCHAR(255) NOT NULL DEFAULT '', status VARCHAR(32) NOT NULL DEFAULT '',
  branch VARCHAR(255) NOT NULL DEFAULT '', web_url VARCHAR(1000) NOT NULL DEFAULT '',
  created_at DATETIME(3) NOT NULL, started_at DATETIME(3) NULL, finished_at DATETIME(3) NULL,   -- GitLab's values
  duration DOUBLE NOT NULL DEFAULT 0, queued_duration DOUBLE NOT NULL DEFAULT 0, synced_at uts,
  UNIQUE KEY uq_jobs_runner_gid (runner_id, gitlab_job_id),
  KEY ix_jobs_runner_created (runner_id, created_at), KEY ix_jobs_project_created (project_id, created_at),
  KEY ix_jobs_pipeline (pipeline_id), KEY ix_jobs_status (status),
  CONSTRAINT fk_jobs_runner FOREIGN KEY (runner_id) REFERENCES runners(id) ON DELETE CASCADE,
  CONSTRAINT fk_jobs_project FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE SET NULL,
  CONSTRAINT fk_jobs_pipeline FOREIGN KEY (pipeline_id) REFERENCES pipelines(id) ON DELETE SET NULL);

CREATE TABLE offers (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  name VARCHAR(100) NOT NULL, description VARCHAR(1000) NOT NULL DEFAULT '',
  max_runners INT NOT NULL CHECK (max_runners >= 0), base_price INT NOT NULL DEFAULT 0 CHECK (base_price >= 0),   -- cents
  currency CHAR(3) NOT NULL, max_sync_rate INT UNSIGNED NOT NULL DEFAULT 60,
  published BOOLEAN NOT NULL DEFAULT FALSE, is_default_offer BOOLEAN NOT NULL DEFAULT FALSE,
  default_key TINYINT AS (IF(is_default_offer, 1, NULL)) STORED,
  created_at ts, updated_at uts, deleted_at DATETIME(3) NULL,
  UNIQUE KEY uq_offers_default (default_key));

CREATE TABLE user_offers (
  user_id BIGINT UNSIGNED PRIMARY KEY, offer_id BIGINT UNSIGNED NOT NULL,
  CONSTRAINT fk_uo_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_uo_offer FOREIGN KEY (offer_id) REFERENCES offers(id));

CREATE TABLE tracking_events (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY, uuid CHAR(36) NOT NULL, action VARCHAR(32) NOT NULL,
  target VARCHAR(1000) NOT NULL DEFAULT '', referrer VARCHAR(1000) NOT NULL DEFAULT '', timestamp DATETIME(3) NOT NULL,
  KEY ix_tracking_events_uuid (uuid), KEY ix_tracking_events_ts (timestamp));

CREATE TABLE tracking_visitors (uuid CHAR(36) PRIMARY KEY, ip VARCHAR(45) NOT NULL DEFAULT '', country VARCHAR(64) NOT NULL DEFAULT '');

INSERT INTO offers (name, description, max_runners, base_price, currency, max_sync_rate, published, is_default_offer)
VALUES ('Free Tier', 'Default offer', 5, 0, 'USD', 60, TRUE, TRUE);
```
(Expand `ts`/`uts` to their full definitions in the file; MySQL has no macros.) `down` drops every table in reverse order.

**Private schema `000001_init.up.sql`:**
```sql
CREATE TABLE gitlab_credentials (
  user_id BIGINT UNSIGNED PRIMARY KEY, instance_url VARCHAR(255) NOT NULL DEFAULT '',
  oauth_access_token_enc VARBINARY(4096) NULL, oauth_refresh_token_enc VARBINARY(4096) NULL, oauth_expires_at DATETIME(3) NULL,
  pat_enc VARBINARY(4096) NULL, pat_instance_url VARCHAR(255) NULL,
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

- [ ] **Step 1:** Write the SQL files and `embed.go`. `go vet ./migrations/` passes.
- [ ] **Step 2:** Write `open.go`, `migrate.go`, `version.go`, `tx.go` and `cmd/migrate`. Add unit tests for argument parsing: `parseArgs([]string{"-db","public","down","2"})` → `{db:"public", cmd:"down", steps:2}`, and `parseArgs([]string{"down"})` → an error ("down requires N").
- [ ] **Step 3:** `go build ./... && go test ./internal/database/ ./cmd/migrate/` → PASS.
- [ ] **Step 4:** Commit `feat(db): golang-migrate migrations, initial schema, migrate CLI`.

### Task 4: Integration test harness

**Files:**
- Create: `internal/testutil/mysql.go` (`//go:build integration`), `internal/testutil/fixtures.go` (`//go:build integration`)
- Create: `internal/database/migrate_integration_test.go`

**Interfaces:**
- Produces:
```go
func Main(m *testing.M)                   // starts mysql:8.0 through testcontainers once, runs m.Run, terminates the container, os.Exit
type TestDB struct { Public, Private *gorm.DB; PublicSQL, PrivateSQL *sql.DB }
func NewDB(t *testing.T) *TestDB          // CREATE DATABASE t_<8 hex> twice (public, private), migrates both Up, registers t.Cleanup(DROP)
// fixtures: each inserts with defaults, applies options, returns the stored model
func User(t *testing.T, db *gorm.DB, mut ...func(*user.User)) user.User          // unique email/username per call
func Team(t *testing.T, db *gorm.DB, owner user.User, mut ...func(*team.Team)) team.Team   // also inserts the owner's team_members row
func Member(t *testing.T, db *gorm.DB, tm team.Team, u user.User, role team.Role)
func Runner(t *testing.T, db *gorm.DB, registeredBy user.User, mut ...func(*runner.Runner)) runner.Runner // unique gitlab_runner_id; inserts r.Tags into runner_tags
func Assign(t *testing.T, db *gorm.DB, tm team.Team, r runner.Runner, shared bool)
func Project(t *testing.T, db *gorm.DB, mut ...func(*project.Project)) project.Project
func Pipeline(t *testing.T, db *gorm.DB, mut ...func(*pipeline.Pipeline)) pipeline.Pipeline
func Job(t *testing.T, db *gorm.DB, r runner.Runner, mut ...func(*job.Job)) job.Job   // default status "success", duration 60, created_at now-1h UTC
```
(The fixtures depend on Task 5's models. Implement `mysql.go` and the migration test first, then add the fixtures in Task 5.)

- [ ] **Step 1: Write the failing test** `internal/database/migrate_integration_test.go`:
```go
func TestMain(m *testing.M) { testutil.Main(m) }
func TestMigrations_UpDownUp(t *testing.T) {
	db := testutil.NewDB(t)  // already migrated up
	ctx := context.Background()
	require.NoError(t, database.RequireVersion(db.PublicSQL, database.ExpectedPublicVersion))
	require.NoError(t, database.Migrate(ctx, db.PublicSQL, migrations.Public, "public", database.Down, 0))
	require.Error(t, database.RequireVersion(db.PublicSQL, database.ExpectedPublicVersion))
	require.NoError(t, database.Migrate(ctx, db.PublicSQL, migrations.Public, "public", database.Up, 0))
	var n int; require.NoError(t, db.PublicSQL.QueryRow("SELECT COUNT(*) FROM offers WHERE is_default_offer").Scan(&n)); require.Equal(t, 1, n)
}
func TestRequireVersion_Dirty(t *testing.T)   // UPDATE schema_migrations SET dirty=1 → error containing "dirty"
func TestRequireVersion_Missing(t *testing.T) // on an empty DB → error containing "migrate up"
func TestOffers_SecondDefaultRejected(t *testing.T) // inserting another is_default_offer=TRUE → duplicate-key error
```
- [ ] **Step 2:** `go test -tags integration ./internal/database/` → FAIL until `testutil` exists.
- [ ] **Step 3:** Implement `testutil/mysql.go`. Build the DSN with `loc=UTC&parseTime=true&multiStatements=true` for migration; the test DSN may keep multiStatements.
- [ ] **Step 4:** `go test -tags integration ./internal/database/ -v` → PASS.
- [ ] **Step 5:** Commit `test: testcontainers MySQL harness and migration tests`.

### Task 5: New models (plain structs) and the report filter model

**Files:**
- Replace: `internal/models/user/user.go` (struct only), `internal/models/team/team.go`, `internal/models/runner/runner.go` (rename the package from `runners`), `internal/models/job/job.go` (from `jobs`), `internal/models/pipeline/pipeline.go`, `internal/models/project/project.go`, `internal/models/offer/offer.go`, `internal/models/tracking/tracking.go`
- Create: `internal/models/report/filter.go`, `internal/models/team/role_test.go`, `internal/models/report/filter_test.go`, `internal/models/models_integration_test.go`
- Complete: `internal/testutil/fixtures.go`

**Interfaces (produced; the field set is exactly the columns of Task 3):**
- `user.User{ID uint64; Email, Username, FullName string; IsAdmin bool; KeycloakSub *string; GitlabUserID *int64; CreatedAt, UpdatedAt time.Time}`, with `TableName() "users"`.
- `team.Team{ID uint64; Name, Description string; OwnerID uint64; IsPersonal bool; CreatedAt, UpdatedAt time.Time}`, `team.Member{TeamID, UserID uint64; Role Role; CreatedAt time.Time}` (`team_members`), `team.RunnerAssignment{TeamID, RunnerID uint64; IsShared bool; AssignedBy uint64; AssignedAt time.Time}` (`team_runners`).
- `team.Role string`; `RoleMember="member"`, `RoleAdmin="admin"`, `RoleOwner="owner"`; `func (r Role) AtLeast(min Role) bool`; `func ParseRole(s string) (Role, error)` (unknown → `apperr.Validation`).
- `runner.Runner{ID uint64; InstanceURL string; GitlabRunnerID int64; Description string; Active, Paused, Online bool; Status, RunnerType string; RunUntagged, GitlabIsShared bool; Platform string; Locked bool; MaximumTimeout int64; ContactedAt *time.Time; MaxConcurrent int64; SyncActive bool; SyncUserID *uint64; RegisteredBy uint64; LastJobID *int64; LastSyncedAt *time.Time; CreatedAt, UpdatedAt time.Time; Tags []string `gorm:"-"`}`, `runner.Tag{RunnerID uint64; Tag string}` (`runner_tags`).
- `job.Job{ID, RunnerID uint64; GitlabJobID int64; ProjectID, PipelineID *uint64; Name, Stage, Status, Branch, WebURL string; CreatedAt time.Time `gorm:"autoCreateTime:false"`; StartedAt, FinishedAt *time.Time; Duration, QueuedDuration float64; SyncedAt time.Time `gorm:"autoUpdateTime:false;->"`}`.
- `job.OpenStatuses = []string{"created","pending","running","waiting_for_resource","preparing","scheduled"}`; `job.FinishedStatuses = []string{"success","failed"}`.
- `job.SearchArgs{Name, Stage, Branch string; Statuses []string; PipelineID, ProjectID uint64; CreatedFrom, CreatedTo, StartedFrom, StartedTo, FinishedFrom, FinishedTo *time.Time; Order string /* "asc"|"desc", default desc by created_at */}`.
- `pipeline.Pipeline{ID uint64; InstanceURL string; GitlabPipelineID int64; ProjectID *uint64; IID int64; Ref, Status, WebURL string; CreatedAt, UpdatedAt *time.Time}`, with GORM auto-time disabled on both.
- `project.Project{ID uint64; InstanceURL string; GitlabProjectID int64; Name, PathWithNamespace, WebURL string}`.
- `offer.Offer{ID uint64; Name, Description string; MaxRunners, BasePrice int; Currency string; MaxSyncRate uint; Published, IsDefaultOffer bool; CreatedAt, UpdatedAt time.Time; DeletedAt gorm.DeletedAt}`, `offer.UserOffer{UserID, OfferID uint64}`.
- `tracking.Event{ID uint64; UUID string; Action EventType; Target, Referrer string; Timestamp time.Time}` (`tracking_events`), `tracking.Visitor` (`tracking_visitors`), and the existing `EventType` constants.
- `report.Bucket string`; `BucketHour="hour"`, `BucketDay="day"`, `BucketWeek="week"`, `BucketMonth="month"`; `func ParseBucket(s string) (Bucket, error)`; `func (b Bucket) Truncate(t time.Time) time.Time` (UTC, Monday weeks); `report.Filter` as in index §4; `func (f Filter) Validate() error` (from < to, to-from ≤ 366·24h).

- [ ] **Step 1: Write failing unit tests:**
```go
func TestRole_AtLeast(t *testing.T) // owner≥admin≥member; member.AtLeast(admin)==false
func TestParseRole_Unknown(t *testing.T) // ParseRole("root") → ErrorIs apperr.ErrValidation
func TestBucket_Truncate(t *testing.T) // 2026-12-09T15:04Z (a Wednesday): hour→15:00, day→00:00, week→2026-12-07T00:00Z, month→2026-12-01
func TestFilter_Validate(t *testing.T) // from==to → error; to-from == 367 days → error; 30 days → nil
```
- [ ] **Step 2: Write a failing integration test** `models_integration_test.go`: insert one of each model with `testutil` fixtures and read it back with `db.First`. Assert that `Runner.ContactedAt`, `Job.StartedAt == nil` and `Job.CreatedAt` survive the round trip in UTC with millisecond precision.
- [ ] **Step 3:** Implement the models and fixtures. Delete the old model files that have no replacement: `models/profile`, `models/synchronized`, `models/email` (phase 09 recreates `internal/email`), `models/queue` (phase 05 replaces it with `scheduler`), `models/gitlab`, `models/keycloak` (phase 03 recreates these as `internal/gitlabx` and `internal/auth/keycloak`), `utils`. The build will break in the services and controllers; Task 7 deletes those. In this task, the check that must pass is `go build ./internal/models/... ./internal/testutil/...`.
- [ ] **Step 4:** `go test ./internal/models/... && go test -tags integration ./internal/models/...` → PASS.
- [ ] **Step 5:** Commit `feat(models): redesigned core models matching schema 000001`.

### Task 6: `httpapi`: envelope, errors, parsing, router

**Files:**
- Create: `internal/httpapi/respond.go`, `parse.go`, `user.go`, `router.go`, `middleware.go`, plus `*_test.go`

**Interfaces (produced):**
```go
func OK(c *gin.Context, status int, data any)                       // {"data": data}
func List(c *gin.Context, items any, total int64, p Page)            // {"data": items, "meta": {"page","per_page","total"}}; nil slice → []
func Fail(c *gin.Context, err error)                                 // AbortWithStatusJSON; non-apperr → 500 {"code":"internal","message":"internal error"} and slog.Error with the cause
type Page struct{ Page, PerPage int }; func (p Page) Offset() int
func ParsePage(c *gin.Context) (Page, error)                         // defaults 1/25; per_page>100 or <1 → validation error
func ParseID(c *gin.Context, param string) (uint64, error)            // 0 or non-numeric → validation error
func ParseFilter(c *gin.Context, now time.Time) (report.Filter, error) // params: from,to,team_id,runner_id,project_id,tag,status,branch,name,bucket(default day); ids are repeated or comma-separated
func SetCurrentUser(c *gin.Context, u *user.User); func CurrentUser(c *gin.Context) (*user.User, bool); func UserID(c *gin.Context) uint64 // panics if unset (programming error: route not behind auth)
type RouteRegistrar interface{ Register(public, authed *gin.RouterGroup) }
type Deps struct { Config *config.Config; Sessions sessions.Store; Auth gin.HandlerFunc; Registrars []RouteRegistrar }
func NewRouter(d Deps) *gin.Engine   // gin.New + Recovery + request slog + CORS (once, from config) + sessions "GILMO_SESSION"; /api/v1/health; authed = /api/v1 group with d.Auth (nil → DenyAll); static SPA if HTTP.StaticDir != ""
func DenyAll(c *gin.Context)         // Fail(c, apperr.ErrUnauthorized)
```
`Fail` mapping: `*apperr.Error` → its Status, Code and Message. `gorm.ErrRecordNotFound` → 404 `not_found`. A JSON binding error → 422 `validation_failed` with the binding message.

- [ ] **Step 1: Write failing tests** (httptest + gin TestMode):
```go
func TestFail_AppErr(t *testing.T)        // Fail(apperr.Wrap(ErrNotFound,"team not found",nil)) → 404 {"error":{"code":"not_found","message":"team not found"}}
func TestFail_Unknown_NoLeak(t *testing.T) // errors.New("dial tcp 10.0.0.5: secret") → 500, body does not contain "10.0.0.5"
func TestFail_GormNotFound(t *testing.T)  // 404
func TestList_EmptyIsArray(t *testing.T)  // List(c, []int(nil), 0, Page{1,25}) → `"data":[]`
func TestParsePage(t *testing.T)          // "" → {1,25}; per_page=101 → validation; page=0 → validation
func TestParseFilter(t *testing.T)        // defaults to=now, from=now-30d, bucket=day; runner_id=1,2&runner_id=3 → [1 2 3]; from>to → validation; bad bucket → validation
func TestRouter_Health(t *testing.T)      // GET /api/v1/health → 200 {"data":{"status":"ok"}}
func TestRouter_AuthedDeniedByDefault(t *testing.T) // registrar adds authed GET /api/v1/x; Deps.Auth nil → 401 and the handler doesn't run
```
- [ ] **Step 2:** Run them → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `go test ./internal/httpapi/` → PASS.
- [ ] **Step 5:** Commit `feat(httpapi): response envelope, error mapping, parsing, router`.

### Task 7: Cut over: remove legacy layers, rewire binaries, keep offers and tracking

**Files:**
- Delete: `internal/database/database.go` (globals), `internal/controllers/{auth,jobs,login,runners,users,offers}`, `internal/services/{auth_service,jobs_service,runners_service,teams_service,user_service,projects_service,synchronizer_service}`, `internal/mapper` (phase 05 recreates the mapping in `internal/gitlabx/mapper.go`). Phases 03–06 rebuild all of these, using `git show legacy-pre-phase02:<path>` for reference.
- Create: `internal/services/offers/repository.go` (`ForUser(ctx, userID uint64) (offer.Offer, error)`: the user's offer, or the row with `is_default_offer`), `internal/services/tracking/repository.go` (`AddEvent(ctx, uuid string, action tracking.EventType, target, referrer string) error`), `internal/controllers/tracking/tracking.go` (implements `RouteRegistrar`: public `POST /api/v1/tracking` → 204, invalid body → 422 through `Fail`).
- Rewrite: `cmd/server/main.go`: `config.Load` → `database.Open` ×2 → `RequireVersion` ×2 → session store on the private DB (`gormsessions.NewStore(privateDB, true, []byte(cfg.Session.Secret))` from `github.com/gin-contrib/sessions/gorm`, then `store.Options(sessions.Options{Path:"/", MaxAge: int(cfg.Session.MaxAge.Seconds()), Secure: cfg.Session.Secure, HttpOnly: true, SameSite: http.SameSiteLaxMode})`) → `httpapi.NewRouter(Deps{Registrars: tracking})` → `http.Server{Addr, ReadHeaderTimeout: 10s}` with graceful shutdown on SIGINT/SIGTERM.
- Rewrite: `cmd/synchronizer/main.go`: loads config, opens the DBs, checks versions, logs `"synchronizer: no tasks registered"` and blocks until a signal. Phase 05 fills it in.
- Modify: `Readme.md` (new build, migrate and run instructions, link to `docs/adr`), and `../todo.md` (untick "Move packages into internal/" until this phase merges, then tick it; tick the config, AutoMigrate, migration-step, DBInterface and duplicate-errors items).
- Test: `internal/controllers/tracking/tracking_integration_test.go`, `internal/services/offers/repository_integration_test.go`

- [ ] **Step 1: Write failing tests:**
```go
func TestOffers_ForUser_DefaultWhenNone(t *testing.T)   // the seeded default offer has MaxRunners == 5
func TestOffers_ForUser_Assigned(t *testing.T)          // insert offer max 50 + user_offers → 50
func TestTracking_PostEvent(t *testing.T)               // POST /api/v1/tracking {"action":"visit","target":"/"} → 204; 1 row in tracking_events; Set-Cookie GILMO_SESSION present
```
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Delete, implement and rewire as listed.
- [ ] **Step 4:** `go build ./... && go vet ./... && go test ./... && go test -tags integration ./...` → PASS. `grep -rn "AutoMigrate\|os.Getenv" --include=*.go internal cmd` → no matches (the gormstore auto-migrate goes through its option, not through `AutoMigrate`).
- [ ] **Step 5:** Commit `refactor!: remove legacy layers; wire server and synchronizer through config and DI`.
