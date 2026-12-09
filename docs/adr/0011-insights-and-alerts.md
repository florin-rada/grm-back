# 0011. Insights detection and alert evaluation

- Status: Proposed
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

The roadmap asks for runner health and optimisation insights (idle, zombie/offline, underutilised, high failure rate, cost spike) that are computed regularly and stored, plus user alert rules that send email when an insight matches.

## Decision Outcome

- **Where it runs**: the synchronizer gets a small scheduler (`internal/scheduler`) that runs named periodic tasks: `sync` (every `Sync.Interval`, default 60 s), `insights` (every `Insights.Interval`, default 15 min) and `alerts` (straight after each `insights` run). Each task runs at most once at a time; an overlapping tick is skipped and logged. Stopping gracefully (SIGINT/SIGTERM) cancels the context and waits up to 30 s.
- **Detectors** are pure functions over facts loaded once per run: `func(RunnerFacts, Thresholds, now time.Time) *Finding`. Defaults (config `Insights.*`):

  | type | condition | severity |
  |---|---|---|
  | `zombie` | `!online && now - contacted_at > ZombieAfter` (24h) | critical |
  | `idle` | `online && no job created in last IdleAfter` (24h) | warning |
  | `underutilized` | `online && jobs in last Window` (7d) `< UnderutilizedMinJobs` (5) | info |
  | `high_failure_rate` | jobs in Window `>= FailureMinJobs` (10) and failed/finished `> FailureRatePct` (25 %) | warning |
  | `cost_spike` | cost in last Window `>` previous Window × (1 + CostSpikePct/100) (50 %), and previous > 0 | warning |
  | `sync_failure` | set by the sync task when the sync user has no usable credential or GitLab returns 401/403 | critical |

  `idle` and `underutilized` are mutually exclusive: when `idle` fires, `underutilized` is skipped. `zombie` overrides both.
- **Table** `insights`: `id`, `runner_id FK`, `type`, `severity ENUM('info','warning','critical')`, `description`, `details JSON`, `detected_at`, `last_seen_at`, `resolved_at NULL`, `resolved_by NULL`, `resolution ENUM('auto','manual') NULL`. There's at most one *open* insight per (runner, type): the generated column `open_key = IF(resolved_at IS NULL, 1, NULL)` with `UNIQUE(runner_id, type, open_key)`.
- **Lifecycle** for each run: if a finding exists and no open insight does, insert one. If both exist, update `last_seen_at` and `details`. If an insight is open but nothing was found, auto-resolve it (`resolution='auto'`). A manually resolved insight whose condition still holds is re-opened as a **new** row only after `Insights.ManualResolveSnooze` (default 24h).
- **Alert rules** (`alert_rules`): `id`, `user_id FK`, `team_id NULL FK` (NULL = all of the user's teams), `type ENUM('cost_spike','runner_health','runner_inactivity','high_failure_rate')`, `threshold DECIMAL NULL`, `channel ENUM('email')`, `enabled`, timestamps. Mapping from rule type to insight types: `runner_health` → {zombie, sync_failure}; `runner_inactivity` → {idle, underutilized}; `high_failure_rate` → {high_failure_rate}; `cost_spike` → {cost_spike}. When `threshold` is set, the alert fires only if the insight's `details.value >= threshold`. This applies to cost_spike (%), high_failure_rate (%), idle (hours) and zombie (hours). underutilized and sync_failure always match. A rule fires once for every matching insight that is currently open, including insights that were already open when the rule was created.
- **Delivery**: `alert_deliveries(alert_rule_id, insight_id, sent_at, PK(rule, insight))` guarantees at most one email per (rule, insight). A re-opened insight is a new row, so it alerts again. Emails are batched per user per run (one digest email listing every new match).

### Consequences

- Good: detectors are pure and table-testable, and alerts are idempotent.
- Bad: detection lags by up to `Insights.Interval`.
