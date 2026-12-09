package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/auth/keycloak"
	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/user"
)

type fakeUsers struct{ missing bool }

func (f fakeUsers) Get(_ context.Context, id uint64) (*user.User, error) {
	if f.missing {
		return nil, apperr.ErrNotFound
	}
	return &user.User{ID: id}, nil
}

type fakeKC struct {
	keycloak.Client
	active        bool
	introspectErr error
	refreshErr    error
	introspects   int
	refreshes     int
	newAccess     string
	lastRefreshT  string
}

func (f *fakeKC) Introspect(context.Context, string) (bool, error) {
	f.introspects++
	return f.active, f.introspectErr
}

func (f *fakeKC) Refresh(_ context.Context, rt string) (*keycloak.Tokens, error) {
	f.refreshes++
	f.lastRefreshT = rt
	if f.refreshErr != nil {
		return nil, f.refreshErr
	}
	return &keycloak.Tokens{AccessToken: f.newAccess, RefreshToken: "rt-new"}, nil
}

type mwEnv struct {
	h       http.Handler
	now     time.Time
	handled int
}

func newMW(t *testing.T, users fakeUsers, kc keycloak.Client) *mwEnv {
	t.Helper()
	e := &mwEnv{now: time.Unix(1_700_000_000, 0)}
	mw := NewMiddleware(users, kc, config.Session{RevalidateInterval: 5 * time.Minute}, func() time.Time { return e.now })

	r := gin.New()
	r.Use(sessions.Sessions("s", cookie.NewStore([]byte("test-secret-test-secret-test-secret"))))
	// Test helper: starts a session as the query asks.
	r.GET("/login", func(c *gin.Context) {
		provider := c.Query("provider")
		if provider == "keycloak" {
			checked := e.now.Add(-time.Duration(atoi(c.Query("age"))) * time.Second).Unix()
			require.NoError(t, startSessionWith(c, 5, provider, map[string]any{
				sessKCAccess: "at", sessKCRefresh: "rt", sessKCChecked: checked,
			}))
		} else {
			require.NoError(t, startSession(c, 5, provider))
		}
		c.Status(http.StatusNoContent)
	})
	r.GET("/protected", mw.RequireAuth(), func(c *gin.Context) {
		e.handled++
		c.JSON(http.StatusOK, gin.H{"uid": httpapi.UserID(c)})
	})
	e.h = r
	return e
}

func atoi(s string) int {
	n := 0
	for _, ch := range s {
		n = n*10 + int(ch-'0')
	}
	return n
}

func (e *mwEnv) do(path string, c *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if c != nil {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

func cookieOf(w *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == "s" {
			return c
		}
	}
	return nil
}

func (e *mwEnv) login(t *testing.T, query string) *http.Cookie {
	t.Helper()
	w := e.do("/login?"+query, nil)
	require.Equal(t, http.StatusNoContent, w.Code)
	c := cookieOf(w)
	require.NotNil(t, c)
	return c
}

// cleared reports whether the response expires the session cookie.
func cleared(w *httptest.ResponseRecorder) bool {
	c := cookieOf(w)
	return c != nil && c.MaxAge < 0
}

func TestRequireAuth_NoSession_401_HandlerNotRun(t *testing.T) {
	e := newMW(t, fakeUsers{}, nil)
	w := e.do("/protected", nil)
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.Zero(t, e.handled)
}

func TestRequireAuth_GitlabSession_SetsUser(t *testing.T) {
	e := newMW(t, fakeUsers{}, nil)
	w := e.do("/protected", e.login(t, "provider=gitlab"))
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{"uid":5}`, w.Body.String())
	require.Equal(t, 1, e.handled)
}

func TestRequireAuth_UserDeleted_401AndCleared(t *testing.T) {
	e := newMW(t, fakeUsers{missing: true}, nil)
	w := e.do("/protected", e.login(t, "provider=gitlab"))
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.Zero(t, e.handled)
	require.True(t, cleared(w), "session cookie must be expired")
}

func TestRequireAuth_KeycloakWithinInterval_NoIntrospect(t *testing.T) {
	kc := &fakeKC{}
	e := newMW(t, fakeUsers{}, kc)
	w := e.do("/protected", e.login(t, "provider=keycloak&age=60"))
	require.Equal(t, http.StatusOK, w.Code)
	require.Zero(t, kc.introspects)
	require.Zero(t, kc.refreshes)
}

func TestRequireAuth_KeycloakExpired_RefreshesAndContinues(t *testing.T) {
	kc := &fakeKC{newAccess: "at-new"}
	e := newMW(t, fakeUsers{}, kc)
	login := e.login(t, "provider=keycloak&age=3600")
	w := e.do("/protected", login)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, 1, kc.introspects)
	require.Equal(t, 1, kc.refreshes)
	require.Equal(t, "rt", kc.lastRefreshT)

	// The refreshed state was saved: a second request is within the interval.
	next := cookieOf(w)
	require.NotNil(t, next)
	w = e.do("/protected", next)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, 1, kc.introspects)
}

func TestRequireAuth_KeycloakActiveTokenNotRefreshed(t *testing.T) {
	kc := &fakeKC{active: true}
	e := newMW(t, fakeUsers{}, kc)
	w := e.do("/protected", e.login(t, "provider=keycloak&age=3600"))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, 1, kc.introspects)
	require.Zero(t, kc.refreshes)
}

func TestRequireAuth_KeycloakRefreshFails(t *testing.T) {
	kc := &fakeKC{refreshErr: apperr.ErrUnauthorized}
	e := newMW(t, fakeUsers{}, kc)
	w := e.do("/protected", e.login(t, "provider=keycloak&age=3600"))
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.Zero(t, e.handled)
	require.True(t, cleared(w))
}

func TestRequireAuth_KeycloakSessionButDisabled_401(t *testing.T) {
	e := newMW(t, fakeUsers{}, nil)
	w := e.do("/protected", e.login(t, "provider=keycloak&age=0"))
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.True(t, cleared(w))
}

func TestSessionNumbers(t *testing.T) {
	for _, v := range []any{int64(7), int(7), float64(7), uint64(7)} {
		n, ok := asInt64(v)
		require.True(t, ok)
		require.EqualValues(t, 7, n)
		u, ok := asUint64(v)
		require.True(t, ok)
		require.EqualValues(t, 7, u)
	}
	_, ok := asUint64("7")
	require.False(t, ok)
}

// A Keycloak outage must deny the request without logging the user out.
func TestRequireAuth_KeycloakUpstreamError_502KeepsSession(t *testing.T) {
	cases := map[string]*fakeKC{
		"introspect": {introspectErr: apperr.Wrap(apperr.ErrKeycloakUpstream, "keycloak error", nil)},
		"refresh":    {refreshErr: apperr.Wrap(apperr.ErrKeycloakUpstream, "keycloak error", nil)},
	}
	for name, kc := range cases {
		t.Run(name, func(t *testing.T) {
			e := newMW(t, fakeUsers{}, kc)
			w := e.do("/protected", e.login(t, "provider=keycloak&age=3600"))
			require.Equal(t, http.StatusBadGateway, w.Code)
			require.Zero(t, e.handled)
			require.False(t, cleared(w))
		})
	}
}
