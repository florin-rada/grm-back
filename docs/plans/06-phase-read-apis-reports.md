# Phase 06: Read APIs & Reporting — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Read `docs/plans/00-index.md` first.

**Goal:** Expose jobs, pipelines, projects and the statistics search (with a tag filter) through the API, and build one reporting engine (scope, aggregate, fold) that serves the five report endpoints. Phases 07 and 10 reuse it.

**Architecture:** ADR-0008 (scope through `access.Service`), ADR-0009 (filters, buckets, envelope). Reports run **one** grouped SQL aggregate over `jobs` and fold the rows in Go. Tag grouping is done in Go: a runner's jobs count under each of its tags.

**Tech Stack:** GORM raw `Select`/`Group`, MySQL 8 date functions.

**Spec:** `../todo.md` § CI/CD Pipeline Visibility, § Reporting & Analytics, § Projects Endpoint, `docs/plans/00-index.md`.

## Global Constraints
- Every time filter is on `jobs.created_at`, with `[from, to)`. Defaults and limits come from `httpapi.ParseFilter`.
- Bucket SQL expressions (UTC session; the DSN uses `loc=UTC`). Use exactly these:
  - hour: `DATE_FORMAT(created_at, '%Y-%m-%d %H:00:00')`
  - day: `DATE(created_at)`
  - week: `DATE_SUB(DATE(created_at), INTERVAL WEEKDAY(created_at) DAY)`
  - month: `DATE_FORMAT(created_at, '%Y-%m-01')`
- Series are **dense**: every bucket in `[Truncate(from), to)` is present, filled with zero stats.
- `failure_rate = failed / (success + failed)`, or `0` when the denominator is 0. Rounded to 4 decimals in JSON.
- Response types (JSON field names exact):
```go
type Stats struct { JobCount int64 `json:"job_count"`; DurationSeconds float64 `json:"duration_seconds"`; AvgDurationSeconds float64 `json:"avg_duration_seconds"`; StatusCounts map[string]int64 `json:"status_counts"`; FailureRate float64 `json:"failure_rate"` }
type SeriesPoint struct { BucketStart time.Time `json:"bucket_start"`; Stats }
type Breakdown struct { Key string `json:"key"`; ID uint64 `json:"id,omitempty"`; Label string `json:"label"`; Stats Stats `json:"stats"` }
```
- Routes (all authed, under `/api/v1`):

| Route | Scope check | Response `data` |
|---|---|---|
| `GET /runners/:id/jobs` | RequireRunner member | jobs list + meta; query: `name, stage, branch, status (multi), pipeline_id, project_id, created_from/to, started_from/to, finished_from/to, order=asc\|desc` + page |
| `GET /runners/:id/jobs/latest?limit=25` | same | last N by created_at desc, limit 1..100 |
| `GET /runners/:id/pipelines` | same | pipelines with ≥1 job on this runner; query `status, ref, from, to` (pipeline created_at) + page |
| `GET /pipelines/:id` | pipeline has a job on a visible runner, else 404 | `{pipeline, project, jobs:[only jobs on visible runners]}` |
| `GET /projects` | — | projects with ≥1 job on a visible runner; `q` (substring of name/path) + page |
| `GET /projects/:id` | same rule | `{project}` |
| `GET /statistics` | filter scope | paginated jobs matching `ParseFilter` (incl. `tag`) |
| `GET /reports/runners/:id` | RequireRunner member | `{runner, totals: Stats, series: []SeriesPoint}` |
| `GET /reports/teams/:id` | Require member | `{team, totals, series, by_runner: []Breakdown}` |
| `GET /reports/projects/:id` | project visible | `{project, totals, series, by_runner: []Breakdown}` |
| `GET /reports/tags` | filter scope | `{by_tag: []Breakdown}` (key = tag; runners without tags are under `"(untagged)"`) sorted by job_count desc |
| `GET /reports/summary` | filter scope | `{runner_count, totals, series, by_status: map}` |

## Review Focus
1. **The scope is empty** (a user with no runners, or a tag filter matching nothing): every endpoint returns empty data with 200, never SQL `IN ()` errors and never all rows. Test: `TestAggregate_EmptyScopeReturnsNothing` and `TestSummary_NoRunners`.
2. **Filtering on a team or runner the user can't see** → 404, not a silently empty result and never foreign data. Test: `TestScopeRunners_ForeignTeam404`, `TestScopeRunners_ForeignRunnerID404`.
3. **Week and month buckets across a month or year boundary** (2026-12-28 … 2027-01-03, a Monday-start week). Test: `TestAggregate_WeekBucketAcrossYear`.
4. **A job with `duration = 0` and status `running`** counts in `job_count` and `status_counts` but adds 0 duration; `avg_duration` divides by the jobs with duration > 0 only. Test: `TestFoldStats_AvgIgnoresZeroDuration`.
5. **A pipeline that has jobs on both a visible and a foreign runner**: `GET /pipelines/:id` returns only the visible jobs. Test: `TestGetPipeline_HidesForeignJobs`.

