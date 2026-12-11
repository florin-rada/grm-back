//go:build integration && testauth

package runners_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	gl "gitlab.com/gitlab-org/api/client-go/v2"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/controllers/auth"
	runnersctl "github.com/florin-rada/grm-back/internal/controllers/runners"
	"github.com/florin-rada/grm-back/internal/crypto"
	"github.com/florin-rada/grm-back/internal/gitlabx"
	"github.com/florin-rada/grm-back/internal/gitlabx/gitlabtest"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/access"
	"github.com/florin-rada/grm-back/internal/services/credentials"
	"github.com/florin-rada/grm-back/internal/services/offers"
	runnerssvc "github.com/florin-rada/grm-back/internal/services/runners"
	teamssvc "github.com/florin-rada/grm-back/internal/services/teams"
	"github.com/florin-rada/grm-back/internal/services/users"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

type env struct {
	h     http.Handler
	db    *gorm.DB
	creds *credentials.Repository
	fake  *gitlabtest.Fake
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
	teamsSvc := teamssvc.NewService(teamssvc.NewRepository(db.Public), acc, offers.NewRepository(db.Public))

	store := cookie.NewStore([]byte("test-secret-test-secret-test-secret"))
	store.Options(sessions.Options{Path: "/", MaxAge: int(time.Hour.Seconds()), HttpOnly: true})
	h := httpapi.NewRouter(httpapi.Deps{
		Config: &config.Config{}, Sessions: store, Auth: mw.RequireAuth(),
		Registrars: []httpapi.RouteRegistrar{
			auth.NewGitLabController(cfg, oauth, usersSvc, creds, factory),
			runnersctl.New(runnerssvc.NewService(runnerssvc.NewRepository(db.Public), acc, factory, teamsSvc)),
		},
	})
	return &env{h: h, db: db.Public, creds: creds, fake: fake}
}

// userWithPAT creates a user, a personal team and a PAT for the fake GitLab.
func (e *env) userWithPAT(t *testing.T) (user.User, team.Team) {
	t.Helper()
	u, tm := e.userNoCreds(t)
	require.NoError(t, e.creds.SetPAT(context.Background(), u.ID, e.fake.URL(), "glpat-"+strconv.FormatUint(u.ID, 10)))
	return u, tm
}

func (e *env) userNoCreds(t *testing.T) (user.User, team.Team) {
	t.Helper()
	u := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, u, func(tm *team.Team) { tm.IsPersonal = true })
	return u, tm
}

