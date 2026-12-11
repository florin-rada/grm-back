//go:build integration && testauth

package export_test

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/controllers/auth"
	exportctl "github.com/florin-rada/grm-back/internal/controllers/export"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/costmodel"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/access"
	"github.com/florin-rada/grm-back/internal/services/cost"
	"github.com/florin-rada/grm-back/internal/services/export"
	"github.com/florin-rada/grm-back/internal/services/reports"
	"github.com/florin-rada/grm-back/internal/services/users"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

// All fixtures sit inside this fixed window, so no test depends on the clock.
const window = "from=2026-03-01T00:00:00Z&to=2026-03-02T00:00:00Z"

var day0 = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

type world struct {
	h   http.Handler
	db  *testutil.TestDB
	svc *export.Service
}

func newWorld(t *testing.T) *world {
	t.Helper()
	db := testutil.NewDB(t)
	usersSvc := users.NewService(users.NewRepository(db.Public))
	mw := auth.NewMiddleware(usersSvc, nil, config.Session{RevalidateInterval: time.Minute}, nil)
	acc := access.NewService(access.NewRepository(db.Public))
	rrepo := reports.NewRepository(db.Public)
	scoper := reports.NewScoper(acc, rrepo)
	calc := cost.NewCalculator(scoper, rrepo, cost.NewModelsRepository(db.Public), testutil.CostConfig(t))
	svc := export.NewService(scoper, db.Public)
	store := cookie.NewStore([]byte("test-secret-test-secret-test-secret"))
	store.Options(sessions.Options{Path: "/", MaxAge: int(time.Hour.Seconds()), HttpOnly: true})
	return &world{
		db:  db,
		svc: svc,
		h: httpapi.NewRouter(httpapi.Deps{
			Config: &config.Config{}, Sessions: store, Auth: mw.RequireAuth(),
			Registrars: []httpapi.RouteRegistrar{auth.NewGitLabController(config.GitLab{}, nil, nil, nil, nil), exportctl.New(svc, calc)},
		}),
	}
}

func (w *world) get(t *testing.T, u user.User, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(testutil.LoginAs(t, w.h, u.ID))
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	return rec
}

// teamRunner creates a team-assigned runner with the given description.
func (w *world) teamRunner(t *testing.T, u user.User, tm team.Team, desc string, tags ...string) runner.Runner {
	t.Helper()
	r := testutil.Runner(t, w.db.Public, u, func(r *runner.Runner) { r.Description, r.Tags = desc, tags })
	testutil.Assign(t, w.db.Public, tm, r, false)
	return r
}

func (w *world) job(t *testing.T, r runner.Runner, at time.Time, mut ...func(*job.Job)) job.Job {
	t.Helper()
	return testutil.Job(t, w.db.Public, r, append([]func(*job.Job){func(j *job.Job) { j.CreatedAt = at }}, mut...)...)
}

func records(t *testing.T, rec *httptest.ResponseRecorder) [][]string {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	out, err := csv.NewReader(strings.NewReader(rec.Body.String())).ReadAll()
	require.NoError(t, err, rec.Body.String())
	return out
}

func TestExportJobsCSV_HeaderAndRows(t *testing.T) {
	w := newWorld(t)
	u := testutil.User(t, w.db.Public)
	tm := testutil.Team(t, w.db.Public, u)
	r := w.teamRunner(t, u, tm, "runner-one")
	p := testutil.Project(t, w.db.Public)
	pl := testutil.Pipeline(t, w.db.Public)
	started, finished := day0.Add(10*time.Hour+5*time.Second), day0.Add(10*time.Hour+95*time.Second)
	j1 := w.job(t, r, day0.Add(10*time.Hour), func(j *job.Job) {
		j.ProjectID, j.PipelineID = &p.ID, &pl.ID
		j.StartedAt, j.FinishedAt = &started, &finished
		j.Duration, j.QueuedDuration = 90.5, 5
		j.Name, j.Stage, j.Status, j.Branch = "build", "test", "success", "main"
	})
	j2 := w.job(t, r, day0.Add(11*time.Hour), func(j *job.Job) {
		j.Duration, j.QueuedDuration, j.Status = 0, 0, "pending"
	})

	rec := w.get(t, u, "/api/v1/export/jobs.csv?"+window)
	require.Equal(t, "text/csv; charset=utf-8", rec.Header().Get("Content-Type"))
	require.Equal(t, `attachment; filename="jobs-20260301-20260302.csv"`, rec.Header().Get("Content-Disposition"))
	rows := records(t, rec)
	require.Len(t, rows, 3)
	require.Equal(t, export.JobCSVHeader, rows[0])
	require.Equal(t, []string{
		strconv.FormatUint(j1.ID, 10), strconv.FormatInt(j1.GitlabJobID, 10), strconv.FormatUint(r.ID, 10),
		"runner-one", p.PathWithNamespace, strconv.FormatInt(pl.GitlabPipelineID, 10),
		"build", "test", "success", "main",
		"2026-03-01T10:00:00Z", "2026-03-01T10:00:05Z", "2026-03-01T10:01:35Z",
		"90.5", "5", j1.WebURL,
	}, rows[1])
	// NULL times and project/pipeline are empty cells; ordered by created_at.
	require.Equal(t, strconv.FormatUint(j2.ID, 10), rows[2][0])
	require.Equal(t, []string{"runner-one", "", ""}, []string{rows[2][3], rows[2][4], rows[2][5]})
	require.Equal(t, []string{"2026-03-01T11:00:00Z", "", "", "0", "0"}, rows[2][10:15])
}

