//go:build integration && testauth

package jobs_test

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
	jobsctl "github.com/florin-rada/grm-back/internal/controllers/jobs"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/access"
	jobssvc "github.com/florin-rada/grm-back/internal/services/jobs"
	reportssvc "github.com/florin-rada/grm-back/internal/services/reports"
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
	scoper := reportssvc.NewScoper(acc, reportssvc.NewRepository(db.Public))
	store := cookie.NewStore([]byte("test-secret-test-secret-test-secret"))
	store.Options(sessions.Options{Path: "/", MaxAge: int(time.Hour.Seconds()), HttpOnly: true})
	h := httpapi.NewRouter(httpapi.Deps{
		Config: &config.Config{}, Sessions: store, Auth: mw.RequireAuth(),
		Registrars: []httpapi.RouteRegistrar{
			auth.NewGitLabController(config.GitLab{}, nil, nil, nil, nil), jobsctl.New(jobssvc.NewService(jobssvc.NewRepository(db.Public), acc, scoper)),
		},
	})
	return &env{h: h, db: db.Public}
}

// member returns a user with a team and a runner assigned to it.
func (e *env) member(t *testing.T, tags ...string) (user.User, runner.Runner) {
	t.Helper()
	u := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, u)
	r := testutil.Runner(t, e.db, u, func(r *runner.Runner) { r.Tags = tags })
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

func TestListRunnerJobs_Foreign404(t *testing.T) {
	e := newEnv(t)
	owner, r := e.member(t)
	testutil.Job(t, e.db, r)
	stranger := testutil.User(t, e.db)

	require.Equal(t, http.StatusNotFound, e.get(t, stranger, "/api/v1/runners/"+itoa(r.ID)+"/jobs").Code)
	require.Equal(t, http.StatusNotFound, e.get(t, stranger, "/api/v1/runners/"+itoa(r.ID)+"/jobs/latest").Code)

	w := e.get(t, owner, "/api/v1/runners/"+itoa(r.ID)+"/jobs?status=success,failed&order=asc")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got []job.Job
	m := decode(t, w, &got)
	require.Len(t, got, 1)
	require.EqualValues(t, 1, m.Total)
}

func TestLatest_LimitBounds(t *testing.T) {
	e := newEnv(t)
	u, r := e.member(t)
	for i := 0; i < 3; i++ {
		testutil.Job(t, e.db, r)
	}
	base := "/api/v1/runners/" + itoa(r.ID) + "/jobs/latest"
	require.Equal(t, http.StatusUnprocessableEntity, e.get(t, u, base+"?limit=101").Code)
	require.Equal(t, http.StatusUnprocessableEntity, e.get(t, u, base+"?limit=0").Code)

	w := e.get(t, u, base+"?limit=2")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got []job.Job
	decode(t, w, &got)
	require.Len(t, got, 2)

	w = e.get(t, u, base)
	require.Equal(t, http.StatusOK, w.Code)
	decode(t, w, &got)
	require.Len(t, got, 3)
}

func TestStatistics_TagFilter(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, u)
	docker := testutil.Runner(t, e.db, u, func(r *runner.Runner) { r.Tags = []string{"docker"} })
	linux := testutil.Runner(t, e.db, u, func(r *runner.Runner) { r.Tags = []string{"linux"} })
	testutil.Assign(t, e.db, tm, docker, false)
	testutil.Assign(t, e.db, tm, linux, false)
	jd := testutil.Job(t, e.db, docker)
	testutil.Job(t, e.db, linux)

	w := e.get(t, u, "/api/v1/statistics?tag=docker")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got []job.Job
	m := decode(t, w, &got)
	require.EqualValues(t, 1, m.Total)
	require.Len(t, got, 1)
	require.Equal(t, jd.ID, got[0].ID)

	w = e.get(t, u, "/api/v1/statistics")
	decode(t, w, &got)
	require.Len(t, got, 2)

	// A tag nobody has: empty scope, [] not null.
	w = e.get(t, u, "/api/v1/statistics?tag=nope")
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"data":[]`)

}