func (e *env) do(t *testing.T, u user.User, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(testutil.LoginAs(t, e.h, u.ID))
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

func decode(t *testing.T, w *httptest.ResponseRecorder, v any) httpapi.Meta {
	t.Helper()
	var env struct {
		Data json.RawMessage `json:"data"`
		Meta httpapi.Meta    `json:"meta"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env), w.Body.String())
	if v != nil {
		require.NoError(t, json.Unmarshal(env.Data, v), w.Body.String())
	}
	return env.Meta
}

func itoa(n uint64) string { return strconv.FormatUint(n, 10) }

type view struct {
	runner.Runner
	Teams []struct {
		ID       uint64 `json:"id"`
		Name     string `json:"name"`
		IsShared bool   `json:"is_shared"`
	} `json:"teams"`
}

func register(t *testing.T, e *env, u user.User, body string) *httptest.ResponseRecorder {
	t.Helper()
	return e.do(t, u, http.MethodPost, "/api/v1/runners", body)
}

func TestRegisterRunner_IntoPersonalTeam(t *testing.T) {
	e := newEnv(t)
	u, personal := e.userWithPAT(t)
	e.fake.AddRunner(gl.RunnerDetails{ID: 11, Description: "r11", TagList: []string{"go"}, Online: true, Status: "online"})

	w := register(t, e, u, `{"gitlab_runner_id":11}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var v view
	decode(t, w, &v)
	require.Equal(t, "r11", v.Description)
	require.Equal(t, []string{"go"}, v.Tags)
	require.Equal(t, u.ID, v.RegisteredBy)
	require.Equal(t, &u.ID, v.SyncUserID)
	require.True(t, v.SyncActive)
	require.Len(t, v.Teams, 1)
	require.Equal(t, personal.ID, v.Teams[0].ID)
	require.False(t, v.Teams[0].IsShared)
}

func TestRegisterRunner_SecondTeamSameRunner_UsesAssignmentRules(t *testing.T) {
	e := newEnv(t)
	u, _ := e.userWithPAT(t)
	other := testutil.Team(t, e.db, u)
	e.fake.AddRunner(gl.RunnerDetails{ID: 12})

	require.Equal(t, http.StatusCreated, register(t, e, u, `{"gitlab_runner_id":12}`).Code)
	// Exclusive to the personal team: the second team is refused.
	w := register(t, e, u, `{"gitlab_runner_id":12,"team_id":`+itoa(other.ID)+`,"is_shared":true}`)
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())

	e.fake.AddRunner(gl.RunnerDetails{ID: 13})
	require.Equal(t, http.StatusCreated, register(t, e, u, `{"gitlab_runner_id":13,"is_shared":true}`).Code)
	w = register(t, e, u, `{"gitlab_runner_id":13,"team_id":`+itoa(other.ID)+`,"is_shared":true}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var v view
	decode(t, w, &v)
	require.Len(t, v.Teams, 2)
}

func TestRegisterRunner_GitlabDenied403(t *testing.T) {
	e := newEnv(t)
	u, _ := e.userWithPAT(t)
	e.fake.AddRunner(gl.RunnerDetails{ID: 14})
	e.fake.FailNext("/runners/14", http.StatusForbidden)
	w := register(t, e, u, `{"gitlab_runner_id":14}`)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	var n int64
	require.NoError(t, e.db.Model(&runner.Runner{}).Count(&n).Error)
	require.Zero(t, n)
}

func TestRegisterRunner_NoCredentials412(t *testing.T) {
	e := newEnv(t)
	u, _ := e.userNoCreds(t)
	e.fake.AddRunner(gl.RunnerDetails{ID: 15})
	require.Equal(t, http.StatusPreconditionFailed, register(t, e, u, `{"gitlab_runner_id":15}`).Code)
}

func TestRegisterRunner_NonAdminOfTeam(t *testing.T) {
	e := newEnv(t)
	u, _ := e.userWithPAT(t)
	owner := testutil.User(t, e.db)
	foreign := testutil.Team(t, e.db, owner)
	member := testutil.Team(t, e.db, owner)
	testutil.Member(t, e.db, member, u, team.RoleMember)
	e.fake.AddRunner(gl.RunnerDetails{ID: 16})
	require.Equal(t, http.StatusNotFound, register(t, e, u, `{"gitlab_runner_id":16,"team_id":`+itoa(foreign.ID)+`}`).Code)
	require.Equal(t, http.StatusForbidden, register(t, e, u, `{"gitlab_runner_id":16,"team_id":`+itoa(member.ID)+`}`).Code)
}

func TestListRunners_OnlyVisible_FilterByTagAndTeam(t *testing.T) {
	e := newEnv(t)
	u, _ := e.userNoCreds(t)
	other := testutil.User(t, e.db)
	t1, t2 := testutil.Team(t, e.db, u), testutil.Team(t, e.db, u)
	foreign := testutil.Team(t, e.db, other)
	a := testutil.Runner(t, e.db, u, func(r *runner.Runner) { r.Tags = []string{"go"} })
	b := testutil.Runner(t, e.db, u)
	alien := testutil.Runner(t, e.db, other, func(r *runner.Runner) { r.Tags = []string{"go"} })
	testutil.Assign(t, e.db, t1, a, false)
	testutil.Assign(t, e.db, t2, b, false)
	testutil.Assign(t, e.db, foreign, alien, false)

	var list []view
	meta := decode(t, e.do(t, u, http.MethodGet, "/api/v1/runners", ""), &list)
	require.EqualValues(t, 2, meta.Total)
	require.Len(t, list, 2)
	require.Len(t, list[0].Teams, 1)

	meta = decode(t, e.do(t, u, http.MethodGet, "/api/v1/runners?tag=go", ""), &list)
	require.EqualValues(t, 1, meta.Total)
	require.Equal(t, a.ID, list[0].ID)

	decode(t, e.do(t, u, http.MethodGet, "/api/v1/runners?team_id="+itoa(t2.ID), ""), &list)
	require.Len(t, list, 1)
	require.Equal(t, b.ID, list[0].ID)

	require.Equal(t, http.StatusNotFound, e.do(t, u, http.MethodGet, "/api/v1/runners?team_id="+itoa(foreign.ID), "").Code)
	require.Equal(t, http.StatusUnprocessableEntity, e.do(t, u, http.MethodGet, "/api/v1/runners?online=maybe", "").Code)
}

func TestGetRunner_Foreign404(t *testing.T) {
	e := newEnv(t)
	u, _ := e.userNoCreds(t)
	other := testutil.User(t, e.db)
	ft := testutil.Team(t, e.db, other)
	r := testutil.Runner(t, e.db, other)
	testutil.Assign(t, e.db, ft, r, false)
	require.Equal(t, http.StatusNotFound, e.do(t, u, http.MethodGet, "/api/v1/runners/"+itoa(r.ID), "").Code)
	require.Equal(t, http.StatusOK, e.do(t, other, http.MethodGet, "/api/v1/runners/"+itoa(r.ID), "").Code)
	require.Equal(t, http.StatusUnprocessableEntity, e.do(t, u, http.MethodGet, "/api/v1/runners/abc", "").Code)
}

func TestUpdateRunner_PushesToGitlabThenLocal(t *testing.T) {
	e := newEnv(t)
	u, _ := e.userWithPAT(t)
	e.fake.AddRunner(gl.RunnerDetails{ID: 21, Description: "old", TagList: []string{"x"}})
	var v view
	decode(t, register(t, e, u, `{"gitlab_runner_id":21}`), &v)

	w := e.do(t, u, http.MethodPut, "/api/v1/runners/"+itoa(v.ID),
		`{"description":"new","paused":true,"tags":["a","b"],"sync_active":false}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	decode(t, w, &v)
	require.Equal(t, "new", v.Description)
	require.True(t, v.Paused)
	require.Equal(t, []string{"a", "b"}, v.Tags)
	require.False(t, v.SyncActive)

	var puts int
	for _, r := range e.fake.Requests() {
		if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/runners/21") {
			puts++
		}
	}
	require.Equal(t, 1, puts)

	// GitLab refuses: 422 explaining the api scope, local state unchanged.
	e.fake.FailNext("/runners/21", http.StatusForbidden)
	w = e.do(t, u, http.MethodPut, "/api/v1/runners/"+itoa(v.ID), `{"description":"refused"}`)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "api scope")
	var got runner.Runner
	require.NoError(t, e.db.First(&got, v.ID).Error)
	require.Equal(t, "new", got.Description)
}

