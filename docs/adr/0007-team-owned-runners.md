# 0007. Team-owned runners, personal teams, exclusive or shared assignment

- Status: Proposed
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

`runners` is keyed by `(internal_user_id, gitlab runner id)`, and jobs are copied for every user. The roadmap adds teams that runners are assigned to, team-scoped access, and an `is_shared` flag. The decision is that **runners are owned by teams**.

## Decision Outcome

- `runners`: `id BIGINT UNSIGNED PK AUTO_INCREMENT`, `instance_url`, `gitlab_runner_id BIGINT`, `UNIQUE(instance_url, gitlab_runner_id)`, GitLab attributes (description, active, paused, online, status, runner_type, run_untagged, gitlab_is_shared, platform, locked, maximum_timeout, contacted_at, max_concurrent), `sync_active BOOL`, `sync_user_id BIGINT UNSIGNED NULL FK users`, `registered_by BIGINT UNSIGNED FK users`, timestamps. GitLab's own "shared runner" flag is renamed to `gitlab_is_shared` so it can't be confused with team sharing.
- `runner_tags(runner_id FK, tag VARCHAR(255), PK(runner_id, tag))`. This replaces the comma-separated `tag_list` and makes tag analytics possible.
- `teams(id, name, description, owner_id FK users, is_personal BOOL, created_at, updated_at)`. A name is unique per owner, not globally.
- `team_members(team_id FK, user_id FK, role ENUM('owner','admin','member'), created_at, PK(team_id,user_id))`.
- `team_runners(team_id FK, runner_id FK, is_shared BOOL, assigned_by FK users, assigned_at, PK(team_id, runner_id))`.
- **Exclusivity rule**, enforced in `TeamsService.AssignRunner` inside a transaction with `SELECT … FOR UPDATE` on the runner row: if the runner has any assignment with `is_shared=false`, no other team may be assigned. A new assignment with `is_shared=false` is refused if the runner is already assigned to another team. Errors: `apperr.ErrConflict`.
- **Personal team**: created together with the user (ADR-0005), named `"<username> (personal)"`, with `is_personal=true` and the user as owner. It can't have other members and can't be deleted or renamed through the API. Registering a runner (`POST /api/v1/runners`) puts it in a team: the caller's personal team unless `team_id` is given.
- **Every runner has at least one team.** Unassigning a runner from its last team deletes the runner, together with its jobs and tags (`ON DELETE CASCADE`).
- **Jobs are stored once per runner**: `jobs(id PK, runner_id FK, gitlab_job_id BIGINT, UNIQUE(runner_id, gitlab_job_id), project_id FK projects NULL, pipeline_id FK pipelines NULL, …)`. Projects and pipelines are unique on `(instance_url, gitlab_*_id)`.
- **Sync user**: `runners.sync_user_id` defaults to `registered_by`. A team admin may change it to any member of a team the runner is assigned to. The synchronizer uses that user's credentials (ADR-0006). If none are available, it records a `sync_failure` insight (ADR-0011).
- **Offer cap**: the number of runners assigned to a team may not exceed the team owner's offer `MaxRunners` (default offer if they have none). This is checked in `AssignRunner` and `RegisterRunner`. The synchronizer doesn't enforce a cap.

### Consequences

- Good: no duplicated jobs, and team scoping becomes one join (`team_runners` ⨝ `team_members`).
- Bad: deleting a runner from a team can lose history if it was the last team. The API is explicit about this: `DELETE` returns `{"runner_deleted": true}`.