func TestExportJobsCSV_EscapesFormulas(t *testing.T) {
	w := newWorld(t)
	u := testutil.User(t, w.db.Public)
	tm := testutil.Team(t, w.db.Public, u)
	r := w.teamRunner(t, u, tm, "=cmd|' /C calc'!A0")
	w.job(t, r, day0.Add(time.Hour), func(j *job.Job) { j.Name = `=HYPERLINK("http://x")` })

	rows := records(t, w.get(t, u, "/api/v1/export/jobs.csv?"+window))
	require.Len(t, rows, 2)
	require.Equal(t, `'=HYPERLINK("http://x")`, rows[1][6])
	require.Equal(t, "'=cmd|' /C calc'!A0", rows[1][3])
}

func TestExportJobsJSON_ValidArray(t *testing.T) {
	w := newWorld(t)
	u := testutil.User(t, w.db.Public)
	tm := testutil.Team(t, w.db.Public, u)
	r := w.teamRunner(t, u, tm, "r")
	for i := 0; i < 3; i++ {
		w.job(t, r, day0.Add(time.Duration(i+1)*time.Hour))
	}
	rec := w.get(t, u, "/api/v1/export/jobs.json?"+window)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	require.Equal(t, `attachment; filename="jobs-20260301-20260302.json"`, rec.Header().Get("Content-Disposition"))
	var out []export.JobRow
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
	require.Len(t, out, 3)
	require.Equal(t, day0.Add(time.Hour), out[0].CreatedAt)
	require.Nil(t, out[0].StartedAt)
	require.Contains(t, rec.Body.String(), `"started_at":null`)
	require.Contains(t, rec.Body.String(), `"duration_seconds":60`)

	// An empty scope is still a valid array.
	lonely := testutil.User(t, w.db.Public)
	rec = w.get(t, lonely, "/api/v1/export/jobs.json?"+window)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "[]", rec.Body.String())
	rec = w.get(t, lonely, "/api/v1/export/jobs.csv?"+window)
	rows := records(t, rec)
	require.Equal(t, [][]string{export.JobCSVHeader}, rows)
}

func TestExportJobs_OverCap422(t *testing.T) {
	w := newWorld(t)
	w.svc.MaxRows = 3
	u := testutil.User(t, w.db.Public)
	tm := testutil.Team(t, w.db.Public, u)
	r := w.teamRunner(t, u, tm, "r")
	for i := 0; i < 3; i++ {
		w.job(t, r, day0.Add(time.Duration(i+1)*time.Hour))
	}
	w.job(t, r, day0.Add(5*time.Hour), func(j *job.Job) { j.Status = "failed" })

	for _, path := range []string{"/api/v1/export/jobs.csv?", "/api/v1/export/jobs.json?"} {
		rec := w.get(t, u, path+window)
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
		require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
		require.Empty(t, rec.Header().Get("Content-Disposition"))
		var env struct {
			Error struct{ Code, Message string }
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env), rec.Body.String())
		require.Equal(t, "validation_failed", env.Error.Code)
		require.Equal(t, "export exceeds 3 rows; narrow the filter", env.Error.Message)
	}
	// Exactly at the cap is served.
	rec := w.get(t, u, "/api/v1/export/jobs.csv?status=success&"+window)
	require.Len(t, records(t, rec), 4)
}

