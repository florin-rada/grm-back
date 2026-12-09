# 0008. Authorization: team roles and system admin

- Status: Proposed
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

Today a user's data is filtered with `WHERE internal_user_id = ?` in every repository. With team-owned runners (ADR-0007), access depends on team membership and role, and this has to be applied the same way across about 50 endpoints.

## Decision Outcome

Roles, ordered `member < admin < owner`:

| Action | member | admin | owner | system admin |
|---|---|---|---|---|
| Read team, members, runners, jobs, pipelines, reports, insights | ✔ | ✔ | ✔ | — (no implicit read) |
| Update team name and description | | ✔ | ✔ | |
| Add or remove members with role `member`/`admin` | | ✔ | ✔ | |
| Change a member's role to or from `owner`, transfer ownership | | | ✔ | |
| Delete team | | | ✔ | |
| Assign or unassign runners, set the sync user, register a runner into the team | | ✔ | ✔ | |
| Create, update or delete the team's cost models (`per_team`, `per_runner`, `per_tag` scoped to the team) | | ✔ | ✔ | |
| Resolve an insight on a team runner | | ✔ | ✔ | |
| Create, update or delete `global` cost models | | | | ✔ |

- A team always has exactly one owner. Removing or demoting the last owner returns `ErrConflict`. A member can always remove themselves, except the owner.
- `users.is_admin` marks a system admin. It's set with `cmd/migrate admin grant <email>` (a subcommand of the migrate binary), never through the API.
- **Enforcement** is in the service layer through `access.Service` (`internal/services/access`):
  - `Role(ctx, userID, teamID uint64) (team.Role, error)`: returns `apperr.ErrNotFound` when the user isn't a member, so a team's existence isn't revealed.
  - `Require(ctx, userID, teamID uint64, min team.Role) error`: returns `ErrNotFound` if the user isn't a member, `ErrForbidden` if their role is too low.
  - `VisibleRunnerIDs(ctx, userID uint64) ([]uint64, error)`: the distinct runner ids in any team the user belongs to.
  - `RequireRunner(ctx, userID, runnerID uint64, min team.Role) error`: OK if the user has at least `min` in **any** team the runner is assigned to.
- Repositories that return runner-derived data take a `runnerIDs []uint64` scope parameter. They never decide access on their own.
- Gin middleware only authenticates. "Team-scoped auth middleware" (todo) is implemented as a route-group middleware `RequireTeamRole(min)` that reads `:id` (the team id), calls `access.Require`, and aborts with the mapped error. It's used on `/teams/:id/*`. Runner-scoped routes check in the service.

### Consequences

- Good: one place defines the policy, and it's unit-tested as a table.
- Bad: every report query carries an `IN (runner ids)` list. That's acceptable at the expected scale (hundreds of runners per user). If it becomes too slow, replace it with a join subquery.
