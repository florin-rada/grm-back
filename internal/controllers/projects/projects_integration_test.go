//go:build integration && testauth

package projects_test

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
	ctl "github.com/florin-rada/grm-back/internal/controllers/projects"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/project"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/access"
	svc "github.com/florin-rada/grm-back/internal/services/projects"
	"github.com/florin-rada/grm-back/internal/services/users"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

type env struct {
	h  http.Handler
	db *gorm.DB
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db := testutil.NewDB(t)
	usersSvc := users.NewService(users.NewRepository(db.Public))
	mw := auth.NewMiddleware(usersSvc, nil, config.Session{RevalidateInterval: time.Minute}, nil)
	acc := access.NewService(access.NewRepository(db.Public))
	store := cookie.NewStore([]byte("test-secret-test-secret-test-secret"))
	store.Options(sessions.Options{Path: "/", MaxAge: int(time.Hour.Seconds()), HttpOnly: true})
	h := httpapi.NewRouter(httpapi.Deps{
		Config: &config.Config{}, Sessions: store, Auth: mw.RequireAuth(),
		Registrars: []httpapi.RouteRegistrar{auth.NewGitLabController(config.GitLab{}, nil, nil, nil, nil), ctl.New(svc.NewService(svc.NewRepository(db.Public), acc))},
	})
	return &env{h: h, db: db.Public}
}

// member returns a user with a team and a runner assigned to it.
func (e *env) member(t *testing.T) (user.User, runner.Runner) {
	t.Helper()
	u := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, u)
	r := testutil.Runner(t, e.db, u)
	testutil.Assign(t, e.db, tm, r, false)
	return u, r
}

func (e *env) get(t *testing.T, u user.User, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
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
	require.NoError(t, json.Unmarshal(env.Data, v), w.Body.String())
	return env.Meta
}

func itoa(n uint64) string { return strconv.FormatUint(n, 10) }

func withJob(t *testing.T, e *env, r runner.Runner, name, path string) project.Project {
	t.Helper()
	p := testutil.Project(t, e.db, func(p *project.Project) { p.Name = name; p.PathWithNamespace = path })
	testutil.Job(t, e.db, r, func(j *job.Job) { j.ProjectID = &p.ID })
	return p
}

func TestProjects_OnlyVisible_Search(t *testing.T) {
	e := newEnv(t)
	u, r := e.member(t)
	foreign := testutil.Runner(t, e.db, testutil.User(t, e.db))
	beta := withJob(t, e, r, "beta", "grp/beta")
	alpha := withJob(t, e, r, "alpha", "grp/alpha")
	withJob(t, e, r, "100%_done", "grp/done")
	testutil.Job(t, e.db, r, func(j *job.Job) { j.ProjectID = &alpha.ID }) // second job, still one row
	hidden := testutil.Project(t, e.db)
	testutil.Job(t, e.db, foreign, func(j *job.Job) { j.ProjectID = &hidden.ID })
	testutil.Project(t, e.db) // no jobs at all

	w := e.get(t, u, "/api/v1/projects")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got []project.Project
	m := decode(t, w, &got)
	require.EqualValues(t, 3, m.Total)
	require.Len(t, got, 3)
	require.Equal(t, "100%_done", got[0].Name) // ordered by name
	require.Equal(t, alpha.ID, got[1].ID)
	require.Equal(t, beta.ID, got[2].ID)

	w = e.get(t, u, "/api/v1/projects?q=grp/b")
	m = decode(t, w, &got)
	require.EqualValues(t, 1, m.Total)
	require.Equal(t, beta.ID, got[0].ID)

	w = e.get(t, u, "/api/v1/projects?q=ALP") // name substring, case-insensitive collation
	decode(t, w, &got)
	require.Len(t, got, 1)

	w = e.get(t, u, "/api/v1/projects?q=%25_") // literal "%_", not wildcards
	m = decode(t, w, &got)
	require.EqualValues(t, 1, m.Total)
	require.Equal(t, "100%_done", got[0].Name)

	// A user who sees nothing gets [] and total 0.
	w = e.get(t, testutil.User(t, e.db), "/api/v1/projects")
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"data":[]`)
}

func TestProject_Foreign404(t *testing.T) {
	e := newEnv(t)
	u, r := e.member(t)
	foreign := testutil.Runner(t, e.db, testutil.User(t, e.db))
	mine := withJob(t, e, r, "mine", "grp/mine")
	theirs := testutil.Project(t, e.db)
	testutil.Job(t, e.db, foreign, func(j *job.Job) { j.ProjectID = &theirs.ID })

	w := e.get(t, u, "/api/v1/projects/"+itoa(mine.ID))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got struct {
		Project project.Project `json:"project"`
	}
	decode(t, w, &got)
	require.Equal(t, mine.ID, got.Project.ID)

	require.Equal(t, http.StatusNotFound, e.get(t, u, "/api/v1/projects/"+itoa(theirs.ID)).Code)
	require.Equal(t, http.StatusNotFound, e.get(t, u, "/api/v1/projects/999999").Code)
	require.Equal(t, http.StatusNotFound, e.get(t, testutil.User(t, e.db), "/api/v1/projects/"+itoa(mine.ID)).Code)
	require.Equal(t, http.StatusUnprocessableEntity, e.get(t, u, "/api/v1/projects/0").Code)
}
