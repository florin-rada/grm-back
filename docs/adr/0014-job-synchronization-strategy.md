# 0014. Job synchronization strategy

- Status: Proposed
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

The current synchronizer fetches the newest 20 jobs of each runner every minute. A second path, `SyncJobsBetweenDates`, uses a binary search over GitLab result pages and a `synchronized` table with one row per runner-day; its date-matching loop is buggy (`||` where `&&` is meant, and an inverted loop condition). Jobs that are still running when they're first seen are never updated. Users are listed from Keycloak.

## Decision Drivers

- Find every job, not just the latest 20.
- Update jobs that weren't finished when they were first seen.
- Keep GitLab API calls bounded.

## Considered Options

1. Keep the date-range binary search and the `synchronized` table, and fix its bugs.
2. **A per-runner cursor (highest GitLab job id seen) plus a bounded refresh of jobs that aren't finished.**
3. GitLab webhooks.

## Decision Outcome

Chosen option: **2**. Webhooks need project-level configuration that the user may not control, so they can be added later on top of this.

- `runners.last_job_id BIGINT NULL` (GitLab job id) and `runners.last_synced_at DATETIME NULL`.
- Each sync run for a runner:
  1. Refresh the runner's attributes and tags from `GET /runners/:id`.
  2. Page through `GET /runners/:id/jobs?order_by=id&sort=desc&per_page=100`. Stop at the first job with `id <= last_job_id`, or at the first job created before `now - Sync.BackfillDays` (default 30), or after `Sync.MaxPagesPerRun` pages (default 50, so 5 000 jobs). When the walk ends, set `last_job_id` to the highest id seen. If the page cap ended the walk, the older unseen jobs are **skipped**: GitLab's runner-jobs endpoint has no keyset pagination, so there's no cheap way to resume below a given id. The skip is logged at warn level with the runner id and the id range, and counted in the run summary. At a 60 s interval this only happens above 5 000 jobs a minute per runner, or on the first sync of a very busy runner.
  3. Refresh jobs stored with a status in {created, pending, running, waiting_for_resource, preparing, scheduled} (at most `Sync.MaxOpenJobRefresh`, default 100, oldest first) with `GET /projects/:pid/jobs/:id`.
  4. Upsert projects and pipelines that are referenced but not stored yet (pipelines come from `job.Pipeline`, projects from `job.Project`).
  5. Write jobs, projects and pipelines in one transaction, using `ON DUPLICATE KEY UPDATE`.
- The `synchronized` table and the date-range code are removed.
- The users to sync are the distinct `runners.sync_user_id` values of runners with `sync_active = true`.

### Consequences

- Good: a complete history from the backfill window onwards in normal operation, and jobs that were running get updated.
- Bad: history can have gaps for runners with extreme job rates, or on the first sync of a runner with more than 5 000 jobs in the backfill window. The gaps are logged, and `MaxPagesPerRun` can be raised.
