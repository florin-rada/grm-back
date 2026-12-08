# Phase 05: Synchronizer — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Read `docs/plans/00-index.md` first.

**Goal:** The synchronizer binary regularly syncs every active runner's attributes, tags, jobs, pipelines and projects from GitLab, using each runner's sync user's credentials. It reports failures through an interface that phase 08 backs with insights. It provides a scheduler that phases 08 and 09 register tasks on.

**Architecture:** ADR-0014 (cursor sync), ADR-0006 (`ClientFactory`), ADR-0011 (scheduler semantics). For reference, the old code is at `git show legacy-pre-phase02:services/jobs_service/jobs_service.go` and `cmd/synchronizer/main.go`. Don't port its date-range binary search.

**Tech Stack:** GitLab client-go v2 (`Runners.GetRunnerDetails`, `Runners.ListRunnerJobs` with `OrderBy:"id", Sort:"desc"`, `Jobs.GetJob`, `Pipelines.GetPipeline`), `golang.org/x/sync/errgroup`, GORM `clause.OnConflict`.

**Spec:** ADR-0014, `../todo.md` § CI/CD Pipeline Visibility (data side), `docs/plans/00-index.md`.

## Global Constraints
- Config (add to `internal/config`): `Sync Sync `envPrefix:"SYNC_"`` with `Interval time.Duration` (`INTERVAL`, 60s), `BackfillDays int` (`BACKFILL_DAYS`, 30), `MaxPagesPerRun int` (`MAX_PAGES_PER_RUN`, 50), `MaxOpenJobRefresh int` (`MAX_OPEN_JOB_REFRESH`, 100), `MaxNewPipelineFetch int` (`MAX_NEW_PIPELINE_FETCH`, 100), `Concurrency int` (`CONCURRENCY`, 8), `RunnerTimeout time.Duration` (`RUNNER_TIMEOUT`, 2m). `Validate`: every value > 0.
- An error on one runner never stops the others, and never crashes the process.
- All writes for one runner happen in one transaction.
- Every timestamp from GitLab is converted to UTC. A nil `StartedAt` or `FinishedAt` stays nil. The old mapper dereferenced nil pointers; don't repeat that.

## Review Focus
1. **A job seen while `running`, then finished later**: the stored row must be updated by the open-job refresh. Test: `TestSync_RefreshesOpenJobs`.
2. **The page cap is reached on the first sync**: the cursor is still set to the highest id, the gap is logged, and the next run doesn't fetch the same pages again. Test: `TestSync_PageCapSetsCursorAndLogsGap`.
3. **The sync user's token is revoked (GitLab 401)**: `FailureReporter.RunnerSyncFailed` is called, the cursor doesn't move, and the other runners still sync. Test: `TestSyncAll_OneUserUnauthorized_OthersContinue`.
4. **A job whose project or pipeline is missing (nil `job.Pipeline`)** must be stored with NULL foreign keys, not panic. Test: `TestJobFromGitlab_NilPipelineAndProject`.
5. **A run that takes longer than the interval**: the scheduler must skip the overlapping tick, not run two syncs at once. Test: `TestScheduler_NoOverlap`.

---

### Task 1: Scheduler

**Files:**
- Create: `internal/scheduler/scheduler.go`, `scheduler_test.go`

**Interfaces:**
```go
type Task struct {
	Name     string
	Interval time.Duration          // ignored when After != ""
	After    string                 // run right after the named task completes (successfully or not)
	Run      func(ctx context.Context) error
}
type Scheduler struct{…}
func New(logger *slog.Logger) *Scheduler
func (s *Scheduler) Add(t Task) error                  // duplicate name, or After naming an unknown task (checked at Start) → error
func (s *Scheduler) Start(ctx context.Context) error   // runs every interval task once immediately, then on its ticker; blocks until ctx is done, then waits ≤30s for running tasks
```
Semantics: at most one running instance per task (an overlapping tick is skipped with an info log `"task still running, tick skipped"`). Errors are logged with the task name and don't stop the scheduler. A panic in `Run` is recovered and logged.

