//go:build integration && testauth

package pipelines_test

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
	ctl "github.com/florin-rada/grm-back/internal/controllers/pipelines"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/pipeline"
	"github.com/florin-rada/grm-back/internal/models/project"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/access"
	svc "github.com/florin-rada/grm-back/internal/services/pipelines"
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

func inPipeline(id uint64) func(*job.Job) { return func(j *job.Job) { j.PipelineID = &id } }

func TestRunnerPipelines_OnlyWithJobsOnRunner(t *testing.T) {
	e := newEnv(t)
	u, r := e.member(t)
	other := testutil.Runner(t, e.db, u)
	now := time.Now().UTC().Truncate(time.Millisecond)
	at := func(d time.Duration) func(*pipeline.Pipeline) {
		return func(p *pipeline.Pipeline) { c := now.Add(d); p.CreatedAt = &c }
	}
	old := testutil.Pipeline(t, e.db, at(-48*time.Hour))
	mine := testutil.Pipeline(t, e.db, at(-time.Hour), func(p *pipeline.Pipeline) { p.Status = "failed"; p.Ref = "dev" })
	elsewhere := testutil.Pipeline(t, e.db)
	testutil.Job(t, e.db, r, inPipeline(old.ID))
	testutil.Job(t, e.db, r, inPipeline(mine.ID))
	testutil.Job(t, e.db, r, inPipeline(mine.ID)) // two jobs, still one row
	testutil.Job(t, e.db, other, inPipeline(elsewhere.ID))
	base := "/api/v1/runners/" + itoa(r.ID) + "/pipelines"

	w := e.get(t, u, base)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got []pipeline.Pipeline
	m := decode(t, w, &got)
	require.EqualValues(t, 2, m.Total)
	require.Len(t, got, 2)
	require.Equal(t, mine.ID, got[0].ID) // newest first
	require.Equal(t, old.ID, got[1].ID)

	w = e.get(t, u, base+"?status=failed&ref=dev")
	m = decode(t, w, &got)
	require.EqualValues(t, 1, m.Total)
	require.Equal(t, mine.ID, got[0].ID)

	from := now.Add(-72 * time.Hour).Format(time.RFC3339)
	to := now.Add(-24 * time.Hour).Format(time.RFC3339)
	w = e.get(t, u, base+"?from="+from+"&to="+to)
	m = decode(t, w, &got)
	require.EqualValues(t, 1, m.Total)
	require.Equal(t, old.ID, got[0].ID)

	require.Equal(t, http.StatusUnprocessableEntity, e.get(t, u, base+"?from=yesterday").Code)
	require.Equal(t, http.StatusNotFound, e.get(t, testutil.User(t, e.db), base).Code)
}

func TestGetPipeline_HidesForeignJobs(t *testing.T) {
	e := newEnv(t)
	u, r := e.member(t)
	foreign := testutil.Runner(t, e.db, testutil.User(t, e.db))
	pr := testutil.Project(t, e.db)
	pl := testutil.Pipeline(t, e.db, func(p *pipeline.Pipeline) { p.ProjectID = &pr.ID })
	mine := testutil.Job(t, e.db, r, inPipeline(pl.ID))
	testutil.Job(t, e.db, foreign, inPipeline(pl.ID))

	w := e.get(t, u, "/api/v1/pipelines/"+itoa(pl.ID))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got struct {
		Pipeline pipeline.Pipeline `json:"pipeline"`
		Project  *project.Project  `json:"project"`
		Jobs     []job.Job         `json:"jobs"`
	}
	decode(t, w, &got)
	require.Equal(t, pl.ID, got.Pipeline.ID)
	require.NotNil(t, got.Project)
	require.Equal(t, pr.ID, got.Project.ID)
	require.Len(t, got.Jobs, 1)
	require.Equal(t, mine.ID, got.Jobs[0].ID)
	require.NotContains(t, w.Body.String(), `"runner_id":`+itoa(foreign.ID)+",")
}

func TestGetPipeline_NoProjectGivesNull(t *testing.T) {
	e := newEnv(t)
	u, r := e.member(t)
	pl := testutil.Pipeline(t, e.db)
	testutil.Job(t, e.db, r, inPipeline(pl.ID))
	w := e.get(t, u, "/api/v1/pipelines/"+itoa(pl.ID))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"project":null`)
}

func TestGetPipeline_NoVisibleJobs404(t *testing.T) {
	e := newEnv(t)
	u, _ := e.member(t)
	foreign := testutil.Runner(t, e.db, testutil.User(t, e.db))
	pl := testutil.Pipeline(t, e.db)
	testutil.Job(t, e.db, foreign, inPipeline(pl.ID))
	empty := testutil.Pipeline(t, e.db)

	for _, id := range []uint64{pl.ID, empty.ID, 999999} {
		w := e.get(t, u, "/api/v1/pipelines/"+itoa(id))
		require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "pipeline not found")
	}
	// A user with no runners at all.
	require.Equal(t, http.StatusNotFound, e.get(t, testutil.User(t, e.db), "/api/v1/pipelines/"+itoa(pl.ID)).Code)
}
