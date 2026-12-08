# Phase 08: Insights & Optimization — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Read `docs/plans/00-index.md` first.

**Goal:** Detect idle, zombie, underutilized, high-failure-rate, cost-spike and sync-failure conditions per runner. Store them as insights with a deduplicated open/resolved lifecycle, computed by a scheduled synchronizer task, and expose them through the API.

**Architecture:** ADR-0011 (detectors, thresholds, lifecycle, the `open_key` uniqueness). Facts are loaded with the phase 06 `reports.Repository.Aggregate` and the phase 07 `cost.Calculator.Rates`. Sync failures come through the phase 05 `syncer.FailureReporter` interface.

**Tech Stack:** GORM, MySQL 8 JSON column, `internal/scheduler`.

**Spec:** `../todo.md` § Insights & Optimization, ADR-0011.

## Global Constraints
- Migration `public/000003_insights` (reserved). `ExpectedPublicVersion = 3`.
- Config `Insights Insights `envPrefix:"INSIGHTS_"``: `Interval` (15m), `Window` (168h), `IdleAfter` (24h), `ZombieAfter` (24h), `UnderutilizedMinJobs` (5), `FailureMinJobs` (10), `FailureRatePct` (25), `CostSpikePct` (50), `ManualResolveSnooze` (24h). Env names are upper snake case of the field (`INSIGHTS_IDLE_AFTER`, …).
- Detectors are pure (no I/O, `now` injected).
- `details` JSON always contains `"value"` (a number) for the threshold-based types: idle → hours since the last job; zombie → hours since contact; underutilized → job count; high_failure_rate → failure %; cost_spike → increase %. Phase 09 compares alert thresholds against `details.value`.
- Routes (authed): `GET /insights` (query `runner_id` multi, `type` multi, `severity` multi, `status=open|resolved|all` default open, page), `GET /runners/:id/insights` (same, minus runner_id), `PUT /insights/:id/resolve` (admin on any team of the runner; already resolved → 409).

## Review Focus
1. **A detector firing on consecutive runs** must update `last_seen_at`, not insert duplicates. The DB unique `open_key` also enforces this. Test: `TestRun_SecondRunUpdatesNotDuplicates`.
2. **A manually resolved insight whose condition still holds** stays resolved until the snooze has passed, then reopens as a **new** row. Test: `TestRun_ManualResolveSnooze`.
3. **A runner with zero jobs in the previous window** gets no `cost_spike` (division by zero). An unpriced runner gets no `cost_spike` either. Test rows in `TestDetect`.
4. **Priority rules**: zombie suppresses idle and underutilized, and idle suppresses underutilized. A runner that is offline but was contacted recently isn't a zombie. Test rows in `TestDetect`.
5. **Sync-failure insights aren't auto-resolved by the periodic run.** Only `RunnerSyncSucceeded` resolves them. Test: `TestRun_DoesNotTouchSyncFailure`.

---

### Task 1: Migration, model, repository

**Files:**
- Create: `migrations/public/000003_insights.up.sql` / `.down.sql`, `internal/models/insight/insight.go`, `internal/services/insights/repository.go`, `repository_integration_test.go`
- Modify: `internal/database/version.go`, `internal/testutil/fixtures.go` (`Insight(...)`)

**Migration (exact):**
```sql
CREATE TABLE insights (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  runner_id BIGINT UNSIGNED NOT NULL,
  type ENUM('idle','zombie','underutilized','high_failure_rate','cost_spike','sync_failure') NOT NULL,
  severity ENUM('info','warning','critical') NOT NULL,
  description VARCHAR(1000) NOT NULL, details JSON NOT NULL,
  detected_at DATETIME(3) NOT NULL, last_seen_at DATETIME(3) NOT NULL,
  resolved_at DATETIME(3) NULL, resolved_by BIGINT UNSIGNED NULL, resolution ENUM('auto','manual') NULL,
  open_key TINYINT AS (IF(resolved_at IS NULL, 1, NULL)) STORED,
  UNIQUE KEY uq_insights_open (runner_id, type, open_key),
  KEY ix_insights_runner_resolved (runner_id, resolved_at),
  CONSTRAINT fk_insights_runner FOREIGN KEY (runner_id) REFERENCES runners(id) ON DELETE CASCADE,
  CONSTRAINT fk_insights_resolved_by FOREIGN KEY (resolved_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
```

