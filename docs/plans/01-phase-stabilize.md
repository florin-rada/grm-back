# Phase 01: Stabilize the Current Code — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Read `docs/plans/00-index.md` first.

**Goal:** Make `go build ./...` pass on the current layout, close the authentication bypass, and stop logging DB credentials, so that later phases start from a working baseline.

**Architecture:** Minimal in-place fixes only. No restructuring: phase 02 rewrites these areas, so nothing here should be polished beyond correctness.

**Tech Stack:** Go 1.26, Gin, GORM.

**Spec:** `../todo.md` and `claude-findings.md` §1 ("Fix these first").

## Global Constraints
- No new dependencies.
- Don't change routes or response shapes.

## Review Focus
1. An unauthenticated request to any `/authorized/*` route must get 401 **and the handler must not run**. A passing middleware test proves this.
2. A Keycloak token that expired and can't be refreshed must also abort the request (every `return` path in the middleware).
3. The start-up output must not contain `DB_PASS` or `TOKENS_DB_PASS` values.

---

### Task 1: Fix compile errors

**Files:**
- Modify: `services/teams_service/teams_repository.go:4`, `services/teams_service/teams_service.go:4` (import path → `github.com/florin-rada/grm-back/models/team`)
- Modify: `models/offers/offers.go`: remove the commented-out duplicate `AddOffer` block that starts near line 174, keeping the live method at line 37. If both are live, keep the one that validates its fields.
- Modify: `cmd/synchronizer/main.go`: import `runners_service "github.com/florin-rada/grm-back/services/runners_service"`, `jobs_service`, and `synchronized`. Replace `runners.NewRunnerRepository` with `runners_service.NewRunnerRepository` and `jobs.NewJobsModel(db, client)` / `jm.SyncRunnerJobs(userID, runnerID)` with `jobs_service.NewJobsService(jobs_service.NewJobsRepository(database.PublicDB), synchronized.NewSynchronizedRepository(database.PublicDB))` / `js.SyncRunnerJobs(gitClient, userID, runnerID)`. Pass `rs := runners_service.NewRunnersService(rr)` to `addUpdateStatusesToQueue`.
- Check: `models/team/team.go` imports `models/user`, and `models/user` must not import `models/team` (that would be a cycle). Leave the commented-out `Teams` field as it is.

- [ ] **Step 1:** Run `go build ./... 2>&1`, expect the import error for `github.com/florin-rada/models/team`.
- [ ] **Step 2:** Apply the edits above and repeat until `go build ./...` produces no output.
- [ ] **Step 3:** `go vet ./...`. Fix only the vet errors that block the build; record the rest in the commit message.
- [ ] **Step 4:** Commit `fix: restore build (teams import path, synchronizer wiring, duplicate AddOffer)`.

### Task 2: Make the login middleware abort rejected requests

**Files:**
- Modify: `controllers/login/login.go` (`CheckLoginMidleware`)
- Modify: `models/user/user.go` (`SetGitClientMiddleware`, keep as is but check every branch)
- Test: `controllers/login/login_test.go`

Refactor so the middleware can be tested without Keycloak. Add the package-level seam `var validateToken = keycloak.ValidateToken`, and the same for `refreshToken` and `getUserInfo`, and call them through these variables. This is a temporary seam: phase 03 deletes this file.

- [ ] **Step 1: Write the failing test**

```go
func TestCheckLoginMiddleware_NoSession_AbortsWith401(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(sessions.Sessions("s", cookie.NewStore([]byte("k"))))
	handlerRan := false
	r.GET("/p", CheckLoginMidleware(), func(c *gin.Context) { handlerRan = true; c.Status(200) })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/p", nil))
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.False(t, handlerRan)
}

func TestCheckLoginMiddleware_InvalidToken_Aborts(t *testing.T) {
	// set the session with access_token="x" through a pre-handler, stub validateToken to return errors.New("bad")
	// assert 401 and handlerRan == false
}

func TestCheckLoginMiddleware_ExpiredAndRefreshFails_Aborts(t *testing.T) {
	// validateToken returns keycloak.ErrExpiredToken, refreshToken returns error → 401, handlerRan == false
}
```

- [ ] **Step 2:** `go test ./controllers/login/ -run CheckLogin -v` → FAIL (the handler ran, so `handlerRan == true`).
- [ ] **Step 3:** Replace every `next.JSON(...); return` failure path with `next.AbortWithStatusJSON(code, body); return`.
- [ ] **Step 4:** Run the tests → PASS.
- [ ] **Step 5:** Commit `fix(security): abort request when login middleware rejects it`.

### Task 3: Stop printing DSNs; fix the README build command

**Files:**
- Modify: `database/database.go`: delete both `fmt.Printf("…dns: %s", …)` lines.
- Modify: `Readme.md`: `cmd/synchronize/main.go` → `cmd/synchronizer/main.go`.

- [ ] **Step 1:** `grep -rn "dns:" database/` → no matches after the edit.
- [ ] **Step 2:** `go build ./...` passes.
- [ ] **Step 3:** Commit `fix: do not log database connection strings`.