func TestExportJobs_ContextCancelStops(t *testing.T) {
	w := newWorld(t)
	u := testutil.User(t, w.db.Public)
	tm := testutil.Team(t, w.db.Public, u)
	r := w.teamRunner(t, u, tm, "r")
	for i := 0; i < 5; i++ {
		w.job(t, r, day0.Add(time.Duration(i+1)*time.Hour))
	}
	f := report.Filter{From: day0, To: day0.Add(24 * time.Hour)}
	n, scope, err := w.svc.CountJobs(context.Background(), u.ID, f)
	require.NoError(t, err)
	require.EqualValues(t, 5, n)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	err = w.svc.StreamJobs(ctx, scope, f, func(export.JobRow) error {
		calls++
		cancel() // the client went away after the first row
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 1, calls)
	require.Eventually(t, func() bool { return w.db.PublicSQL.Stats().InUse == 0 },
		2*time.Second, 10*time.Millisecond, "connection must be released")
}

func TestExportJobs_TagFilter(t *testing.T) {
	w := newWorld(t)
	u := testutil.User(t, w.db.Public)
	tm := testutil.Team(t, w.db.Public, u)
	gpu := w.teamRunner(t, u, tm, "gpu-runner", "gpu")
	plain := w.teamRunner(t, u, tm, "plain-runner")
	w.job(t, gpu, day0.Add(time.Hour))
	w.job(t, gpu, day0.Add(2*time.Hour))
	w.job(t, plain, day0.Add(3*time.Hour))

	rows := records(t, w.get(t, u, "/api/v1/export/jobs.csv?tag=gpu&"+window))
	require.Len(t, rows, 3)
	for _, row := range rows[1:] {
		require.Equal(t, "gpu-runner", row[3])
	}
	rows = records(t, w.get(t, u, "/api/v1/export/jobs.csv?"+window))
	require.Len(t, rows, 4)
}

func TestExportCostCSV_OneRowPerCurrencyPerGroup(t *testing.T) {
	w := newWorld(t)
	u := testutil.User(t, w.db.Public)
	tm := testutil.Team(t, w.db.Public, u)
	a := w.teamRunner(t, u, tm, "a")
	b := w.teamRunner(t, u, tm, "b")
	c := w.teamRunner(t, u, tm, "c") // no model: unpriced
	// Rates are per minute: 600 s at 1/min = 10.00 USD; 90 s at 2/min = 3.00 EUR.
	testutil.CostModel(t, w.db.Public, func(m *costmodel.CostModel) {
		m.Type, m.TeamID, m.RunnerID, m.Rate, m.Currency = costmodel.TypePerRunner, &tm.ID, &a.ID, decimal.NewFromInt(1), "USD"
	})
	testutil.CostModel(t, w.db.Public, func(m *costmodel.CostModel) {
		m.Type, m.TeamID, m.RunnerID, m.Rate, m.Currency = costmodel.TypePerRunner, &tm.ID, &b.ID, decimal.NewFromInt(2), "EUR"
	})
	w.job(t, a, day0.Add(time.Hour), func(j *job.Job) { j.Duration = 600 })
	w.job(t, b, day0.Add(2*time.Hour), func(j *job.Job) { j.Duration = 90 })
	w.job(t, c, day0.Add(3*time.Hour), func(j *job.Job) { j.Duration = 120 })

	rec := w.get(t, u, "/api/v1/export/cost_report.csv?group_by=team&"+window)
	require.Equal(t, "text/csv; charset=utf-8", rec.Header().Get("Content-Type"))
	require.Equal(t, `attachment; filename="cost-report-20260301-20260302.csv"`, rec.Header().Get("Content-Disposition"))
	rows := records(t, rec)
	tid := strconv.FormatUint(tm.ID, 10)
	require.Equal(t, [][]string{
		export.CostCSVHeader,
		{tid, tid, tm.Name, "EUR", "3.00", "3", "810", "1"},
		{tid, tid, tm.Name, "USD", "10.00", "3", "810", "1"},
	}, rows)

	// Per runner: the unpriced runner has one row with empty currency/amount.
	rows = records(t, w.get(t, u, "/api/v1/export/cost_report.csv?group_by=runner&"+window))
	byLabel := map[string][]string{}
	for _, row := range rows[1:] {
		byLabel[row[2]] = row
	}
	require.Len(t, rows, 4)
	require.Equal(t, []string{"USD", "10.00", "1", "600", "0"}, byLabel["a"][3:])
	require.Equal(t, []string{"EUR", "3.00", "1", "90", "0"}, byLabel["b"][3:])
	require.Equal(t, []string{"", "", "1", "120", "1"}, byLabel["c"][3:])

	rec = w.get(t, u, "/api/v1/export/cost_report.csv?group_by=bogus&"+window)
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
}
