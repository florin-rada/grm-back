# Phase 03: Identity & Authentication — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Read `docs/plans/00-index.md` first.

**Goal:** Users can log in with Keycloak (password) or GitLab (OAuth with PKCE). Both resolve to one local user, accounts are linked on verified email, and every user has a personal team. GitLab API credentials (OAuth, or a PAT override) are stored encrypted and refreshed automatically. Authenticated routes are protected by `RequireAuth`.

**Architecture:** ADR-0005 (dual auth, linking, sessions), ADR-0006 (credentials, encryption, client factory), ADR-0007 (personal team), ADR-0009 (API). The old code is at tag `legacy-pre-phase02`: `services/auth_service/auth_service.go` (OAuth and PKCE setup), `models/keycloak/keycloak.go` (gocloak calls), `controllers/login/login.go`.

**Tech Stack:** `golang.org/x/oauth2`, `github.com/Nerzal/gocloak/v12`, `gitlab.com/gitlab-org/api/client-go/v2`, `crypto/aes` + `crypto/cipher`, gin-contrib/sessions.

**Spec:** `docs/plans/00-index.md`, ADR-0005, ADR-0006.

## Global Constraints
- Tokens never appear in an HTTP response, a log line or an error message.
- OAuth state and PKCE verifier: `crypto/rand`, 32 bytes, base64url. Never `math/rand`.
- After login, redirect only to `cfg.GitLab.PostLoginRedirect`. On failure, redirect to `PostLoginRedirect + "?login_error=<code>"`. Never redirect to the `Referer`.
- Compare emails after `strings.ToLower(strings.TrimSpace(email))`, and store them in that form.
- Instance URLs are normalized with `gitlabx.NormalizeInstanceURL`: `https` scheme required (except `http://localhost` or `http://127.0.0.1`), lower-case host, no trailing slash, path ends with `/api/v4`.
- A PAT `instance_url` must be in `cfg.GitLab.AllowedInstances` (env `GITLAB_ALLOWED_INSTANCES`, comma-separated; the default is `[GitLab.APIURL]`). This guards against SSRF.

## Review Focus
1. **Two first logins at the same time with the same email** (a double-click on the callback): the second must not fail with a raw duplicate-key 500. `ResolveLogin` retries the lookup once after a duplicate-key error. Test: `TestResolveLogin_DuplicateKeyRetry`, with a fake repo whose first create returns a duplicate-key error.
2. **An unverified email that matches an existing user** must return 409 and must not link the accounts (account-takeover vector). Test: `TestResolveLogin_UnverifiedEmailConflict`.
3. **Two processes refreshing an expired OAuth token at once** (server and synchronizer): the losing compare-and-swap must reload the stored token, not overwrite it. Test: `TestClientFactory_RefreshCASLost`.
4. **A Keycloak session whose refresh token is revoked**: the session is cleared and 401 is returned, with the handler not run. Test: `TestRequireAuth_KeycloakRefreshFails`.
5. **A PAT whose instance URL points at an internal host** (`http://10.0.0.1/api/v4`): rejected with 422 before any outbound request. Test: `TestSetPAT_DisallowedInstance`.

---

### Task 1: `internal/crypto` Sealer and Crypto config

**Files:**
- Create: `internal/crypto/sealer.go`, `internal/crypto/sealer_test.go`
- Modify: `internal/config/config.go`: add `Crypto Crypto `envPrefix:"CRYPTO_"`` with `Key []byte` from `CRYPTO_KEY` (required, secret, base64-decoded; `Validate`: exactly 32 bytes). Add `GitLab.AllowedInstances []string` (`ALLOWED_INSTANCES`, defaulting to `[APIURL]` in `Validate` when empty). Update `.env.example`.

**Interfaces:**
- Produces: `type Sealer struct{…}`, `func NewSealer(key []byte) (*Sealer, error)` (error if len ≠ 32), `func (s *Sealer) Seal(plain []byte) ([]byte, error)` (output = `0x01 || nonce(12) || gcm ciphertext`), `func (s *Sealer) Open(sealed []byte) ([]byte, error)` (error on a wrong version byte, a short input or an auth failure).

