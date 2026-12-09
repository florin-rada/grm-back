# Phase 10: Dashboard & Data Export — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Read `docs/plans/00-index.md` first.

**Goal:** Dashboard summary endpoints (overview, runner utilization, top offenders) and streaming exports of jobs (CSV/JSON) and cost reports (CSV).

**Architecture:** Read-only composition of the phase 06 engine (`reports.Scoper`, `Aggregate`, `LoadRunnerMeta`) and the phase 07 `cost.Calculator`. Exports stream rows from the DB without loading everything into memory. If phase 08 has merged, the overview includes open-insight counts; otherwise that field is omitted (phases 08 and 10 can run in parallel; see Task 1).

**Tech Stack:** `encoding/csv`, `encoding/json` (streaming encoder), GORM `Rows()`.

**Spec:** `../todo.md` § Dashboard / Summary Endpoints, § Data Export.

## Global Constraints
- Every endpoint is authed and scoped by `reports.Scoper.ScopeRunners` with `httpapi.ParseFilter`.
- Export cap: 100 000 rows. Count first; above the cap → 422 `validation_failed` with the message `"export exceeds 100000 rows; narrow the filter"`.
- Export headers: `Content-Type: text/csv; charset=utf-8` or `application/json`, and `Content-Disposition: attachment; filename="jobs-<from:YYYYMMDD>-<to:YYYYMMDD>.csv"` (likewise `.json`, `cost-report-…csv`).
- CSV injection guard: a cell starting with `=`, `+`, `-`, `@`, `\t` or `\r` is prefixed with `'`.
- Times in exports: RFC 3339 UTC. An empty cell for a NULL time.
- Routes:

| Route | Response |
|---|---|
| `GET /dashboard/overview` | `{total_runners, active_runners, running_jobs, pending_jobs, failures_24h, recent_failures: [10 latest failed jobs], cost_today: Moneys, open_insights?: {info, warning, critical}}` |
| `GET /dashboard/runner_utilization` | `{window_seconds, runners: [{runner_id, description, max_concurrent, busy_seconds, capacity_seconds, utilization_pct}]}` sorted by utilization desc |
| `GET /dashboard/top_offenders?limit=5` | `{by_cost: {runners: map[currency][]…, projects: map[currency][]…, jobs: map[currency][]…}, by_failure_rate: {runners: […], projects: […]}}` |
| `GET /export/jobs.csv`, `GET /export/jobs.json` | stream of jobs matching the filter (same params as `GET /statistics`) |
| `GET /export/cost_report.csv` | rows of `/reports/cost` with `group_by` |

- Definitions: `active_runners` = `online && !paused`. `running_jobs` / `pending_jobs` = current count with status `running` / `pending`, regardless of the time filter. `failures_24h` = status `failed` with `created_at >= now-24h`. `cost_today` = cost of jobs created since 00:00 UTC today. Utilization: `capacity_seconds = window_seconds × max(1, max_concurrent)`, `busy_seconds = Σ duration` of jobs created in the window, `utilization_pct = min(100, busy/capacity×100)`, rounded to 1 decimal. The failure-rate offender lists include only entities with at least `Insights.FailureMinJobs` (default 10) finished jobs in the window, so phase 10 reads that value from config even when phase 08 isn't merged. Add the `Insights` config struct with that one field if it doesn't exist yet. Coordinate: if phase 08 lands first, reuse its struct.

## Review Focus
1. **An export over the cap** → 422 **before** any body bytes are written (headers must not be sent before the count check). Test: `TestExportJobs_OverCap422`.
2. **CSV injection**: a job named `=HYPERLINK("http://x")` is exported as `'=HYPERLINK(...)`. Test: `TestExportJobsCSV_EscapesFormulas`.
3. **The client disconnects mid-stream**: the handler stops on `ctx.Done()` and closes `Rows` (no goroutine or connection leak). Test: `TestExportJobs_ContextCancelStops` (cancel after the first flush; assert that `rows.Close` ran, using a counting wrapper or `db.Stats().InUse == 0` afterwards).
4. **A runner with `max_concurrent = 0`** is treated as capacity 1, not divide-by-zero, and utilization is capped at 100. Test: `TestUtilization_ZeroConcurrentAndCap`.
5. **A user with no runners**: the dashboard returns zeros and empty lists with 200. Test: `TestOverview_NoRunners`.

---

### Task 1: Dashboard overview and utilization

**Files:**
- Create: `internal/services/dashboard/service.go`, `repository.go`, `service_integration_test.go`; `internal/controllers/dashboard/dashboard.go`