---

### Task 1: Reporting engine (scope, aggregate, fold, runner metadata)

**Files:**
- Create: `internal/services/reports/scope.go`, `repository.go`, `fold.go`, `fold_test.go`, `repository_integration_test.go`, `scope_integration_test.go`

**Interfaces:**
```go
type Scoper struct{ access *access.Service; repo *Repository }
func NewScoper(a *access.Service, r *Repository) *Scoper
func (s *Scoper) ScopeRunners(ctx context.Context, userID uint64, f report.Filter) ([]uint64, error)
// visible ∩ f.RunnerIDs (an id not visible → ErrNotFound "runner not found") ∩ runners of f.TeamIDs (each team: Require member) ∩ runners having ANY of f.Tags; sorted asc

type GroupKey int; const (GroupRunner GroupKey = iota; GroupProject; GroupBucket)
type AggQuery struct { RunnerIDs []uint64; From, To time.Time; ProjectIDs []uint64; Statuses, Branches, Names []string; GroupBy []GroupKey; Bucket report.Bucket }
type AggRow struct { RunnerID, ProjectID uint64; BucketStart time.Time; Status string; JobCount int64; DurationSeconds float64; DurationJobCount int64 }  // always grouped by status as well; DurationJobCount = COUNT(duration > 0)
func (r *Repository) Aggregate(ctx context.Context, q AggQuery) ([]AggRow, error)     // len(RunnerIDs)==0 → nil, nil (no query)
type RunnerMeta struct{ Runner runner.Runner; TeamIDs []uint64; Tags []string }
func (r *Repository) LoadRunnerMeta(ctx context.Context, ids []uint64) (map[uint64]RunnerMeta, error)
func (r *Repository) RunnersWithAnyTag(ctx context.Context, ids []uint64, tags []string) ([]uint64, error)
func (r *Repository) TeamRunnerIDs(ctx context.Context, teamIDs []uint64) ([]uint64, error)

func FoldStats(rows []AggRow) Stats
func FoldSeries(rows []AggRow, from, to time.Time, b report.Bucket) []SeriesPoint   // dense
func FoldBy(rows []AggRow, key func(AggRow) []string) map[string]Stats              // a row may map to several keys (tags)
```
- [ ] **Step 1: Failing unit tests** (`fold_test.go`): `TestFoldStats_AvgIgnoresZeroDuration`, `TestFoldStats_FailureRate` (3 success, 1 failed, 2 canceled → 0.25), `TestFoldSeries_DenseFillsGaps` (from 12-01 to 12-04 by day → 3 points, the middle one zero), `TestFoldBy_MultiKey`.
- [ ] **Step 2: Failing integration tests:** `TestAggregate_GroupByRunnerAndDay`, `TestAggregate_RespectsFromToExclusive`, `TestAggregate_WeekBucketAcrossYear`, `TestAggregate_EmptyScopeReturnsNothing`, `TestScopeRunners_TagsAnyMatch`, `TestScopeRunners_ForeignTeam404`, `TestScopeRunners_ForeignRunnerID404`, `TestLoadRunnerMeta`.
- [ ] **Step 3:** Run → FAIL. **Step 4:** Implement. **Step 5:** Run → PASS.
- [ ] **Step 6:** Commit `feat(reports): scoped aggregation engine`.

### Task 2: Jobs endpoints

**Files:**
- Create: `internal/services/jobs/repository.go`, `service.go`, `repository_integration_test.go`; `internal/controllers/jobs/jobs.go`, `jobs_integration_test.go`

