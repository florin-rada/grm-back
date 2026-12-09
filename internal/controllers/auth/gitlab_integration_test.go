//go:build integration

package auth_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/stretchr/testify/require"
	gl "gitlab.com/gitlab-org/api/client-go/v2"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/controllers/auth"
	"github.com/florin-rada/grm-back/internal/controllers/me"
	"github.com/florin-rada/grm-back/internal/crypto"
	"github.com/florin-rada/grm-back/internal/gitlabx"
	"github.com/florin-rada/grm-back/internal/gitlabx/gitlabtest"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/credentials"
	"github.com/florin-rada/grm-back/internal/services/users"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

const postLogin = "https://app.example.com/home"

type env struct {
	h    http.Handler
	db   *testutil.TestDB
	fake *gitlabtest.Fake
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db := testutil.NewDB(t)
	fake := gitlabtest.New(t)
	fake.SetToken("access-1", "refresh-1", 7200)
	cfg := config.GitLab{
		APIURL: fake.URL(), ClientID: "id", ClientSecret: "secret",
		AuthURL: fake.RootURL() + "/oauth/authorize", TokenURL: fake.TokenURL(),
		RedirectURL: "https://api.example.com/api/v1/auth/gitlab/callback", PostLoginRedirect: postLogin,
	}
	sealer, err := crypto.NewSealer(make([]byte, 32))
	require.NoError(t, err)
	creds := credentials.NewRepository(db.Private, sealer)
	oauth := gitlabx.OAuthConfig(cfg)
	factory := gitlabx.NewClientFactory(creds, oauth, nil)
	usersSvc := users.NewService(users.NewRepository(db.Public))
	ctrl := auth.NewGitLabController(cfg, oauth, usersSvc, creds, factory)
	mw := auth.NewMiddleware(usersSvc, nil, config.Session{RevalidateInterval: time.Minute}, nil)

	store := cookie.NewStore([]byte("test-secret-test-secret-test-secret"))
	store.Options(sessions.Options{Path: "/", MaxAge: int(time.Hour.Seconds()), HttpOnly: true})
	h := httpapi.NewRouter(httpapi.Deps{Config: &config.Config{}, Sessions: store, Auth: mw.RequireAuth(),
		Registrars: []httpapi.RouteRegistrar{ctrl, me.New(creds, factory, cfg.AllowedInstances)}})
	return &env{h: h, db: db, fake: fake}
}

func (e *env) get(path string, c *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if c != nil {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

func sessionCookie(w *httptest.ResponseRecorder) *http.Cookie {
	var found *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == httpapi.SessionName {
			found = c
		}
	}
	return found
}

// startLogin calls the login route and returns the state and session cookie.
func (e *env) startLogin(t *testing.T) (string, *http.Cookie) {
	t.Helper()
	w := e.get("/api/v1/auth/gitlab/login", nil)
	require.Equal(t, http.StatusFound, w.Code)
	loc, err := url.Parse(w.Header().Get("Location"))
	require.NoError(t, err)
	c := sessionCookie(w)
	require.NotNil(t, c)
	return loc.Query().Get("state"), c
}

func (e *env) login(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	state, c := e.startLogin(t)
	return e.get("/api/v1/auth/gitlab/callback?code=x&state="+url.QueryEscape(state), c)
}

func loginError(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	require.Equal(t, http.StatusFound, w.Code)
	loc, err := url.Parse(w.Header().Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "app.example.com", loc.Host)
	return loc.Query().Get("login_error")
}

func (e *env) countUsers(t *testing.T) int64 {
	var n int64
	require.NoError(t, e.db.Public.Model(&user.User{}).Count(&n).Error)
	return n
}

func TestGitLabLogin_RedirectsWithPKCE(t *testing.T) {
	e := newEnv(t)
	w := e.get("/api/v1/auth/gitlab/login", nil)
	require.Equal(t, http.StatusFound, w.Code)
	loc, err := url.Parse(w.Header().Get("Location"))
	require.NoError(t, err)
	q := loc.Query()
	require.Equal(t, "S256", q.Get("code_challenge_method"))
	require.NotEmpty(t, q.Get("code_challenge"))
	require.GreaterOrEqual(t, len(q.Get("state")), 43)
}

func TestGitLabCallback_CreatesUserAndSession(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	e.fake.SetUser(gl.User{ID: 77, Username: "alice", Name: "Alice", Email: "alice@example.com", ConfirmedAt: &now})

	w := e.login(t)
	require.Equal(t, http.StatusFound, w.Code)
	require.Equal(t, postLogin, w.Header().Get("Location"))
	require.NotNil(t, sessionCookie(w), "session cookie expected")

	var u user.User
	require.NoError(t, e.db.Public.Where("gitlab_user_id = ?", 77).First(&u).Error)
	require.Equal(t, "alice@example.com", u.Email)
	var teams int64
	require.NoError(t, e.db.Public.Table("teams").Where("owner_id = ?", u.ID).Count(&teams).Error)
	require.EqualValues(t, 1, teams, "personal team")
	var creds int64
	require.NoError(t, e.db.Private.Table("gitlab_credentials").Where("user_id = ?", u.ID).Count(&creds).Error)
	require.EqualValues(t, 1, creds)

	// The new session authenticates.
	w2 := e.get("/api/v1/me", sessionCookie(w))
	require.Equal(t, http.StatusOK, w2.Code)
}

func TestGitLabCallback_ReturningUser(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	e.fake.SetUser(gl.User{ID: 77, Username: "alice", Name: "Alice", Email: "alice@example.com", ConfirmedAt: &now})
	require.Equal(t, postLogin, e.login(t).Header().Get("Location"))
	require.Equal(t, postLogin, e.login(t).Header().Get("Location"))
	require.EqualValues(t, 1, e.countUsers(t))
}

func TestGitLabCallback_StateMismatch(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	e.fake.SetUser(gl.User{ID: 77, Username: "alice", Email: "alice@example.com", ConfirmedAt: &now})
	_, c := e.startLogin(t)
	w := e.get("/api/v1/auth/gitlab/callback?code=x&state=wrong", c)
	require.Equal(t, "invalid_state", loginError(t, w))
	require.EqualValues(t, 0, e.countUsers(t))

	// No session at all is also an invalid state.
	w = e.get("/api/v1/auth/gitlab/callback?code=x&state=wrong", nil)
	require.Equal(t, "invalid_state", loginError(t, w))
}

func TestGitLabCallback_UnverifiedEmailConflict(t *testing.T) {
	e := newEnv(t)
	testutil.User(t, e.db.Public, func(u *user.User) { u.Email = "alice@example.com" })
	e.fake.SetUser(gl.User{ID: 77, Username: "alice", Email: "alice@example.com"}) // ConfirmedAt nil
	w := e.login(t)
	require.Equal(t, "email_conflict", loginError(t, w))
	require.EqualValues(t, 1, e.countUsers(t))
}

// State is single-use: the session returned by a completed callback no longer
// holds it, so replaying the same state with that session is rejected.
func TestGitLabCallback_StateReplayRejected(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	e.fake.SetUser(gl.User{ID: 77, Username: "alice", Email: "alice@example.com", ConfirmedAt: &now})
	state, c := e.startLogin(t)
	w := e.get("/api/v1/auth/gitlab/callback?code=x&state="+url.QueryEscape(state), c)
	require.Equal(t, postLogin, w.Header().Get("Location"))
	after := sessionCookie(w)
	require.NotNil(t, after)

	w = e.get("/api/v1/auth/gitlab/callback?code=x&state="+url.QueryEscape(state), after)
	require.Equal(t, "invalid_state", loginError(t, w))
}
