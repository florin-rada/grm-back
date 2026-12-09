# Phase 07: Cost Intelligence — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Read `docs/plans/00-index.md` first.

**Goal:** Cost models (CRUD), per-runner rate resolution, and the cost report endpoints: breakdown, trends, top jobs, top runners and anomalies.

**Architecture:** ADR-0010 (unit, precedence, query-time computation, currencies, anomalies), ADR-0008 (who may manage models). It builds on the phase 06 engine: `reports.Scoper`, `Repository.Aggregate`, `LoadRunnerMeta`.

**Tech Stack:** `github.com/shopspring/decimal`, GORM, MySQL 8.

**Spec:** `../todo.md` § Cost Intelligence, ADR-0010.

## Global Constraints
- Migration `public/000002_cost_models` (reserved). Raise `ExpectedPublicVersion` to 2.
- Config: `Cost Cost `envPrefix:"COST_"`` with `AnomalyThresholdPct float64` (`ANOMALY_THRESHOLD_PCT`, 50), `AnomalyMinBaseline string` (`ANOMALY_MIN_BASELINE`, "1.00", parsed as a decimal in `Validate`), `AnomalyBaselineDays int` (`ANOMALY_BASELINE_DAYS`, 7).
- Money in JSON: `{"currency":"USD","amount":"12.35"}`, where `amount` is a string with 2 decimals, rounded half-up. Rates in JSON are decimal strings (up to 6 decimals).
- `currency` is validated as `^[A-Z]{3}$` (no ISO list lookup).
- All money arithmetic uses `decimal.Decimal`. `float64` is never used for money. Durations come from SQL as `float64` seconds and are converted with `decimal.NewFromFloat` once per aggregate row.
- Routes (authed, `/api/v1`):

| Route | Access | Notes |
|---|---|---|
| `POST /cost_models` | global: `is_admin`; otherwise team admin | body `{type, team_id?, runner_id?, tag?, rate, currency}` |
| `GET /cost_models` | — | models of the caller's teams + all global; filter `team_id`, `type`; paginated |
| `PUT /cost_models/:id` | same as create, on the stored row | body `{rate, currency}`; the shape (type, team, runner, tag) is immutable |
| `DELETE /cost_models/:id` | same | 204 |
| `GET /reports/cost` | filter scope | `group_by=runner\|team\|project\|tag\|none` (default runner) |
| `GET /reports/cost/trends` | filter scope | `bucket` (default day) |
| `GET /reports/cost/top_jobs` | filter scope | `limit` 1..100 (default 10), per currency |
| `GET /reports/cost/top_runners` | filter scope | `limit` as above, per currency |
| `GET /reports/cost/anomalies` | filter scope | daily, per currency |