**Interfaces:**
```go
func (r *Repository) Search(ctx context.Context, runnerIDs []uint64, a job.SearchArgs, p httpapi.Page) ([]job.Job, int64, error)  // name/stage/branch: LIKE %x% with the user input escaped (%, _ , \)
func (r *Repository) Latest(ctx context.Context, runnerID uint64, limit int) ([]job.Job, error)
func (s *Service) ListRunnerJobs(ctx context.Context, actorID, runnerID uint64, a job.SearchArgs, p httpapi.Page) ([]job.Job, int64, error)
func (s *Service) LatestRunnerJobs(ctx context.Context, actorID, runnerID uint64, limit int) ([]job.Job, error)
func (s *Service) SearchStatistics(ctx context.Context, actorID uint64, f report.Filter, p httpapi.Page) ([]job.Job, int64, error) // ScopeRunners then Search
func ParseSearchArgs(c *gin.Context) (job.SearchArgs, error)   // in controller package
```
- [ ] **Step 1: Failing tests:** `TestSearch_LikeEscapesWildcards` (name `"a%"` matches only a literal `a%`), `TestSearch_StatusMulti`, `TestSearch_Pagination_Total`; HTTP: `TestListRunnerJobs_Foreign404`, `TestLatest_LimitBounds` (limit=101 → 422), `TestStatistics_TagFilter` (jobs of a runner tagged `docker` only).
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(jobs): job search, latest jobs and statistics with tag filter`.

### Task 3: Pipelines and projects endpoints

**Files:**
- Create: `internal/services/pipelines/{repository,service}.go`, `internal/services/projects/{repository,service}.go`, controllers `internal/controllers/pipelines/pipelines.go`, `internal/controllers/projects/projects.go`, integration tests for each.

**Interfaces:**
```go
// pipelines
func (r *Repository) ListForRunner(ctx context.Context, runnerID uint64, status, ref string, from, to *time.Time, p httpapi.Page) ([]pipeline.Pipeline, int64, error) // EXISTS (job on runner)
func (r *Repository) Get(ctx context.Context, id uint64) (pipeline.Pipeline, error)
func (r *Repository) JobsOnRunners(ctx context.Context, pipelineID uint64, runnerIDs []uint64) ([]job.Job, error)
type PipelineDetail struct{ Pipeline pipeline.Pipeline `json:"pipeline"`; Project *project.Project `json:"project"`; Jobs []job.Job `json:"jobs"` }
func (s *Service) Get(ctx context.Context, actorID, pipelineID uint64) (PipelineDetail, error)   // no visible job → ErrNotFound
// projects
func (r *Repository) ListVisible(ctx context.Context, runnerIDs []uint64, q string, p httpapi.Page) ([]project.Project, int64, error)
func (r *Repository) GetVisible(ctx context.Context, runnerIDs []uint64, id uint64) (project.Project, error)
```
- [ ] **Step 1: Failing integration tests:** `TestRunnerPipelines_OnlyWithJobsOnRunner`, `TestGetPipeline_HidesForeignJobs`, `TestGetPipeline_NoVisibleJobs404`, `TestProjects_OnlyVisible_Search`, `TestProject_Foreign404`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(api): pipelines and projects endpoints`. Tick the Pipeline Visibility and Projects items in `../todo.md`.

### Task 4: Report endpoints

**Files:**
- Create: `internal/services/reports/service.go`, `service_integration_test.go`; `internal/controllers/reports/reports.go`, `reports_integration_test.go`

**Interfaces:**
```go
type RunnerReport struct{ Runner runner.Runner `json:"runner"`; Totals Stats `json:"totals"`; Series []SeriesPoint `json:"series"` }
type TeamReport struct{ Team team.Team `json:"team"`; Totals Stats `json:"totals"`; Series []SeriesPoint `json:"series"`; ByRunner []Breakdown `json:"by_runner"` }
type ProjectReport struct{ Project project.Project `json:"project"`; Totals Stats `json:"totals"`; Series []SeriesPoint `json:"series"`; ByRunner []Breakdown `json:"by_runner"` }
type TagsReport struct{ ByTag []Breakdown `json:"by_tag"` }
type SummaryReport struct{ RunnerCount int `json:"runner_count"`; Totals Stats `json:"totals"`; Series []SeriesPoint `json:"series"`; ByStatus map[string]int64 `json:"by_status"` }
func (s *Service) Runner(ctx context.Context, actorID, runnerID uint64, f report.Filter) (RunnerReport, error)
func (s *Service) Team(ctx context.Context, actorID, teamID uint64, f report.Filter) (TeamReport, error)
func (s *Service) Project(ctx context.Context, actorID, projectID uint64, f report.Filter) (ProjectReport, error)
func (s *Service) Tags(ctx context.Context, actorID uint64, f report.Filter) (TagsReport, error)
func (s *Service) Summary(ctx context.Context, actorID uint64, f report.Filter) (SummaryReport, error)
```
For runner, team and project reports, the path id is combined with the query filter: the path id is intersected with the scope, so the other filter params still apply.

- [ ] **Step 1: Failing integration tests** (fixtures: 2 teams, 3 runners with tags, jobs spread over 3 days with mixed statuses): `TestRunnerReport_TotalsAndDenseSeries`, `TestTeamReport_ByRunnerSorted`, `TestProjectReport_OnlyVisibleRunners`, `TestTagsReport_JobCountedPerTag_Untagged`, `TestSummary_NoRunners` (200, zero totals, dense zero series), `TestReports_Foreign404` (team, runner, project).
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** `go test -tags "integration testauth" ./...` → PASS.
- [ ] **Step 5:** Commit `feat(reports): runner, team, project, tag and summary reports`. Tick the Reporting & Analytics items in `../todo.md`.