**Interfaces:**
```go
// models/insight
type Type string   // TypeIdle, TypeZombie, TypeUnderutilized, TypeHighFailureRate, TypeCostSpike, TypeSyncFailure
type Severity string // SeverityInfo, SeverityWarning, SeverityCritical
type Insight struct{ ID, RunnerID uint64; Type Type; Severity Severity; Description string; Details datatypes.JSONMap /* or map[string]any with a Scanner */; DetectedAt, LastSeenAt time.Time; ResolvedAt *time.Time; ResolvedBy *uint64; Resolution *string }
// repository
func (r *Repository) Open(ctx context.Context) ([]insight.Insight, error)                                   // all open (system-wide, for Run)
func (r *Repository) LastManualResolve(ctx context.Context) (map[RunnerType]time.Time, error)              // RunnerType{RunnerID uint64; Type insight.Type}
func (r *Repository) Insert(ctx context.Context, in insight.Insight) error                                  // duplicate open → ErrConflict
func (r *Repository) Touch(ctx context.Context, id uint64, lastSeen time.Time, details map[string]any, sev insight.Severity, desc string) error
func (r *Repository) Resolve(ctx context.Context, id uint64, at time.Time, by *uint64, resolution string) (bool, error) // WHERE resolved_at IS NULL; false if already resolved
func (r *Repository) List(ctx context.Context, runnerIDs []uint64, f ListFilter, p httpapi.Page) ([]insight.Insight, int64, error)
type ListFilter struct{ Types []insight.Type; Severities []insight.Severity; Status string }
```
(Use `gorm.io/datatypes` for JSON, or a small `JSONMap` type with `Scan`/`Value` in `models/insight`. Prefer the latter to avoid a new dependency.)

- [ ] **Step 1: Failing integration tests:** `TestInsert_SecondOpenSameTypeConflicts`, `TestResolve_ThenInsertAllowed` (after resolve, a new open row is accepted), `TestResolve_Twice_SecondFalse`, `TestList_StatusFilter`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(insights): schema, model and repository`.

### Task 2: Detectors (pure)

**Files:**
- Create: `internal/services/insights/detect.go`, `detect_test.go`; modify `internal/config/config.go` (`Insights`).

**Interfaces:**
```go
type RunnerFacts struct {
	Runner            runner.Runner
	LastJobAt         *time.Time
	JobsInWindow      int64
	SuccessInWindow   int64
	FailedInWindow    int64
	CostCurrent       decimal.Decimal // last Window
	CostPrevious      decimal.Decimal // the Window before
	Priced            bool
	Currency          string
}
type Finding struct{ Type insight.Type; Severity insight.Severity; Description string; Details map[string]any }
func Detect(f RunnerFacts, th config.Insights, now time.Time) []Finding
```
Rules: exactly ADR-0011's table, plus these priority rules. Zombie: `!Online && ContactedAt != nil && now-ContactedAt > ZombieAfter`, or `!Online && ContactedAt == nil && Runner.CreatedAt older than ZombieAfter`. If zombie, skip idle and underutilized. Idle: `Online && (LastJobAt == nil || now-LastJobAt > IdleAfter)`. If idle, skip underutilized. Description texts are short English sentences that include the number, e.g. `"No jobs for 31h"`, `"Failure rate 42.0% over last 7d (21/50)"`.

- [ ] **Step 1: Failing test** `TestDetect`, a table with rows for: healthy (no findings), zombie (contacted 30h ago, offline), offline but contacted 1h ago (no zombie), zombie suppresses idle, idle (online, last job 30h), idle suppresses underutilized, underutilized (online, 3 jobs, last job 1h), failure 30% with 20 jobs → warning, failure 50% with only 4 jobs → none, cost spike 100→160 → value 60, previous 0 → none, unpriced → none, multiple findings (zombie + high failure).
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(insights): pure runner detectors`.

