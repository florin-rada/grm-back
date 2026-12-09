//go:build integration && testauth

package insights_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/controllers/auth"
	insightsctl "github.com/florin-rada/grm-back/internal/controllers/insights"
	"github.com/florin-rada/grm-back/internal/crypto"
	"github.com/florin-rada/grm-back/internal/gitlabx"
	"github.com/florin-rada/grm-back/internal/gitlabx/gitlabtest"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/insight"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/access"
	"github.com/florin-rada/grm-back/internal/services/credentials"
	svc "github.com/florin-rada/grm-back/internal/services/insights"
	"github.com/florin-rada/grm-back/internal/services/users"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

var fixedNow = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

type env struct {
	h  http.Handler
	db *gorm.DB
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db := testutil.NewDB(t)
	fake := gitlabtest.New(t)
	cfg := config.GitLab{
		APIURL: fake.URL(), ClientID: "id", ClientSecret: "secret",
		AuthURL: fake.RootURL() + "/oauth/authorize", TokenURL: fake.TokenURL(),
		PostLoginRedirect: "https://app.example.com/home",
	}
	sealer, err := crypto.NewSealer(make([]byte, 32))
	require.NoError(t, err)
	creds := credentials.NewRepository(db.Private, sealer)
	oauth := gitlabx.OAuthConfig(cfg)
	factory := gitlabx.NewClientFactory(creds, oauth, nil)
	usersSvc := users.NewService(users.NewRepository(db.Public))
	mw := auth.NewMiddleware(usersSvc, nil, config.Session{RevalidateInterval: time.Minute}, nil)
	acc := access.NewService(access.NewRepository(db.Public))

	store := cookie.NewStore([]byte("test-secret-test-secret-test-secret"))
	store.Options(sessions.Options{Path: "/", MaxAge: int(time.Hour.Seconds()), HttpOnly: true})
	h := httpapi.NewRouter(httpapi.Deps{
		Config: &config.Config{}, Sessions: store, Auth: mw.RequireAuth(),
		Registrars: []httpapi.RouteRegistrar{
			auth.NewGitLabController(cfg, oauth, usersSvc, creds, factory),
			insightsctl.New(svc.NewQueryService(svc.NewRepository(db.Public), acc, func() time.Time { return fixedNow })),
		},
	})
	return &env{h: h, db: db.Public}
}

func (e *env) do(t *testing.T, u user.User, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.AddCookie(testutil.LoginAs(t, e.h, u.ID))
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

func decode(t *testing.T, w *httptest.ResponseRecorder, v any) httpapi.Meta {
	t.Helper()
	var body struct {
		Data json.RawMessage `json:"data"`
		Meta httpapi.Meta    `json:"meta"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
	if v != nil {
		require.NoError(t, json.Unmarshal(body.Data, v), w.Body.String())
	}
	return body.Meta
}

func itoa(n uint64) string { return strconv.FormatUint(n, 10) }

func TestListInsights_OnlyVisibleRunners(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, u)
	mine := testutil.Runner(t, e.db, u)
	testutil.Assign(t, e.db, tm, mine, false)
	foreign := testutil.Runner(t, e.db, testutil.User(t, e.db))
	in := testutil.Insight(t, e.db, mine)
	testutil.Insight(t, e.db, foreign)

	w := e.do(t, u, http.MethodGet, "/api/v1/insights")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got []insight.Insight
	decode(t, w, &got)
	require.Len(t, got, 1)
	require.Equal(t, in.ID, got[0].ID)

	// Asking for a runner that isn't visible is a 404.
	w = e.do(t, u, http.MethodGet, "/api/v1/insights?runner_id="+itoa(foreign.ID))
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
}

func TestListInsights_DefaultOpenOnly(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, u)
	r := testutil.Runner(t, e.db, u)
	testutil.Assign(t, e.db, tm, r, false)
	open := testutil.Insight(t, e.db, r)
	done := testutil.Insight(t, e.db, r, func(in *insight.Insight) {
		at := fixedNow
		res := insight.ResolutionAuto
		in.ResolvedAt, in.Resolution = &at, &res
	})

	var got []insight.Insight
	w := e.do(t, u, http.MethodGet, "/api/v1/insights")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	decode(t, w, &got)
	require.Len(t, got, 1)
	require.Equal(t, open.ID, got[0].ID)

	got = nil
	w = e.do(t, u, http.MethodGet, "/api/v1/insights?status=all")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	decode(t, w, &got)
	require.Len(t, got, 2)

	got = nil
	w = e.do(t, u, http.MethodGet, "/api/v1/insights?status=resolved")
	decode(t, w, &got)
	require.Len(t, got, 1)
	require.Equal(t, done.ID, got[0].ID)

	w = e.do(t, u, http.MethodGet, "/api/v1/insights?type=bogus")
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
}

func TestRunnerInsights_Foreign404(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)
	foreign := testutil.Runner(t, e.db, testutil.User(t, e.db))
	testutil.Insight(t, e.db, foreign)

	w := e.do(t, u, http.MethodGet, "/api/v1/runners/"+itoa(foreign.ID)+"/insights")
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
}

func TestResolve_MemberForbidden403(t *testing.T) {
	e := newEnv(t)
	owner := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, owner)
	member := testutil.User(t, e.db)
	testutil.Member(t, e.db, tm, member, team.RoleMember)
	r := testutil.Runner(t, e.db, owner)
	testutil.Assign(t, e.db, tm, r, false)
	in := testutil.Insight(t, e.db, r)

	w := e.do(t, member, http.MethodPut, "/api/v1/insights/"+itoa(in.ID)+"/resolve")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

	// A non-member can't even tell the insight exists: the 404 is identical
	// to the one for an id that doesn't exist.
	stranger := testutil.User(t, e.db)
	w = e.do(t, stranger, http.MethodPut, "/api/v1/insights/"+itoa(in.ID)+"/resolve")
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	missing := e.do(t, stranger, http.MethodPut, "/api/v1/insights/"+itoa(in.ID+1000)+"/resolve")
	require.Equal(t, http.StatusNotFound, missing.Code, missing.Body.String())
	require.JSONEq(t, missing.Body.String(), w.Body.String())
}

func TestResolve_Admin_SetsManual(t *testing.T) {
	e := newEnv(t)
	owner := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, owner)
	admin := testutil.User(t, e.db)
	testutil.Member(t, e.db, tm, admin, team.RoleAdmin)
	r := testutil.Runner(t, e.db, owner)
	testutil.Assign(t, e.db, tm, r, false)
	in := testutil.Insight(t, e.db, r)

	w := e.do(t, admin, http.MethodPut, "/api/v1/insights/"+itoa(in.ID)+"/resolve")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got insight.Insight
	decode(t, w, &got)
	require.NotNil(t, got.ResolvedAt)
	require.True(t, got.ResolvedAt.Equal(fixedNow))
	require.NotNil(t, got.ResolvedBy)
	require.Equal(t, admin.ID, *got.ResolvedBy)
	require.NotNil(t, got.Resolution)
	require.Equal(t, insight.ResolutionManual, *got.Resolution)
}

func TestResolve_AlreadyResolved409(t *testing.T) {
	e := newEnv(t)
	owner := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, owner)
	r := testutil.Runner(t, e.db, owner)
	testutil.Assign(t, e.db, tm, r, false)
	in := testutil.Insight(t, e.db, r)

	w := e.do(t, owner, http.MethodPut, "/api/v1/insights/"+itoa(in.ID)+"/resolve")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	w = e.do(t, owner, http.MethodPut, "/api/v1/insights/"+itoa(in.ID)+"/resolve")
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
}