- [ ] **Step 1: Failing tests:** `TestSealer_RoundTrip`; `TestSealer_NonceUnique` (two seals of the same input differ); `TestSealer_TamperDetected` (flip the last byte → Open error); `TestSealer_WrongKey`; `TestNewSealer_BadKeyLen`; config `TestLoadFrom_CryptoKeyMustBe32Bytes`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(crypto): AES-GCM sealer for secrets at rest`.

### Task 2: Users repository and service (`ResolveLogin`, personal team)

**Files:**
- Create: `internal/services/users/repository.go`, `internal/services/users/service.go`, `service_test.go` (fakes), `repository_integration_test.go`

**Interfaces:**
- Produces:
```go
type ExternalIdentity struct {
	Provider      string // "keycloak" | "gitlab"
	KeycloakSub   string // set when Provider == "keycloak"
	GitlabUserID  int64  // set when Provider == "gitlab"
	Email         string
	EmailVerified bool
	Username      string
	FullName      string
}
type Repository struct{ db *gorm.DB }
func NewRepository(db *gorm.DB) *Repository
func (r *Repository) FindByID(ctx context.Context, id uint64) (*user.User, error)          // apperr.ErrNotFound
func (r *Repository) FindByKeycloakSub(ctx context.Context, sub string) (*user.User, error)
func (r *Repository) FindByGitlabID(ctx context.Context, id int64) (*user.User, error)
func (r *Repository) FindByEmail(ctx context.Context, email string) (*user.User, error)
func (r *Repository) UpdateIdentity(ctx context.Context, u *user.User) error              // updates username, full_name, keycloak_sub, gitlab_user_id
func (r *Repository) CreateWithPersonalTeam(ctx context.Context, u *user.User) (team.Team, error) // one tx: users + teams{Name: u.Username+" (personal)", IsPersonal:true, OwnerID:u.ID} + team_members{owner}
func IsDuplicateKey(err error) bool                                                          // *mysql.MySQLError Number 1062

type store interface { /* the methods above, consumed by Service */ }
type Service struct{ repo store }
func NewService(repo store) *Service
func (s *Service) ResolveLogin(ctx context.Context, id ExternalIdentity) (*user.User, error)   // algorithm in ADR-0005
func (s *Service) Get(ctx context.Context, id uint64) (*user.User, error)
```
- If `Username` is empty, fall back to the local part of the email. Normalize the email before any lookup.

- [ ] **Step 1: Failing unit tests (fake store):**
```go
TestResolveLogin_ExistingByProviderID_UpdatesProfile   // FindByGitlabID hit → UpdateIdentity called with the new username; no create
TestResolveLogin_LinksByVerifiedEmail                   // email hit, verified → returned user has GitlabUserID set; UpdateIdentity called
TestResolveLogin_UnverifiedEmailConflict                // email hit, unverified → ErrorIs apperr.ErrConflict; UpdateIdentity NOT called
TestResolveLogin_CreatesUserAndPersonalTeam             // no hits → CreateWithPersonalTeam called once
TestResolveLogin_DuplicateKeyRetry                      // create returns a MySQL 1062 error, then FindByEmail hits → returns the user, no error
TestResolveLogin_NormalizesEmail                        // " Foo@X.com " → lookup with "foo@x.com"
```
- [ ] **Step 2: Failing integration tests:** `TestCreateWithPersonalTeam` (1 team with `is_personal=1`, 1 member with role `owner`); `TestFindByKeycloakSub_NotFound` (ErrorIs `apperr.ErrNotFound`); `TestUniqueEmail` (a second create with the same email → `IsDuplicateKey`).
- [ ] **Step 3:** Run → FAIL. **Step 4:** Implement. **Step 5:** Run both → PASS.
- [ ] **Step 6:** Commit `feat(users): login resolution with account linking and personal team`.

### Task 3: GitLab credentials and client factory

**Files:**
- Create: `internal/services/credentials/repository.go`, `repository_integration_test.go`
- Create: `internal/gitlabx/client_factory.go`, `internal/gitlabx/url.go`, `internal/gitlabx/errors.go`, `client_factory_test.go`, `url_test.go`
- Create: `internal/gitlabx/gitlabtest/fake.go` (an `httptest.Server` fake GitLab, shared by later phases): `func New(t *testing.T) *Fake` with `URL() string` (the API base, `…/api/v4`), `SetUser(gl.User)`, `SetToken(access, refresh string, expiresIn int)`, `AddRunner(gl.RunnerDetails)`, `AddRunnerJobs(runnerID int64, jobs []gl.Job)`, `SetJob(projectID, jobID int64, gl.Job)`, `FailNext(path string, status int)`, `Requests() []*http.Request`. Handlers: `GET /user`, `POST /oauth/token`, `GET /runners`, `GET /runners/:id`, `PUT /runners/:id`, `GET /runners/:id/jobs` (honours `page`, `per_page`, `order_by=id`, `sort`, and the `X-Next-Page` header), `GET /projects/:pid/jobs/:id`, `GET /projects/:pid/pipelines/:id`, `GET /projects/:pid`. Phase 05 extends it if needed.

**Interfaces:**
- Produces:
```go
// package credentials
type Credentials struct { UserID uint64; InstanceURL, OAuthAccessToken, OAuthRefreshToken string; OAuthExpiresAt *time.Time; PAT, PATInstanceURL string; UpdatedAt time.Time } // decrypted
type Repository struct{ db *gorm.DB; sealer *crypto.Sealer }
func NewRepository(privateDB *gorm.DB, s *crypto.Sealer) *Repository
func (r *Repository) Get(ctx context.Context, userID uint64) (*Credentials, error)            // ErrNotFound
func (r *Repository) SaveOAuth(ctx context.Context, userID uint64, instanceURL string, tok *oauth2.Token) error // upsert
func (r *Repository) CompareAndSwapOAuth(ctx context.Context, userID uint64, tok *oauth2.Token, prevUpdatedAt time.Time) (bool, error)
func (r *Repository) SetPAT(ctx context.Context, userID uint64, instanceURL, pat string) error
func (r *Repository) ClearPAT(ctx context.Context, userID uint64) error
func (r *Repository) Delete(ctx context.Context, userID uint64) error

