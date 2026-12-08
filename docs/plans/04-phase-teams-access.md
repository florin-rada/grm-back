# Phase 04: Teams, Access Control & Runners — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Read `docs/plans/00-index.md` first.

**Goal:** Team CRUD, membership with roles, registering runners into teams, exclusive or shared assignment with an offer cap, choosing the sync user, the global runner list, and a single access policy used by every later phase.

**Architecture:** ADR-0007 (ownership, exclusivity, personal team, offer cap), ADR-0008 (roles, `access.Service`, `RequireTeamRole`), ADR-0009 (API).

**Tech Stack:** Gin, GORM (transactions, `clause.Locking{Strength:"UPDATE"}`), GitLab client through `gitlabx.ClientFactory`.

**Spec:** `../todo.md` § Team Management, `docs/plans/00-index.md`, ADR-0007, ADR-0008.

## Global Constraints
- Return `ErrNotFound`, never `ErrForbidden`, when the caller isn't a member at all, so the existence of teams and runners isn't revealed.
- Every mutation that checks and then writes (assign, role change, remove member, delete team) runs in one transaction and locks the rows it checks.
- Every route in this phase is on the `authed` group.
- Route list (all under `/api/v1`):

| Method & path | Min role | Notes |
|---|---|---|
| `POST /teams` | (authenticated) | creator becomes owner |
| `GET /teams` | — | teams the caller belongs to, paginated, each `{team, role, member_count, runner_count}` |
| `GET /teams/:id` | member | `{team, role}` |
| `PUT /teams/:id` | admin | personal team → 409 |
| `DELETE /teams/:id` | owner | personal → 409; runners left without a team are deleted |
| `GET /teams/:id/members` | member | paginated, `{user_id, email, username, full_name, role}` |
| `POST /teams/:id/members` | admin | `{email, role}`; role `owner` not allowed here; personal → 409; unknown email → 404 |
| `PUT /teams/:id/members/:user_id` | admin (owner for owner changes) | `{role}`; role `owner` = transfer ownership (old owner becomes admin) |
| `DELETE /teams/:id/members/:user_id` | admin, or self | cannot remove the owner; admin cannot remove another admin unless owner |
| `GET /teams/:id/runners` | member | paginated, `{runner, is_shared, assigned_at}` |
| `POST /teams/:id/runners/:runner_id` | admin on team **and** member on some team of the runner | body `{is_shared bool}` |
| `PUT /teams/:id/runners/:runner_id` | admin | body `{is_shared bool}` |
| `DELETE /teams/:id/runners/:runner_id` | admin | 200 `{data:{runner_deleted: bool}}` |
| `POST /runners` | admin on target team | body `{gitlab_runner_id int64, team_id? uint64, is_shared? bool}`; default team = personal |
| `GET /runners` | — | every visible runner, filters `team_id, tag, status, online`, paginated, each with `teams:[{id,name,is_shared}]` and `tags` |
| `GET /runners/from_gitlab` | — | runners the caller's GitLab credential can list, each with `registered_runner_id` (null if not registered) |
| `GET /runners/:id` | member (any team of the runner) | |
| `PUT /runners/:id` | admin (any team of the runner) | `{description, paused, tags, run_untagged, maximum_timeout, locked, sync_active}`; pushes to GitLab with the caller's credential, then saves locally |
| `PUT /runners/:id/sync_user` | admin | `{user_id}`; the target must be a member of one of the runner's teams and have GitLab credentials (`ForUser` succeeds), else 422 |

## Review Focus
1. **Two admins assign the same exclusive runner to two teams at the same moment**: exactly one succeeds. Test: `TestAssignRunner_ConcurrentExclusive` (two goroutines, real DB, expect one `ErrConflict`).
2. **Concurrent assignments that would exceed the offer cap**: the team row is locked, so the count can't go over. Test: `TestAssignRunner_CapUnderConcurrency`.
3. **Removing the last owner, or an owner removing themselves** → 409, and the team always keeps exactly one owner. Tests: `TestRemoveMember_Owner409`, `TestTransferOwnership_SingleOwnerInvariant`.
4. **A user outside the team probing `/teams/:id` or `/runners/:id`** gets 404, not 403. Tests in Task 1 and Task 5.
5. **Unassigning the last team deletes the runner and its jobs**, and the response says so; unassigning from one of two teams keeps it. Test: `TestUnassign_LastTeamDeletesRunner`.

---

### Task 1: Access policy and team-role middleware

**Files:**
- Create: `internal/services/access/repository.go`, `service.go`, `middleware.go`, `service_test.go`, `repository_integration_test.go`