- [ ] **Step 1: Failing tests** (short intervals, `t.Context()`): `TestScheduler_RunsImmediatelyAndPeriodically` (≥3 runs within 35ms at a 10ms interval), `TestScheduler_NoOverlap` (Run sleeps 50ms with a 10ms interval → max concurrent == 1), `TestScheduler_AfterChains` (B runs after each A), `TestScheduler_PanicRecovered`, `TestScheduler_StopsOnCancel`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** `go test -race ./internal/scheduler/` → PASS.
- [ ] **Step 5:** Commit `feat(scheduler): periodic task runner without overlap`.

### Task 2: GitLab mappers and the job walk

**Files:**
- Modify: `internal/gitlabx/mapper.go` (+ tests)
- Create: `internal/gitlabx/jobwalk.go`, `jobwalk_test.go` (with `gitlabtest.Fake`)

**Interfaces:**
```go
func JobFromGitlab(j *gl.Job) job.Job                       // RunnerID/ProjectID/PipelineID left 0/nil (resolved in the repository); GitlabJobID=j.ID; Branch=j.Ref; WebURL=j.WebURL; times → UTC, nil stays nil
func ProjectFromJob(instanceURL string, j *gl.Job) (project.Project, bool)    // false if j.Project == nil
func PipelineFromJob(instanceURL string, j *gl.Job) (pipeline.Pipeline, bool) // false if j.Pipeline.ID == 0
func PipelineFromGitlab(instanceURL string, p *gl.Pipeline) pipeline.Pipeline

type WalkLimits struct{ Horizon time.Time; MaxPages int }
type WalkResult struct{ Jobs []*gl.Job; HighestID *int64; HitPageCap bool; Pages int }
func WalkNewJobs(ctx context.Context, c *gl.Client, gitlabRunnerID int64, lastJobID *int64, lim WalkLimits) (WalkResult, error) // ADR-0014 step 2
```

- [ ] **Step 1: Failing tests:** `TestJobFromGitlab_NilPipelineAndProject`, `TestJobFromGitlab_TimesUTC` (a +02:00 input → UTC output), `TestWalkNewJobs_StopsAtCursor` (jobs 1..250 with cursor 200 → returns 201..250, 1 page), `TestWalkNewJobs_StopsAtHorizon`, `TestWalkNewJobs_PageCap` (jobs 1..1000, MaxPages 2 → 200 jobs, HitPageCap, HighestID=1000), `TestWalkNewJobs_EmptyRunner` (HighestID nil).
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(gitlab): job mappers and cursor walk`.

### Task 3: Sync repository

**Files:**
- Create: `internal/services/syncer/repository.go`, `repository_integration_test.go`

**Interfaces:**
```go
type RunnerToSync struct{ runner.Runner }            // sync_active=1; SyncUserID may be nil
type OpenJob struct{ JobID uint64; GitlabJobID, GitlabProjectID int64 }
type Batch struct {
	Runner    runner.Runner          // updated attributes + Tags + LastJobID + LastSyncedAt
	Projects  []project.Project
	Pipelines []PipelineWithProject  // {pipeline.Pipeline; GitlabProjectID int64}
	Jobs      []JobWithRefs          // {job.Job; GitlabProjectID, GitlabPipelineID int64}
}
func (r *Repository) RunnersToSync(ctx context.Context) ([]RunnerToSync, error)
func (r *Repository) OpenJobs(ctx context.Context, runnerID uint64, limit int) ([]OpenJob, error)   // status IN job.OpenStatuses, join projects, ORDER BY created_at ASC
func (r *Repository) UnknownPipelineIDs(ctx context.Context, instanceURL string, gids []int64) ([]int64, error)
func (r *Repository) SaveBatch(ctx context.Context, b Batch) error
```
`SaveBatch` in one tx: upsert projects (by instance + gid) → map gid→id; upsert pipelines (set project_id from the map) → map gid→id; upsert jobs (`runner_id=b.Runner.ID`, project and pipeline ids from the maps, NULL when absent), `ON DUPLICATE KEY UPDATE` of every mutable column; update the runner's attribute columns + `last_job_id` + `last_synced_at`; replace `runner_tags`. Insert in chunks of 500 rows.

- [ ] **Step 1: Failing integration tests:** `TestSaveBatch_InsertsAndLinks` (job.project_id and pipeline_id point to the new rows), `TestSaveBatch_Idempotent` (the same batch twice → the same row counts, status updated), `TestSaveBatch_ReplacesTags`, `TestOpenJobs_OnlyOpenStatuses_Limit`, `TestRunnersToSync_SkipsInactive`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(sync): batch persistence for runners, jobs, pipelines, projects`.