// package gitlabx
func NormalizeInstanceURL(raw string) (string, error)
type CredentialStore interface { Get(...); CompareAndSwapOAuth(...) }   // as above
type ClientFactory struct{ store CredentialStore; oauth *oauth2.Config; now func() time.Time }
func NewClientFactory(store CredentialStore, oauth *oauth2.Config, now func() time.Time) *ClientFactory
func (f *ClientFactory) ForUser(ctx context.Context, userID uint64) (*gl.Client, string, error) // PAT first; else OAuth, refreshed when expiry < now+60s; ErrNoGitlabCredentials when neither
func (f *ClientFactory) ForToken(instanceURL, token string, oauth bool) (*gl.Client, error)
func IsAuthError(err error) bool   // *gl.ErrorResponse with status 401 or 403
func OAuthConfig(cfg config.GitLab) *oauth2.Config  // scopes read_user, read_api; endpoints from cfg
```

- [ ] **Step 1: Failing unit tests (fake store and gitlabtest):**
```go
TestNormalizeInstanceURL // "HTTPS://GitLab.com/api/v4/" → "https://gitlab.com/api/v4"; "https://gitlab.example" → ".../api/v4" appended; "http://10.0.0.1/api/v4" → error; "http://localhost:8080/api/v4" → ok
TestClientFactory_PrefersPAT            // PAT and OAuth both set → client BaseURL == PATInstanceURL+"/"
TestClientFactory_RefreshesExpiring     // expires in 30s → POST /oauth/token called once; CAS called with the new token
TestClientFactory_RefreshCASLost        // CAS returns false → store.Get called again; that token is used; no second refresh
TestClientFactory_NoCredentials         // ErrorIs apperr.ErrNoGitlabCredentials
TestIsAuthError                          // 401 and 403 true; 404 false; nil false
```
- [ ] **Step 2: Failing integration tests:** `TestCredentials_RoundTripEncrypted` (raw column ≠ plaintext; `Get` returns the plaintext); `TestCredentials_CASStaleFails`.
- [ ] **Step 3:** Run → FAIL. **Step 4:** Implement. **Step 5:** Run → PASS.
- [ ] **Step 6:** Commit `feat(gitlab): encrypted credentials and refreshing client factory`.

### Task 4: GitLab OAuth login and callback

**Files:**
- Create: `internal/controllers/auth/gitlab.go`, `internal/controllers/auth/session.go`, `gitlab_integration_test.go`

**Interfaces:**
- Consumes: `users.Service.ResolveLogin`, `credentials.Repository.SaveOAuth`, `gitlabx.OAuthConfig`, `gitlabx.ClientFactory.ForToken`.
- Produces:
```go
// session.go: one place for session keys
const sessUserID = "uid"; const sessProvider = "provider"; const sessKCAccess = "kc_at"; const sessKCRefresh = "kc_rt"; const sessKCChecked = "kc_checked"; const sessOAuthState = "oauth_state"; const sessOAuthVerifier = "oauth_verifier"
func startSession(c *gin.Context, userID uint64, provider string) error   // clears all keys first (prevents session fixation), then sets them
func clearSession(c *gin.Context)
type GitLabController struct{…}
func NewGitLabController(cfg config.GitLab, oauth *oauth2.Config, users *users.Service, creds *credentials.Repository, factory *gitlabx.ClientFactory) *GitLabController
func (g *GitLabController) Register(public, authed *gin.RouterGroup) // public GET /auth/gitlab/login, GET /auth/gitlab/callback
```
- Callback flow: check `state` against the session (mismatch or missing → redirect with `login_error=invalid_state`). Exchange the code with `oauth2.VerifierOption`. Get `CurrentUser` through `ForToken(cfg.APIURL, token, true)`. Build `ExternalIdentity{Provider:"gitlab", GitlabUserID, Email, EmailVerified: u.ConfirmedAt != nil, Username, FullName: u.Name}`. Then `ResolveLogin` (conflict → `login_error=email_conflict`), `SaveOAuth(user.ID, cfg.APIURL, token)`, `startSession(uid, "gitlab")`, and 302 to `PostLoginRedirect`.

- Also produce the test login helper: `internal/controllers/auth/testauth.go` (`//go:build testauth`) registers public `POST /api/v1/_test/login/:uid`, which calls `startSession(uid, "gitlab")`. `internal/testutil/login.go` (`//go:build integration && testauth`) provides `func LoginAs(t *testing.T, h http.Handler, userID uint64) *http.Cookie`. Every later HTTP integration test runs with `-tags "integration testauth"`. The production build (no tags) can't contain the route: add `TestTestAuthRouteAbsentInDefaultBuild` (no tags), which asserts 404.