**Interfaces:**
- Produces:
```go
type Repository struct{ db *gorm.DB }
func NewRepository(db *gorm.DB) *Repository
func (r *Repository) TeamRole(ctx context.Context, userID, teamID uint64) (team.Role, bool, error)         // found=false when not a member
func (r *Repository) BestRunnerRole(ctx context.Context, userID, runnerID uint64) (team.Role, bool, error) // max role over teams of the runner
func (r *Repository) VisibleRunnerIDs(ctx context.Context, userID uint64) ([]uint64, error)                 // DISTINCT, ascending
func (r *Repository) IsAdmin(ctx context.Context, userID uint64) (bool, error)

type Service struct{ repo policyStore }
func NewService(repo policyStore) *Service
func (s *Service) Role(ctx context.Context, userID, teamID uint64) (team.Role, error)                 // not member → ErrNotFound "team not found"
func (s *Service) Require(ctx context.Context, userID, teamID uint64, min team.Role) error             // not member → ErrNotFound; too low → ErrForbidden
func (s *Service) RequireRunner(ctx context.Context, userID, runnerID uint64, min team.Role) error     // same semantics, message "runner not found"
func (s *Service) VisibleRunnerIDs(ctx context.Context, userID uint64) ([]uint64, error)
func (s *Service) IsAdmin(ctx context.Context, userID uint64) (bool, error)
func RequireTeamRole(s *Service, min team.Role, param string) gin.HandlerFunc  // ParseID(c, param) → Require → Fail+abort on error; on success sets c.Set("team_role", role)
```