## Review Focus
1. **Several teams on one shared runner, each with its own `per_team` model**: the highest rate wins and a tie goes to the lowest id. `per_runner` from any of the runner's teams beats every `per_tag`. Test table: `TestResolve`.
2. **A runner with no applicable model**: its jobs appear as `unpriced_jobs`, not as zero cost, and totals don't silently include them. Test: `TestCostReport_UnpricedJobs`.
3. **Mixed currencies within one scope**: totals and groups list one money entry per currency, never a sum across currencies. Test: `TestCostReport_MixedCurrencies`.
4. **A `per_runner` model whose runner is later unassigned from that team**: the model no longer applies (only the runner's *current* teams count). Test: `TestResolve_IgnoresModelsOfOtherTeams`.
5. **An anomaly baseline that includes days before `from`**: the baseline must be fetched from `from - 7d`, and days with no jobs count as 0 in the mean. Test: `TestAnomalies_BaselineIncludesZeroDaysAndPreFromWindow`.

---

### Task 1: Migration, model and resolver

**Files:**
- Create: `migrations/public/000002_cost_models.up.sql` / `.down.sql`
- Create: `internal/models/costmodel/costmodel.go`, `internal/services/cost/resolve.go`, `resolve_test.go`
- Modify: `internal/database/version.go` (`ExpectedPublicVersion = 2`), `internal/config/config.go` (`Cost`), `internal/testutil/fixtures.go` (add `CostModel(t, db, mut...)`)

**Migration (exact):**
```sql
CREATE TABLE cost_models (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  type ENUM('per_runner','per_tag','per_team','global') NOT NULL,
  team_id BIGINT UNSIGNED NULL, runner_id BIGINT UNSIGNED NULL, tag VARCHAR(255) NULL,
  rate DECIMAL(18,6) NOT NULL, currency CHAR(3) NOT NULL,
  created_by BIGINT UNSIGNED NOT NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  scope_key VARCHAR(400) AS (CONCAT_WS(':', type, IFNULL(team_id,''), IFNULL(runner_id,''), IFNULL(tag,''))) STORED,
  UNIQUE KEY uq_cost_models_scope (scope_key), KEY ix_cost_models_team (team_id), KEY ix_cost_models_runner (runner_id),
  CONSTRAINT ck_cost_models_rate CHECK (rate >= 0),
  CONSTRAINT fk_cm_team FOREIGN KEY (team_id) REFERENCES teams(id) ON DELETE CASCADE,
  CONSTRAINT fk_cm_runner FOREIGN KEY (runner_id) REFERENCES runners(id) ON DELETE CASCADE,
  CONSTRAINT fk_cm_created_by FOREIGN KEY (created_by) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
```
(MySQL forbids `CHECK` constraints on columns that have referential actions, so the shape rules are enforced in Go: see `Validate` below.)

**Interfaces:**
```go
// models/costmodel
type Type string; const (TypePerRunner Type = "per_runner"; TypePerTag Type = "per_tag"; TypePerTeam Type = "per_team"; TypeGlobal Type = "global")
type CostModel struct{ ID uint64; Type Type; TeamID, RunnerID *uint64; Tag *string; Rate decimal.Decimal; Currency string; CreatedBy uint64; CreatedAt, UpdatedAt time.Time }
func (m CostModel) Validate() error // shape: global → no team/runner/tag; per_team → team only; per_runner → team+runner; per_tag → team+tag (tag non-empty, ≤255); rate ≥ 0; currency ^[A-Z]{3}$
// services/cost
func Resolve(meta reports.RunnerMeta, models []costmodel.CostModel) (costmodel.CostModel, bool)
```
`Resolve` algorithm: candidates = models where (`global`) or (`TeamID ∈ meta.TeamIDs` and (`per_team`, or `per_runner` with `RunnerID == meta.Runner.ID`, or `per_tag` with `*Tag ∈ meta.Tags`)). Pick the most specific level present (runner > tag > team > global). Within that level, take the max `Rate`; on a tie, the min `ID`.

- [ ] **Step 1: Failing tests:** `TestCostModel_Validate` (a table of the 4 types × valid/invalid shapes; rate -1; currency "usd"); `TestResolve` (a table: only global; team beats global; tag beats team; runner beats tag; two tags matching → higher rate; equal rates → lower id; model from a team not in `TeamIDs` ignored; no candidates → false); `TestResolve_IgnoresModelsOfOtherTeams`.
- [ ] **Step 2:** Integration: `TestCostModelsMigration_UniqueScope` (two identical per_tag rows → duplicate key; two globals with different currencies → still a duplicate, since `scope_key` = `global:::`, so only one global model is allowed in total. **Intended**: one global rate. Document this in the endpoint error message).
- [ ] **Step 3:** Run → FAIL. **Step 4:** Implement. **Step 5:** Run → PASS.
- [ ] **Step 6:** Commit `feat(cost): cost_models schema, model validation and resolver`.

### Task 2: Cost model CRUD

**Files:**
- Create: `internal/services/cost/models_repository.go`, `models_service.go`, `models_integration_test.go`; `internal/controllers/cost/models.go`, `models_http_integration_test.go`

**Interfaces:**
```go
type CreateInput struct{ Type costmodel.Type; TeamID, RunnerID *uint64; Tag *string; Rate decimal.Decimal; Currency string }
func (s *ModelsService) Create(ctx context.Context, actorID uint64, in CreateInput) (costmodel.CostModel, error)  // Validate; authorize; per_runner: runner must be assigned to TeamID (else Validation); duplicate → ErrConflict
func (s *ModelsService) List(ctx context.Context, actorID uint64, teamID *uint64, typ *costmodel.Type, p httpapi.Page) ([]costmodel.CostModel, int64, error)
func (s *ModelsService) Update(ctx context.Context, actorID, id uint64, rate decimal.Decimal, currency string) (costmodel.CostModel, error)
func (s *ModelsService) Delete(ctx context.Context, actorID, id uint64) error
func (r *ModelsRepository) ForRunners(ctx context.Context, teamIDs []uint64) ([]costmodel.CostModel, error) // models of these teams + global (used by the calculator)
```
Authorization: global → `access.IsAdmin` (else `ErrForbidden`). Otherwise `access.Require(actor, TeamID, admin)`. Reading a model of a team the actor isn't in → `ErrNotFound`.

- [ ] **Step 1: Failing integration tests:** `TestCreateGlobal_NonAdmin403`, `TestCreateGlobal_Admin201`, `TestCreatePerTeam_Member403_Admin201`, `TestCreatePerRunner_RunnerNotInTeam422`, `TestCreateDuplicate409`, `TestList_OwnTeamsAndGlobalOnly`, `TestUpdate_ShapeImmutable` (body with `type` is ignored or rejected → 422), `TestDelete_Foreign404`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(cost): cost model CRUD with team/admin authorization`.

### Task 3: Calculator, breakdown and trends

**Files:**
- Create: `internal/services/cost/calculator.go`, `money.go`, `calculator_integration_test.go`, `money_test.go`; `internal/controllers/cost/reports.go`

**Interfaces:**
```go
type Money struct{ Currency string; Amount decimal.Decimal }   // MarshalJSON → {"currency","amount":"0.00"}
type Moneys []Money                                             // sorted by currency; Add(currency, amount) merges
type RunnerRate struct{ Model costmodel.CostModel; Priced bool }
type CostGroup struct{ Key string `json:"key"`; ID uint64 `json:"id,omitempty"`; Label string `json:"label"`; Costs Moneys `json:"costs"`; JobCount int64 `json:"job_count"`; DurationSeconds float64 `json:"duration_seconds"`; UnpricedJobs int64 `json:"unpriced_jobs"` }
type CostReport struct{ Totals Moneys `json:"totals"`; UnpricedJobs int64 `json:"unpriced_jobs"`; Groups []CostGroup `json:"groups"` }
type TrendPoint struct{ BucketStart time.Time `json:"bucket_start"`; Costs Moneys `json:"costs"` }   // every currency seen in the range appears in every point (zero-filled)
type Calculator struct{ scoper *reports.Scoper; repo *reports.Repository; models *ModelsRepository }
func (c *Calculator) Rates(ctx context.Context, runnerIDs []uint64) (map[uint64]RunnerRate, map[uint64]reports.RunnerMeta, error)
func (c *Calculator) Breakdown(ctx context.Context, actorID uint64, f report.Filter, groupBy string) (CostReport, error)
func (c *Calculator) Trends(ctx context.Context, actorID uint64, f report.Filter) ([]TrendPoint, error)
func CostOf(durationSeconds float64, rate decimal.Decimal) decimal.Decimal   // seconds/60 × rate
```
Group semantics: `runner` → one group per runner; `team` → a runner's cost is added to each of its teams **that the actor belongs to**; `project` → `GroupProject` aggregate; `tag` → added to each tag (with `"(untagged)"`); `none` → no groups. Groups are sorted by the largest amount in their first currency, descending.

- [ ] **Step 1: Failing tests:** `TestCostOf` (90 s at 0.5/min = 0.75), `TestMoneyJSON_Rounding` (1.005 → "1.01"); integration: `TestCostReport_ByRunner`, `TestCostReport_ByTeam_SharedRunnerCountsForEach`, `TestCostReport_UnpricedJobs`, `TestCostReport_MixedCurrencies`, `TestCostTrends_DenseAndZeroFilledCurrencies`, `TestCostReport_ForeignTeamFilter404`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(cost): cost breakdown and trends`.

### Task 4: Top jobs and top runners

**Files:**
- Modify: `internal/services/reports/repository.go`: add `TopJobsWeighted`
- Modify: `internal/services/cost/calculator.go`, `internal/controllers/cost/reports.go`; tests in `calculator_integration_test.go`

**Interfaces:**
```go
// reports.Repository: ORDER BY duration * CASE runner_id WHEN ? THEN ? … END DESC LIMIT ?  (rates passed as string params; runners grouped by currency by the caller)
func (r *Repository) TopJobsWeighted(ctx context.Context, rates map[uint64]decimal.Decimal, f report.Filter, limit int) ([]job.Job, error)
type JobCost struct{ Job job.Job `json:"job"`; Cost Money `json:"cost"` }
type RunnerCost struct{ RunnerID uint64 `json:"runner_id"`; Description string `json:"description"`; Cost Money `json:"cost"`; JobCount int64 `json:"job_count"` }
func (c *Calculator) TopJobs(ctx context.Context, actorID uint64, f report.Filter, limit int) (map[string][]JobCost, error)     // keyed by currency
func (c *Calculator) TopRunners(ctx context.Context, actorID uint64, f report.Filter, limit int) (map[string][]RunnerCost, error)
```
- [ ] **Step 1: Failing integration tests:** `TestTopJobs_RankedByCostNotDuration` (a 10-min job at rate 0.1 ranks below a 2-min job at rate 1.0), `TestTopJobs_PerCurrency`, `TestTopRunners_LimitBounds` (limit 0 → 422, 101 → 422), `TestTopJobs_UnpricedExcluded`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(cost): top jobs and top runners by cost`.

### Task 5: Anomalies

**Files:**
- Create: `internal/services/cost/anomaly.go`, `anomaly_test.go`; extend the controller and the integration tests.

**Interfaces:**
```go
type DailyCost struct{ Day time.Time; Amount decimal.Decimal }
type Anomaly struct{ Day time.Time `json:"day"`; Currency string `json:"currency"`; Cost Money `json:"cost"`; BaselineMean Money `json:"baseline_mean"`; PctAbove float64 `json:"pct_above"` }
func DetectAnomalies(series []DailyCost, currency string, from time.Time, baselineDays int, thresholdPct float64, minBaseline decimal.Decimal) []Anomaly   // pure; series must be dense and start at from - baselineDays
func (c *Calculator) Anomalies(ctx context.Context, actorID uint64, f report.Filter) ([]Anomaly, error)   // fetch the day series from f.From - BaselineDays to f.To, per currency, dense with zeros
```
- [ ] **Step 1: Failing tests:** `TestDetectAnomalies` (baseline 7×10.00 then 16.00 → anomaly at +60 %; 14.00 → none at 40 %; baseline mean 0.50 < min 1.00 → none), `TestAnomalies_BaselineIncludesZeroDaysAndPreFromWindow` (integration).
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** `go test -tags "integration testauth" ./...` → PASS.
- [ ] **Step 5:** Commit `feat(cost): daily cost anomaly detection`. Tick the Cost Intelligence items and "unit tests for cost calculation" in `../todo.md`.