- [ ] **Step 1: Failing integration tests** (real router + testutil DB + `gitlabtest.Fake` as both the OAuth provider and the API):
```go
TestGitLabLogin_RedirectsWithPKCE          // GET /api/v1/auth/gitlab/login → 302; Location has code_challenge_method=S256 and a state of length ≥ 43
TestGitLabCallback_CreatesUserAndSession   // follow login → callback?state=<s>&code=x → 302 to PostLoginRedirect; users row; personal team; gitlab_credentials row; then GET /api/v1/me → 200 (Task 6; before that, assert on the session cookie)
TestGitLabCallback_ReturningUser           // second login with the same GitLab id → still 1 user row
TestGitLabCallback_StateMismatch           // → 302 with login_error=invalid_state; no user row
TestGitLabCallback_UnverifiedEmailConflict // an existing user with the email, fake user ConfirmedAt nil → login_error=email_conflict
```
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(auth): GitLab OAuth login with PKCE and account linking`.

### Task 5: Keycloak login and registration

**Files:**
- Create: `internal/auth/keycloak/client.go` (interface + gocloak adapter), `internal/auth/keycloak/password.go`, `password_test.go`
- Create: `internal/controllers/auth/keycloak.go`, `keycloak_integration_test.go` (uses a fake `keycloak.Client`)

**Interfaces:**
```go
type Tokens struct{ AccessToken, RefreshToken string; ExpiresIn int }
type UserInfo struct{ Sub, Email, PreferredUsername, Name string; EmailVerified bool }
type Client interface {
	Login(ctx context.Context, username, password string) (*Tokens, error)   // invalid credentials → apperr.ErrUnauthorized
	Refresh(ctx context.Context, refreshToken string) (*Tokens, error)
	Introspect(ctx context.Context, accessToken string) (active bool, err error)
	UserInfo(ctx context.Context, accessToken string) (*UserInfo, error)
	Register(ctx context.Context, email, password, firstName, lastName string) (sub string, err error) // duplicate → apperr.ErrConflict
}
func NewGocloakClient(cfg config.Keycloak) Client
func ValidatePassword(p string) error // ≥10 chars, at least one each of [a-z], [A-Z], [0-9], and a non-alphanumeric character; apperr.Validation naming the missing class
type KeycloakController struct{…}
func NewKeycloakController(kc Client, users *users.Service) *KeycloakController
func (k *KeycloakController) Register(public, authed *gin.RouterGroup) // public POST /auth/keycloak/login {username,password} → 200 {data:user}; POST /auth/keycloak/register {email,password,first_name,last_name} → 201 {data:{"status":"registered"}}
```
- Login flow: `Login`, then `UserInfo`, then `ResolveLogin(ExternalIdentity{Provider:"keycloak", KeycloakSub: Sub, …})`, then `startSession(uid,"keycloak")`, plus `kc_at`, `kc_rt` and `kc_checked=now` in the session.
- `cmd/server` registers this controller only when `cfg.Keycloak.Enabled`.

- [ ] **Step 1: Failing tests:** `TestValidatePassword` table (`"short1!A"` → error, `"alllowercase1!"` → error mentioning upper case, `"Valid-Passw0rd"` → nil). Integration tests: `TestKeycloakLogin_CreatesUser`, `TestKeycloakLogin_BadCredentials_401`, `TestKeycloakLogin_LinksExistingGitlabUserByVerifiedEmail`, `TestKeycloakRegister_WeakPassword_422`, `TestKeycloakRoutesAbsentWhenDisabled` (404).
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(auth): Keycloak login/registration resolving to local users`.