### Task 4: Sync service

**Files:**
- Create: `internal/services/syncer/service.go`, `failure.go`, `service_integration_test.go`

**Interfaces:**
```go
type FailureReporter interface {
	RunnerSyncFailed(ctx context.Context, runnerID uint64, reason string) error
	RunnerSyncSucceeded(ctx context.Context, runnerID uint64) error
}
type LogFailureReporter struct{ Logger *slog.Logger }   // implements FailureReporter (log only)
type ClientProvider interface{ ForUser(ctx context.Context, userID uint64) (*gl.Client, string, error) }
type RunSummary struct{ Runners, Succeeded, Failed, JobsUpserted, GapsLogged int }
type Service struct{…}
func NewService(repo *Repository, clients ClientProvider, fr FailureReporter, cfg config.Sync, now func() time.Time, log *slog.Logger) *Service
func (s *Service) SyncAll(ctx context.Context) (RunSummary, error)            // groups by SyncUserID; one ForUser per user; errgroup with SetLimit(cfg.Concurrency); per-runner ctx timeout cfg.RunnerTimeout
func (s *Service) SyncRunner(ctx context.Context, c *gl.Client, instanceURL string, r runner.Runner) (int, error) // returns jobs upserted
```
Failure reasons (exact strings, used by phase 08): `"no sync user"`, `"no gitlab credentials"`, `"gitlab unauthorized"` (`IsAuthError`), `"runner not found on gitlab"` (404), `"instance mismatch"` (the client instance ≠ `runner.InstanceURL`), `"gitlab error"` (anything else). Every successful runner calls `RunnerSyncSucceeded`.

`SyncRunner` steps: ADR-0014 steps 1–5, in order. Pipeline details are fetched only for pipeline ids that `UnknownPipelineIDs` reports, up to `MaxNewPipelineFetch`. The rest are stored from the fields embedded in the job.

- [ ] **Step 1: Failing integration tests** (testutil DB + `gitlabtest.Fake` + a factory with stored credentials for the users):
```go
TestSyncRunner_FirstSync_BackfillsWithinHorizon
TestSyncRunner_SecondRun_OnlyNewJobs        // fake request log: one page fetched
TestSync_RefreshesOpenJobs                  // job 5 stored "running"; fake GetJob returns "success" → updated
TestSync_PageCapSetsCursorAndLogsGap        // slog test handler captures the "sync gap" warn
TestSyncAll_NoSyncUser_ReportsFailure       // recording FailureReporter gets ("no sync user")
TestSyncAll_OneUserUnauthorized_OthersContinue
TestSyncRunner_InstanceMismatch
```
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(sync): per-runner GitLab sync with failure reporting`.

### Task 5: Synchronizer binary

**Files:**
- Rewrite: `cmd/synchronizer/main.go`
- Create: `cmd/synchronizer/wire.go` (`func build(cfg *config.Config) (*app, error)`, so wiring can be tested), `wire_test.go`

**Interfaces:**
- Produces: `type app struct{ Scheduler *scheduler.Scheduler; Sync *syncer.Service; FailureReporter syncer.FailureReporter }`. Phase 08 replaces `FailureReporter` with the DB implementation and adds tasks. `main` = `config.Load` → `build` → add `Task{Name:"sync", Interval: cfg.Sync.Interval, Run: func(ctx) error { s, err := app.Sync.SyncAll(ctx); log summary; return err }}` → `Start(signal.NotifyContext(SIGINT, SIGTERM))`. Remove the old `-cpuprofile` flag and `models/queue`.

- [ ] **Step 1:** Write `TestBuild_RegistersSyncTask` (unit test with a config from `config.LoadFrom`, DB opening behind an interface or skipped through a `buildWith(deps)` seam).
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** `go build ./... && go test ./... && go test -tags "integration testauth" ./...` → PASS.
- [ ] **Step 5:** Commit `feat(synchronizer): scheduler-driven sync binary with graceful shutdown`. In `../todo.md`, tick the "Add unit tests for JobsModel query and sync methods" item.