- [ ] **Step 1: Failing unit tests** (fake `policyStore`): a table over {not member, member, admin, owner} × {min member, admin, owner} → expected `nil` / `ErrNotFound` / `ErrForbidden`. A middleware test: not a member → 404 and the handler doesn't run.
- [ ] **Step 2: Failing integration tests:** `TestVisibleRunnerIDs_UnionAcrossTeams` (a runner in 2 of the user's teams is listed once; a runner in a foreign team is absent); `TestBestRunnerRole_MaxAcrossTeams`.
- [ ] **Step 3:** Run → FAIL. **Step 4:** Implement. **Step 5:** Run → PASS.
- [ ] **Step 6:** Commit `feat(access): team-role policy service and middleware`.

### Task 2: Team CRUD

**Files:**
- Create: `internal/services/teams/repository.go`, `service.go`, `service_test.go`, `repository_integration_test.go`
- Create: `internal/controllers/teams/teams.go`, `teams_integration_test.go`

**Interfaces:**
- Consumes: `access.Service`, `access.RequireTeamRole`.
- Produces:
```go
type TeamSummary struct{ Team team.Team; Role team.Role; MemberCount, RunnerCount int64 }
func (s *Service) Create(ctx context.Context, actorID uint64, name, description string) (team.Team, error)   // trims; name 1..100 runes, description ≤ 1000 → else Validation; duplicate (owner,name) → ErrConflict
func (s *Service) ListForUser(ctx context.Context, userID uint64, p httpapi.Page) ([]TeamSummary, int64, error)
func (s *Service) Get(ctx context.Context, actorID, teamID uint64) (TeamSummary, error)
func (s *Service) Update(ctx context.Context, actorID, teamID uint64, name, description string) (team.Team, error) // admin; personal → ErrConflict
func (s *Service) Delete(ctx context.Context, actorID, teamID uint64) error   // owner; personal → ErrConflict; tx: delete team, then DELETE runners with no team_runners rows
```
- The controller implements `RouteRegistrar` for the 5 team routes in the table.

- [ ] **Step 1: Failing tests:** unit tests for validation (empty name, a 101-rune name); integration tests `TestTeams_CreateListGetUpdateDelete` (HTTP, via `testutil.LoginAs`), `TestTeams_PersonalCannotBeRenamedOrDeleted` (409), `TestTeams_NonMemberGets404`, `TestTeams_MemberCannotUpdate403`, `TestTeams_DeleteRemovesOrphanRunnersOnly` (runner R1 only in T → deleted; R2 also in the personal team → kept).
- [ ] **Step 2:** The HTTP tests log in with `testutil.LoginAs` (from phase 03) and run with `-tags "integration testauth"`.
- [ ] **Step 3:** Run → FAIL. **Step 4:** Implement. **Step 5:** Run → PASS.
- [ ] **Step 6:** Commit `feat(teams): team CRUD with role checks`.

### Task 3: Team members

**Files:**
- Modify: `internal/services/teams/{repository,service}.go`, `internal/controllers/teams/teams.go`
- Create: `internal/services/teams/members_integration_test.go`

**Interfaces:**
```go
type MemberView struct{ UserID uint64; Email, Username, FullName string; Role team.Role }
func (s *Service) ListMembers(ctx context.Context, actorID, teamID uint64, p httpapi.Page) ([]MemberView, int64, error)
func (s *Service) AddMember(ctx context.Context, actorID, teamID uint64, email string, role team.Role) (MemberView, error) // admin; role ∈ {member, admin}; already member → ErrConflict
func (s *Service) ChangeRole(ctx context.Context, actorID, teamID, userID uint64, role team.Role) error                    // rules below
func (s *Service) RemoveMember(ctx context.Context, actorID, teamID, userID uint64) error
```
Rules (enforced in the service, inside a tx with the team row locked):
- The personal team rejects every member change → `ErrConflict`.
- `ChangeRole` to `owner` requires the actor to be owner. In one tx: target → owner, actor → admin, `teams.owner_id = target`.
- Changing the owner's own role to anything else → `ErrConflict` (ownership is transferred instead).
- An admin may change roles only between member and admin.
- `RemoveMember`: the owner can't be removed (`ErrConflict`). The actor may remove themselves. An admin may remove members; removing another admin requires owner.
- Removing a member who is a runner's `sync_user_id` for this team's runners, and who has no other team on that runner: set `sync_user_id = NULL` (the synchronizer then reports `sync_failure`).

- [ ] **Step 1: Failing integration tests:** `TestAddMember_ByEmail`, `TestAddMember_UnknownEmail404`, `TestAddMember_PersonalTeam409`, `TestAddMember_MemberActor403`, `TestChangeRole_AdminCannotPromoteToOwner403`, `TestTransferOwnership_SingleOwnerInvariant` (exactly one owner row afterwards, and `teams.owner_id` updated), `TestRemoveMember_Owner409`, `TestRemoveMember_SelfAllowed`, `TestRemoveMember_ClearsSyncUser`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(teams): membership management and ownership transfer`.

### Task 4: Runners: register, list, get, update, sync user, list from GitLab

**Files:**
- Create: `internal/gitlabx/mapper.go` (+ `mapper_test.go`): `func RunnerFromDetails(instanceURL string, rd *gl.RunnerDetails) runner.Runner` (nil `ContactedAt` stays nil; tags are copied)
- Create: `internal/services/runners/repository.go`, `service.go`, `service_test.go`, `repository_integration_test.go`
- Create: `internal/controllers/runners/runners.go`, `runners_integration_test.go`

**Interfaces:**
```go
type RunnerView struct{ runner.Runner; Teams []TeamRef `json:"teams"` }; type TeamRef struct{ ID uint64; Name string; IsShared bool }
type ListFilter struct{ TeamID uint64; Tag, Status string; Online *bool }
// Repository
func (r *Repository) Get(ctx context.Context, id uint64) (runner.Runner, error)                                  // loads Tags
func (r *Repository) List(ctx context.Context, ids []uint64, f ListFilter, p httpapi.Page) ([]RunnerView, int64, error)
func (r *Repository) FindByGitlabID(ctx context.Context, instanceURL string, gid int64) (runner.Runner, error)
func (r *Repository) UpsertFromGitlab(ctx context.Context, tx *gorm.DB, r runner.Runner) (runner.Runner, error) // on conflict(instance_url,gitlab_runner_id) update GitLab attributes only; replaces runner_tags
func (r *Repository) UpdateLocal(ctx context.Context, r runner.Runner) error
func (r *Repository) SetSyncUser(ctx context.Context, runnerID uint64, userID *uint64) error
func (r *Repository) RegisteredIDs(ctx context.Context, instanceURL string, gids []int64) (map[int64]uint64, error)
// Service
func (s *Service) Register(ctx context.Context, actorID uint64, gitlabRunnerID int64, teamID *uint64, shared bool) (RunnerView, error)
func (s *Service) List(ctx context.Context, actorID uint64, f ListFilter, p httpapi.Page) ([]RunnerView, int64, error)
func (s *Service) Get(ctx context.Context, actorID, runnerID uint64) (RunnerView, error)
func (s *Service) Update(ctx context.Context, actorID, runnerID uint64, in UpdateInput) (RunnerView, error)
func (s *Service) SetSyncUser(ctx context.Context, actorID, runnerID, userID uint64) error
func (s *Service) ListFromGitlab(ctx context.Context, actorID uint64) ([]GitlabRunnerView, error) // pages until X-Next-Page is empty; GitlabRunnerView{gl.Runner fields…, RegisteredRunnerID *uint64}
type UpdateInput struct{ Description *string; Paused *bool; Tags *[]string; RunUntagged *bool; MaximumTimeout *int64; Locked *bool; SyncActive *bool }
```
- `Register` flow: resolve the team (personal if nil) and `Require(admin)`. Then `factory.ForUser(actor)` (error → passed through, e.g. 412). Get the runner details (GitLab 404 → `ErrNotFound`; 401/403 → `apperr.Wrap(ErrForbidden, "GitLab denied access to runner", err)`). In one tx: `UpsertFromGitlab` (new rows set `registered_by=actor`, `sync_user_id=actor`), then `teams.AssignRunner` (Task 5) in the same tx.
- `Update` pushes to GitLab first through the actor's client (`UpdateRunnerDetails`). `SyncActive` is local only.

- [ ] **Step 1: Failing tests:** `TestRunnerFromDetails_NilContactedAt`; integration (with `gitlabtest.Fake`): `TestRegisterRunner_IntoPersonalTeam`, `TestRegisterRunner_SecondTeamSameRunner_UsesAssignmentRules`, `TestRegisterRunner_GitlabDenied403`, `TestRegisterRunner_NoCredentials412`, `TestListRunners_OnlyVisible_FilterByTagAndTeam`, `TestGetRunner_Foreign404`, `TestUpdateRunner_PushesToGitlabThenLocal` (fake records `PUT /runners/:id`; local tags replaced), `TestUpdateRunner_MemberForbidden403`, `TestSetSyncUser_TargetWithoutCredentials422`, `TestListFromGitlab_MarksRegistered`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement (Task 5's `AssignRunner` may be stubbed first, then completed). **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(runners): team-scoped runner registration, listing and updates`.

### Task 5: Team runner assignment (exclusive/shared, offer cap)

**Files:**
- Modify: `internal/services/teams/{repository,service}.go`, `internal/controllers/teams/teams.go`
- Create: `internal/services/teams/assign_integration_test.go`

**Interfaces:**
```go
type OfferLookup interface{ ForUser(ctx context.Context, userID uint64) (offer.Offer, error) }  // offers.Repository from phase 02
func (s *Service) AssignRunner(ctx context.Context, tx *gorm.DB, actorID, teamID, runnerID uint64, shared bool) error // tx may be nil → own tx
func (s *Service) SetRunnerSharing(ctx context.Context, actorID, teamID, runnerID uint64, shared bool) error
func (s *Service) UnassignRunner(ctx context.Context, actorID, teamID, runnerID uint64) (runnerDeleted bool, err error)
func (s *Service) ListTeamRunners(ctx context.Context, actorID, teamID uint64, p httpapi.Page) ([]TeamRunnerView, int64, error)
```
`AssignRunner` algorithm (inside the tx):
1. `Require(actor, team, admin)`. Unless called from `Register` (the actor just proved GitLab access), also `RequireRunner(actor, runner, member)`.
2. `SELECT … FROM teams WHERE id=? FOR UPDATE`, then `SELECT … FROM runners WHERE id=? FOR UPDATE`.
3. Already assigned to this team → `ErrConflict` ("already assigned").
4. Existing assignments `A`: if any has `is_shared=false` → `ErrConflict` ("runner is exclusive to another team"). If `!shared && len(A) > 0` → `ErrConflict` ("runner is shared with other teams; cannot assign exclusively").
5. Cap: `COUNT(*) FROM team_runners WHERE team_id=?` ≥ `offers.ForUser(team.OwnerID).MaxRunners` → `apperr.Wrap(ErrConflict, "team runner limit reached (N)", nil)`.
6. Insert `team_runners{assigned_by: actor}`.

`SetRunnerSharing(false)` requires that the runner has no other team. `UnassignRunner` deletes the assignment and, if no assignment is left, deletes the runner (cascade) and returns `true`. If the removed team's members included the sync user and no remaining team contains that user, it clears `sync_user_id`.

- [ ] **Step 1: Failing integration tests:** `TestAssignRunner_SharedToTwoTeams`, `TestAssignRunner_ExclusiveBlocksOthers`, `TestAssignRunner_ExclusiveRequestWhenAlreadyShared409`, `TestAssignRunner_CapReached409` (user offer max_runners=1), `TestAssignRunner_ConcurrentExclusive`, `TestAssignRunner_CapUnderConcurrency`, `TestAssignRunner_ActorCannotSeeRunner404`, `TestSetRunnerSharing_ToExclusiveWhileShared409`, `TestUnassign_LastTeamDeletesRunner` (jobs rows gone too), `TestUnassign_OneOfTwoKeepsRunner`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** `go test -tags "integration testauth" ./...` → PASS.
- [ ] **Step 5:** Commit `feat(teams): exclusive/shared runner assignment with offer cap`. Tick the Team Management items in `../todo.md`.