func TestUpdateRunner_MemberForbidden403(t *testing.T) {
	e := newEnv(t)
	owner := testutil.User(t, e.db)
	m, _ := e.userWithPAT(t)
	tm := testutil.Team(t, e.db, owner)
	testutil.Member(t, e.db, tm, m, team.RoleMember)
	r := testutil.Runner(t, e.db, owner)
	testutil.Assign(t, e.db, tm, r, false)
	w := e.do(t, m, http.MethodPut, "/api/v1/runners/"+itoa(r.ID), `{"description":"x"}`)
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Equal(t, http.StatusForbidden, e.do(t, m, http.MethodPut, "/api/v1/runners/"+itoa(r.ID)+"/sync_user", `{"user_id":`+itoa(m.ID)+`}`).Code)
	require.Empty(t, e.fake.Requests())
}

func TestSetSyncUser_TargetWithoutCredentials422(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.userWithPAT(t)
	tm := testutil.Team(t, e.db, admin)
	member, _ := e.userNoCreds(t)
	withCreds, _ := e.userWithPAT(t)
	outsider, _ := e.userWithPAT(t)
	testutil.Member(t, e.db, tm, member, team.RoleMember)
	testutil.Member(t, e.db, tm, withCreds, team.RoleMember)
	// The runner must be on the instance the users' credentials are for.
	r := testutil.Runner(t, e.db, admin, func(r *runner.Runner) { r.InstanceURL = e.fake.URL() })
	testutil.Assign(t, e.db, tm, r, false)
	path := "/api/v1/runners/" + itoa(r.ID) + "/sync_user"

	require.Equal(t, http.StatusUnprocessableEntity, e.do(t, admin, http.MethodPut, path, `{"user_id":`+itoa(member.ID)+`}`).Code)
	require.Equal(t, http.StatusUnprocessableEntity, e.do(t, admin, http.MethodPut, path, `{"user_id":`+itoa(outsider.ID)+`}`).Code)
	require.Equal(t, http.StatusNoContent, e.do(t, admin, http.MethodPut, path, `{"user_id":`+itoa(withCreds.ID)+`}`).Code)
	var got runner.Runner
	require.NoError(t, e.db.First(&got, r.ID).Error)
	require.Equal(t, &withCreds.ID, got.SyncUserID)
}

func TestListFromGitlab_MarksRegistered(t *testing.T) {
	e := newEnv(t)
	u, _ := e.userWithPAT(t)
	e.fake.AddRunner(gl.RunnerDetails{ID: 31})
	e.fake.AddRunner(gl.RunnerDetails{ID: 32})
	var v view
	decode(t, register(t, e, u, `{"gitlab_runner_id":31}`), &v)

	w := e.do(t, u, http.MethodGet, "/api/v1/runners/from_gitlab", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var items []struct {
		ID                 int64   `json:"id"`
		RegisteredRunnerID *uint64 `json:"registered_runner_id"`
	}
	decode(t, w, &items)
	require.Len(t, items, 2)
	require.Equal(t, int64(31), items[0].ID)
	require.Equal(t, &v.ID, items[0].RegisteredRunnerID)
	require.Nil(t, items[1].RegisteredRunnerID)

	nocreds, _ := e.userNoCreds(t)
	require.Equal(t, http.StatusPreconditionFailed, e.do(t, nocreds, http.MethodGet, "/api/v1/runners/from_gitlab", "").Code)
}