**Interfaces:**
```go
type InsightCounter interface{ OpenCountsBySeverity(ctx context.Context, runnerIDs []uint64) (map[string]int64, error) } // optional; nil → field omitted
type Overview struct{ TotalRunners int `json:"total_runners"`; ActiveRunners int `json:"active_runners"`; RunningJobs int64 `json:"running_jobs"`; PendingJobs int64 `json:"pending_jobs"`; Failures24h int64 `json:"failures_24h"`; RecentFailures []job.Job `json:"recent_failures"`; CostToday cost.Moneys `json:"cost_today"`; OpenInsights map[string]int64 `json:"open_insights,omitempty"` }
type Utilization struct{ RunnerID uint64 `json:"runner_id"`; Description string `json:"description"`; MaxConcurrent int64 `json:"max_concurrent"`; BusySeconds, CapacitySeconds, UtilizationPct float64 }
func (s *Service) Overview(ctx context.Context, actorID uint64, f report.Filter, now time.Time) (Overview, error)
func (s *Service) Utilization(ctx context.Context, actorID uint64, f report.Filter) (window float64, rows []Utilization, err error)
```
If phase 08 is merged, add `insights.Repository.OpenCountsBySeverity` and pass it in `cmd/server`. Otherwise pass nil and leave a `// TODO(phase-08)` comment in `main.go`.

- [ ] **Step 1: Failing integration tests:** `TestOverview_Counts` (fixtures: 2 online runners, 1 paused, jobs running, pending and failed at various times, a per-team cost model), `TestOverview_NoRunners`, `TestOverview_ForeignRunnerFilter404`, `TestUtilization_Basic` (1 runner, max_concurrent 2, a 1-day window, 4h of jobs → 8.3 %), `TestUtilization_ZeroConcurrentAndCap`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(dashboard): overview and runner utilization`.

### Task 2: Top offenders

**Files:**
- Modify: `internal/services/dashboard/service.go`, the controller and the tests

**Interfaces:**
```go
type Offender struct{ ID uint64 `json:"id"`; Label string `json:"label"`; Cost *cost.Money `json:"cost,omitempty"`; FailureRate *float64 `json:"failure_rate,omitempty"`; JobCount int64 `json:"job_count"` }
type TopOffenders struct {
	ByCost        struct{ Runners, Projects map[string][]Offender; Jobs map[string][]cost.JobCost } `json:"by_cost"`
	ByFailureRate struct{ Runners, Projects []Offender }                                          `json:"by_failure_rate"`
}
func (s *Service) TopOffenders(ctx context.Context, actorID uint64, f report.Filter, limit int) (TopOffenders, error) // limit 1..50, default 5
```
Reuse `cost.Calculator.TopRunners`/`TopJobs`, `Breakdown(group_by=project)` (take the top N per currency), and `reports.Aggregate` grouped by runner or project with `FoldStats` for failure rate.

- [ ] **Step 1: Failing integration tests:** `TestTopOffenders_ByCostPerCurrency`, `TestTopOffenders_FailureRateMinJobs` (a runner with 3/3 failed is excluded; 6/12 included), `TestTopOffenders_LimitBounds`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(dashboard): top offenders by cost and failure rate`. Tick the Dashboard items in `../todo.md`.

### Task 3: Exports

**Files:**
- Create: `internal/services/export/jobs.go`, `cost.go`, `csvsafe.go`, `csvsafe_test.go`, `export_integration_test.go`; `internal/controllers/export/export.go`

**Interfaces:**
```go
type JobRow struct{ ID uint64; GitlabJobID int64; RunnerID uint64; RunnerDescription, ProjectPath string; GitlabPipelineID *int64; Name, Stage, Status, Branch string; CreatedAt time.Time; StartedAt, FinishedAt *time.Time; Duration, QueuedDuration float64; WebURL string }
var JobCSVHeader = []string{"id","gitlab_job_id","runner_id","runner_description","project","gitlab_pipeline_id","name","stage","status","branch","created_at","started_at","finished_at","duration_seconds","queued_duration_seconds","web_url"}
func (s *Service) CountJobs(ctx context.Context, actorID uint64, f report.Filter) (int64, []uint64 /*scope*/, error)
func (s *Service) StreamJobs(ctx context.Context, scope []uint64, f report.Filter, each func(JobRow) error) error   // rows.Next loop; checks ctx.Err() each row; ORDER BY jobs.created_at, jobs.id
func SafeCell(s string) string
var CostCSVHeader = []string{"group_key","group_id","label","currency","amount","job_count","duration_seconds","unpriced_jobs"}
```
Controller order: parse → `CountJobs` → cap check (422) → set headers → stream (CSV: `csv.Writer`, flushing every 500 rows; JSON: write `[`, encode each row with a `json.Encoder`, commas between, `]`).

- [ ] **Step 1: Failing tests:** unit `TestSafeCell` (`"=1+1"` → `"'=1+1"`, `"-5"` → `"'-5"`, `"abc"` unchanged); integration `TestExportJobsCSV_HeaderAndRows`, `TestExportJobsCSV_EscapesFormulas`, `TestExportJobsJSON_ValidArray` (`json.Unmarshal` into `[]JobRow`, length matches), `TestExportJobs_OverCap422` (make the cap injectable through a `Service.MaxRows` field and set it to 3 in the test), `TestExportJobs_ContextCancelStops`, `TestExportJobs_TagFilter`, `TestExportCostCSV_OneRowPerCurrencyPerGroup`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** `go build ./... && go vet ./... && go test ./... && go test -tags "integration testauth" ./...` → PASS.
- [ ] **Step 5:** Commit `feat(export): streaming job CSV/JSON and cost report CSV`. Tick the Data Export items and "integration tests for critical HTTP routes" in `../todo.md`.
