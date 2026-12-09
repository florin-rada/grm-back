//go:build integration && testauth

package me_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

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

type env struct {
	h       http.Handler
	fake    *gitlabtest.Fake
	creds   *credentials.Repository
	factory *gitlabx.ClientFactory
	user    user.User
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db := testutil.NewDB(t)
	fake := gitlabtest.New(t)
	cfg := config.GitLab{
		APIURL: fake.URL(), ClientID: "id", ClientSecret: "secret",
		AuthURL: fake.RootURL() + "/oauth/authorize", TokenURL: fake.TokenURL(),
		PostLoginRedirect: "https://app.example.com/home", AllowedInstances: []string{fake.URL()},
	}
	sealer, err := crypto.NewSealer(make([]byte, 32))
	require.NoError(t, err)
	creds := credentials.NewRepository(db.Private, sealer)
	oauth := gitlabx.OAuthConfig(cfg)
	factory := gitlabx.NewClientFactory(creds, oauth, nil)
	usersSvc := users.NewService(users.NewRepository(db.Public))
	mw := auth.NewMiddleware(usersSvc, nil, config.Session{RevalidateInterval: time.Minute}, nil)

	store := cookie.NewStore([]byte("test-secret-test-secret-test-secret"))
	store.Options(sessions.Options{Path: "/", MaxAge: int(time.Hour.Seconds()), HttpOnly: true})
	h := httpapi.NewRouter(httpapi.Deps{
		Config: &config.Config{}, Sessions: store, Auth: mw.RequireAuth(),
		Registrars: []httpapi.RouteRegistrar{
			auth.NewGitLabController(cfg, oauth, usersSvc, creds, factory),
			me.New(creds, factory, cfg.AllowedInstances),
		},
	})
	return &env{h: h, fake: fake, creds: creds, factory: factory, user: testutil.User(t, db.Public)}
}

func (e *env) do(method, path, body string, c *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c != nil {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

func TestMe_NeverReturnsTokens(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	require.NoError(t, e.creds.SaveOAuth(ctx, e.user.ID, e.fake.URL(), &oauth2.Token{
		AccessToken: "oauth-access-secret", RefreshToken: "oauth-refresh-secret", Expiry: time.Now().Add(time.Hour),
	}))
	require.NoError(t, e.creds.SetPAT(ctx, e.user.ID, e.fake.URL(), "glpat-secret-value"))
	c := testutil.LoginAs(t, e.h, e.user.ID)

	w := e.do(http.MethodGet, "/api/v1/me", "", c)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	require.NotContains(t, body, "glpat-secret-value")
	require.NotContains(t, body, "oauth-access-secret")
	require.NotContains(t, body, "oauth-refresh-secret")
	require.Contains(t, body, `"has_oauth":true`)
	require.Contains(t, body, `"has_pat":true`)
}

func TestSetPAT_DisallowedInstance(t *testing.T) {
	e := newEnv(t)
	c := testutil.LoginAs(t, e.h, e.user.ID)
	w := e.do(http.MethodPut, "/api/v1/me/gitlab/pat", `{"instance_url":"https://evil.example.com","token":"t"}`, c)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Empty(t, e.fake.Requests())
}

func TestSetPAT_RejectedByGitLab(t *testing.T) {
	e := newEnv(t)
	c := testutil.LoginAs(t, e.h, e.user.ID)
	e.fake.FailNext("/user", http.StatusUnauthorized)
	w := e.do(http.MethodPut, "/api/v1/me/gitlab/pat", `{"instance_url":"`+e.fake.URL()+`","token":"bad"}`, c)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "token rejected by GitLab")
	_, err := e.creds.Get(context.Background(), e.user.ID)
	require.Error(t, err, "nothing stored")
}

func TestSetPAT_Valid_ThenFactoryUsesPAT(t *testing.T) {
	e := newEnv(t)
	c := testutil.LoginAs(t, e.h, e.user.ID)
	w := e.do(http.MethodPut, "/api/v1/me/gitlab/pat", `{"instance_url":"`+e.fake.URL()+`","token":"glpat-good"}`, c)
	require.Equal(t, http.StatusNoContent, w.Code)

	cl, instance, err := e.factory.ForUser(context.Background(), e.user.ID)
	require.NoError(t, err)
	require.Equal(t, e.fake.URL(), instance)
	_, _, err = cl.Users.CurrentUser()
	require.NoError(t, err)
	reqs := e.fake.Requests()
	require.Equal(t, "glpat-good", reqs[len(reqs)-1].Header.Get("Private-Token"))

	w = e.do(http.MethodGet, "/api/v1/me", "", c)
	require.Contains(t, w.Body.String(), `"has_pat":true`)

	w = e.do(http.MethodDelete, "/api/v1/me/gitlab/pat", "", c)
	require.Equal(t, http.StatusNoContent, w.Code)
	w = e.do(http.MethodGet, "/api/v1/me", "", c)
	require.Contains(t, w.Body.String(), `"has_pat":false`)
}

func TestLogout_ThenMe401(t *testing.T) {
	e := newEnv(t)
	c := testutil.LoginAs(t, e.h, e.user.ID)
	require.Equal(t, http.StatusOK, e.do(http.MethodGet, "/api/v1/me", "", c).Code)

	w := e.do(http.MethodPost, "/api/v1/auth/logout", "", c)
	require.Equal(t, http.StatusNoContent, w.Code)
	after := c
	for _, ck := range w.Result().Cookies() {
		if ck.Name == httpapi.SessionName {
			after = ck
		}
	}
	require.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, "/api/v1/me", "", after).Code)
	require.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, "/api/v1/me", "", nil).Code)
}