### Task 6: `RequireAuth`, logout, `/me`, PAT endpoints

**Files:**
- Create: `internal/controllers/auth/middleware.go`, `internal/controllers/me/me.go`, and tests `middleware_test.go`, `me_integration_test.go`
- Modify: `cmd/server/main.go`: build the sealer, the repositories, the services and the factory; set `Deps.Auth = authMW.RequireAuth()`; register the GitLab, Keycloak and Me controllers.

**Interfaces:**
```go
type Middleware struct{ users userGetter; kc keycloak.Client /* nil if disabled */; revalidate time.Duration; now func() time.Time }
func NewMiddleware(users userGetter, kc keycloak.Client, cfg config.Session, now func() time.Time) *Middleware
func (m *Middleware) RequireAuth() gin.HandlerFunc   // ADR-0005 behaviour; every failure: clearSession + httpapi.Fail(ErrUnauthorized) (which aborts)
// me controller (authed):
//   GET    /me              → {data:{user, gitlab:{has_oauth, has_pat, instance_url, pat_instance_url}}}
//   PUT    /me/gitlab/pat   {instance_url, token} → normalize, check AllowedInstances, call GET /user with the PAT (401 → 422 "token rejected by GitLab"), SetPAT → 204
//   DELETE /me/gitlab/pat   → 204
//   POST   /auth/logout     → clearSession → 204 (registered on the public group so an expired session can still log out)
```

- [ ] **Step 1: Failing tests:**
```go
TestRequireAuth_NoSession_401_HandlerNotRun
TestRequireAuth_GitlabSession_SetsUser              // handler sees httpapi.UserID(c) == uid
TestRequireAuth_UserDeleted_401AndCleared
TestRequireAuth_KeycloakWithinInterval_NoIntrospect  // fake kc call counter == 0
TestRequireAuth_KeycloakExpired_RefreshesAndContinues
TestRequireAuth_KeycloakRefreshFails                 // 401, handler not run, session cleared
TestMe_NeverReturnsTokens                            // body contains neither the stored PAT nor the access token
TestSetPAT_DisallowedInstance                        // 422; fake GitLab request count == 0
TestSetPAT_RejectedByGitLab                          // fake /user returns 401 → 422
TestSetPAT_Valid_ThenFactoryUsesPAT
TestLogout_ThenMe401
```
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement and wire `main.go`. **Step 4:** `go build ./... && go test ./... && go test -tags integration ./...` → PASS.
- [ ] **Step 5:** Commit `feat(auth): session middleware, /me, PAT management, logout`. Tick the GitLab login items in `../todo.md`.
