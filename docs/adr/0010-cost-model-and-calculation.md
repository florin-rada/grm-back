# 0010. Cost models and cost calculation

- Status: Proposed
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

The roadmap asks for cost models of type `per_runner | per_tag | per_team | global` (value and currency), the cost of each job, breakdowns, trends, top lists and anomaly detection. A runner can carry several tags and belong to several teams, so more than one model can apply to a job.

## Decision Outcome

- **Unit**: `rate` is a price per minute of job run time. `cost = duration_seconds / 60 × rate`, using `jobs.duration`. Queue time is ignored. Jobs without a duration (still running, or never started) cost 0.
- **Table** `cost_models`: `id`, `type ENUM('per_runner','per_tag','per_team','global')`, `team_id NULL FK` (required unless global), `runner_id NULL FK` (only per_runner), `tag VARCHAR NULL` (only per_tag), `rate DECIMAL(18,6) NOT NULL CHECK (rate >= 0)`, `currency CHAR(3)` (ISO 4217, upper case), `created_by`, timestamps. Uniqueness is enforced per shape: `UNIQUE(type, team_id, runner_id, tag)` through a `scope_key` column computed by the application (historically because MySQL 8 could not combine a stored generated column with ON DELETE CASCADE foreign keys; ADR-0015 keeps it in Go). For `per_runner`, the runner must be assigned to `team_id`.
- **Precedence** (most specific wins): `per_runner` > `per_tag` > `per_team` > `global`.
  - Only models from teams the runner is currently assigned to are considered.
  - When there are several candidates at the same level (several matching tags, or several teams' per_team models), the **highest rate** wins and ties go to the **lowest id**.
  - No match means the job has no cost: it's counted under `currency = null` as `unpriced_jobs`, not as 0.
- **Computed at query time**: nothing is stored per job. The pure function `cost.Resolve(meta reports.RunnerMeta, models []costmodel.CostModel) (costmodel.CostModel, bool)` picks the model for each runner. A job's model is its runner's model, since tags and teams belong to the runner. Reports work in two steps:
  1. In Go, resolve `runner_id → (rate, currency)` for the runners in scope (a small set).
  2. One SQL aggregation over `jobs`, filtered and grouped by `runner_id` (plus a time bucket or project as needed) and returning `SUM(duration)` and `COUNT(*)`. Go multiplies by the rate and folds the result into currency groups.

  This keeps the precedence rules in Go, where they're easy to test, and keeps the SQL to sums. Changing a rate re-prices history, which is accepted.
- **Mixed currencies**: every money aggregate is a list of `{currency, amount}` per group. There is no conversion. `amount` is a decimal string with 2 decimal places, rounded half-up, at the API boundary only. Internally, `github.com/shopspring/decimal` is used.
- **Team filter on cost**: a job counts for team T if its runner is assigned to T. A shared runner's jobs count fully for every team it belongs to (there's no proration). This is documented in the endpoint description.
- **Anomalies** (`GET /reports/cost/anomalies`): daily cost series per (scope, currency). Day *d* is an anomaly when `cost(d) > mean(d-7…d-1) × (1 + Cost.AnomalyThresholdPct/100)` and `mean > Cost.AnomalyMinBaseline`. Defaults: 50 % and 1.00. Computed on request, not stored.

### Consequences

- Good: rate changes apply immediately, and the precedence logic is a pure function.
- Bad: no historical rates. If they're ever needed, add `valid_from/valid_to` to `cost_models` in a new ADR.