### Task 3: Insights run (lifecycle) and the DB failure reporter

**Files:**
- Create: `internal/services/insights/service.go`, `facts.go`, `failure_reporter.go`, `service_integration_test.go`
- Modify: `cmd/synchronizer/wire.go`: replace `LogFailureReporter` with `insights.DBFailureReporter`, and add `Task{Name:"insights", Interval: cfg.Insights.Interval, Run: insightsSvc.Run}`

**Interfaces:**
```go
type FactsLoader struct{ db *gorm.DB; reports *reports.Repository; rates RateSource }   // RateSource = cost.Calculator.Rates
func (l *FactsLoader) Load(ctx context.Context, now time.Time, th config.Insights) ([]RunnerFacts, error) // every runner; one Aggregate per window (current, previous) grouped by runner; MAX(created_at) per runner
type Service struct{…}
func NewService(repo *Repository, facts *FactsLoader, th config.Insights, now func() time.Time, log *slog.Logger) *Service
type RunResult struct{ Opened, Updated, AutoResolved, Snoozed int; NewInsightIDs []uint64 }
func (s *Service) Run(ctx context.Context) (RunResult, error)     // the scheduler adapter discards the result
type DBFailureReporter struct{ repo *Repository; now func() time.Time }
func (d *DBFailureReporter) RunnerSyncFailed(ctx context.Context, runnerID uint64, reason string) error   // open or touch sync_failure, details {"reason": reason}, critical
func (d *DBFailureReporter) RunnerSyncSucceeded(ctx context.Context, runnerID uint64) error              // auto-resolve an open sync_failure, if any
```
Lifecycle per ADR-0011. `Run` never opens, touches or resolves `sync_failure`. `RunResult.NewInsightIDs` is used by phase 09.

- [ ] **Step 1: Failing integration tests:** `TestRun_OpensInsight`, `TestRun_SecondRunUpdatesNotDuplicates`, `TestRun_AutoResolvesWhenConditionClears`, `TestRun_ManualResolveSnooze` (resolved manually 1h ago → snoozed; 25h ago → a new row), `TestRun_DoesNotTouchSyncFailure`, `TestDBFailureReporter_OpenThenResolve`, `TestFactsLoader_WindowsAndLastJob`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement and wire. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(insights): scheduled insight computation and sync-failure reporting`.

### Task 4: Insights endpoints

**Files:**
- Create: `internal/controllers/insights/insights.go`, `insights_integration_test.go`; `internal/services/insights/query.go`

**Interfaces:**
```go
func (s *QueryService) List(ctx context.Context, actorID uint64, runnerIDs []uint64, f ListFilter, p httpapi.Page) ([]insight.Insight, int64, error) // runnerIDs: requested ∩ visible (a requested id that isn't visible → 404); empty request → all visible
func (s *QueryService) Resolve(ctx context.Context, actorID, insightID uint64) (insight.Insight, error)                              // RequireRunner(admin); already resolved → ErrConflict
```
- [ ] **Step 1: Failing integration tests:** `TestListInsights_OnlyVisibleRunners`, `TestListInsights_DefaultOpenOnly`, `TestRunnerInsights_Foreign404`, `TestResolve_MemberForbidden403`, `TestResolve_Admin_SetsManual`, `TestResolve_AlreadyResolved409`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** `go test -tags "integration testauth" ./...` → PASS.
- [ ] **Step 5:** Commit `feat(insights): list and resolve endpoints`. Tick the Insights items and "unit tests for insight detection" in `../todo.md`.
