//go:build integration

package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/auth/keycloak"
	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/controllers/auth"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/services/users"
	"github.com/florin-rada/grm-back/internal/testutil"
)

type fakeKC struct {
	pass     string // the only valid password
	info     keycloak.UserInfo
	registry []string
}

func (f *fakeKC) Login(_ context.Context, _, password string) (*keycloak.Tokens, error) {
	if password != f.pass {
		return nil, apperr.ErrUnauthorized
	}
	return &keycloak.Tokens{AccessToken: "kc-access-secret", RefreshToken: "kc-refresh-secret", ExpiresIn: 300}, nil
}
func (f *fakeKC) Refresh(context.Context, string) (*keycloak.Tokens, error) { return nil, nil }
func (f *fakeKC) Introspect(context.Context, string) (bool, error)          { return true, nil }
func (f *fakeKC) UserInfo(context.Context, string) (*keycloak.UserInfo, error) {
	return &f.info, nil
}
func (f *fakeKC) Register(_ context.Context, email, _, _, _ string) (string, error) {
	f.registry = append(f.registry, email)
	return "sub-new", nil
}

type kcEnv struct {
	h   http.Handler
	db  *testutil.TestDB
	svc *users.Service
	kc  *fakeKC
}

func newKCEnv(t *testing.T) *kcEnv {
	t.Helper()
	db := testutil.NewDB(t)
	svc := users.NewService(users.NewRepository(db.Public))
	kc := &fakeKC{pass: "Valid-Passw0rd", info: keycloak.UserInfo{
		Sub: "sub-1", Email: "kc@example.com", EmailVerified: true, PreferredUsername: "kcuser", Name: "KC User",
	}}
	store := cookie.NewStore([]byte("test-secret-test-secret-test-secret"))
	store.Options(sessions.Options{Path: "/", MaxAge: int(time.Hour.Seconds()), HttpOnly: true})
	h := httpapi.NewRouter(httpapi.Deps{
		Config: &config.Config{}, Sessions: store,
		Registrars: auth.KeycloakRegistrars(config.Keycloak{Enabled: true}, kc, svc),
	})
	return &kcEnv{h: h, db: db, svc: svc, kc: kc}
}

func (e *kcEnv) post(path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

func TestKeycloakLogin_CreatesUser(t *testing.T) {
	e := newKCEnv(t)
	w := e.post("/api/v1/auth/keycloak/login", `{"username":"kc@example.com","password":"Valid-Passw0rd"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotNil(t, sessionCookie(w))
	require.NotContains(t, w.Body.String(), "kc-access-secret")
	require.NotContains(t, w.Body.String(), "kc-refresh-secret")

	var resp struct {
		Data struct {
			ID    uint64
			Email string
		}
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.NotZero(t, resp.Data.ID)
	require.Equal(t, "kc@example.com", resp.Data.Email)
	u, err := e.svc.Get(context.Background(), resp.Data.ID)
	require.NoError(t, err)
	require.NotNil(t, u.KeycloakSub)
	require.Equal(t, "sub-1", *u.KeycloakSub)
}

func TestKeycloakLogin_BadCredentials_401(t *testing.T) {
	e := newKCEnv(t)
	w := e.post("/api/v1/auth/keycloak/login", `{"username":"kc@example.com","password":"wrong"}`)
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.Nil(t, sessionCookie(w))
}

func TestKeycloakLogin_LinksExistingGitlabUserByVerifiedEmail(t *testing.T) {
	e := newKCEnv(t)
	gl, err := e.svc.ResolveLogin(context.Background(), users.ExternalIdentity{
		Provider: "gitlab", GitlabUserID: 42, Email: "kc@example.com", EmailVerified: true, Username: "gluser",
	})
	require.NoError(t, err)

	w := e.post("/api/v1/auth/keycloak/login", `{"username":"kc@example.com","password":"Valid-Passw0rd"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp struct{ Data struct{ ID uint64 } }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Equal(t, gl.ID, resp.Data.ID)
	u, err := e.svc.Get(context.Background(), gl.ID)
	require.NoError(t, err)
	require.NotNil(t, u.KeycloakSub)
	require.NotNil(t, u.GitlabUserID)
}

func TestKeycloakRegister_WeakPassword_422(t *testing.T) {
	e := newKCEnv(t)
	w := e.post("/api/v1/auth/keycloak/register", `{"email":"n@example.com","password":"weak","first_name":"A","last_name":"B"}`)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Empty(t, e.kc.registry)

	w = e.post("/api/v1/auth/keycloak/register", `{"email":"n@example.com","password":"Valid-Passw0rd","first_name":"A","last_name":"B"}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Equal(t, []string{"n@example.com"}, e.kc.registry)
}
