//go:build integration && testauth

package dashboard_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/controllers/auth"
	dashctl "github.com/florin-rada/grm-back/internal/controllers/dashboard"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/costmodel"
	"github.com/florin-rada/grm-back/internal/models/insight"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/access"
	"github.com/florin-rada/grm-back/internal/services/cost"
	"github.com/florin-rada/grm-back/internal/services/dashboard"
	insightssvc "github.com/florin-rada/grm-back/internal/services/insights"
	"github.com/florin-rada/grm-back/internal/services/reports"
	"github.com/florin-rada/grm-back/internal/services/users"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

type world struct {
	h  http.Handler
	db *gorm.DB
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
	svc := dashboard.NewService(scoper, rrepo, dashboard.NewRepository(db.Public), calc, insightssvc.NewRepository(db.Public))
	store := cookie.NewStore([]byte("test-secret-test-secret-test-secret"))
	store.Options(sessions.Options{Path: "/", MaxAge: int(time.Hour.Seconds()), HttpOnly: true})
	return &world{
		db: db.Public,
		h: httpapi.NewRouter(httpapi.Deps{
			Config: &config.Config{}, Sessions: store, Auth: mw.RequireAuth(),
			Registrars: []httpapi.RouteRegistrar{dashctl.New(svc)},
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

func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env), rec.Body.String())
	require.NoError(t, json.Unmarshal(env.Data, v), rec.Body.String())
}

func (w *world) job(t *testing.T, r runner.Runner, status string, at time.Time, dur float64) job.Job {
	t.Helper()
	return testutil.Job(t, w.db, r, func(j *job.Job) { j.Status, j.CreatedAt, j.Duration = status, at, dur })
}

func TestOverview_Counts(t *testing.T) {
	w := newWorld(t)
	u, other := testutil.User(t, w.db), testutil.User(t, w.db)
	tm := testutil.Team(t, w.db, u)
	otherTeam := testutil.Team(t, w.db, other)
	r1 := testutil.Runner(t, w.db, u)
	r2 := testutil.Runner(t, w.db, u)
	r3 := testutil.Runner(t, w.db, u, func(r *runner.Runner) { r.Paused = true })
	r4 := testutil.Runner(t, w.db, u, func(r *runner.Runner) { r.Online = false })
	foreign := testutil.Runner(t, w.db, other)
	for _, r := range []runner.Runner{r1, r2, r3, r4} {
		testutil.Assign(t, w.db, tm, r, false)
	}
	testutil.Assign(t, w.db, otherTeam, foreign, false)
	testutil.CostModel(t, w.db, func(m *costmodel.CostModel) {
		m.Type, m.TeamID, m.Rate, m.Currency = costmodel.TypePerTeam, &tm.ID, decimal.NewFromInt(1), "USD"
	})
	testutil.Insight(t, w.db, r1)
	testutil.Insight(t, w.db, r2, func(in *insight.Insight) { in.Severity = insight.SeverityCritical })
	testutil.Insight(t, w.db, foreign)

	now := time.Now().UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	ancient := now.AddDate(0, 0, -30)
	// Only the two "success" jobs below have a duration, so cost_today does
	// not depend on the time of day the test runs.
	w.job(t, r1, "running", ancient, 0) // current state, regardless of age
	w.job(t, r2, "running", now.Add(-time.Minute), 0)
	w.job(t, r3, "pending", now.Add(-time.Minute), 0)
	w.job(t, foreign, "running", now.Add(-time.Minute), 0)
	w.job(t, foreign, "failed", now.Add(-time.Minute), 0)
	w.job(t, r1, "failed", now.Add(-2*time.Hour), 0)
	w.job(t, r1, "failed", now.Add(-23*time.Hour), 0)
	w.job(t, r2, "failed", now.Add(-25*time.Hour), 0)
	for i := 0; i < 10; i++ { // old failures: push the list past its limit of 10
		w.job(t, r2, "failed", ancient.Add(time.Duration(i)*time.Hour), 0)
	}
	// Cost: one 10 min job today (10.00 USD); yesterday's job is excluded.
	w.job(t, r1, "success", midnight, 600)
	w.job(t, r1, "success", midnight.Add(-time.Hour), 600)

	rec := w.get(t, u, "/api/v1/dashboard/overview")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out dashboard.Overview
	decode(t, rec, &out)
	require.Equal(t, 4, out.TotalRunners)
	require.Equal(t, 2, out.ActiveRunners)
	require.EqualValues(t, 2, out.RunningJobs)
	require.EqualValues(t, 1, out.PendingJobs)
	require.EqualValues(t, 2, out.Failures24h)
	require.Len(t, out.RecentFailures, 10)
	for i := 1; i < len(out.RecentFailures); i++ {
		require.False(t, out.RecentFailures[i].CreatedAt.After(out.RecentFailures[i-1].CreatedAt))
	}
	require.Equal(t, now.Add(-2*time.Hour).Truncate(time.Millisecond), out.RecentFailures[0].CreatedAt.UTC())
	require.Len(t, out.CostToday, 1)
	require.Equal(t, "USD", out.CostToday[0].Currency)
	require.Equal(t, "10.00", out.CostToday[0].Amount.StringFixed(2))
	require.Equal(t, map[string]int64{"info": 0, "warning": 1, "critical": 1}, out.OpenInsights)

	// A team filter scopes the same way.
	rec = w.get(t, u, "/api/v1/dashboard/overview?team_id="+itoa(tm.ID)+"&runner_id="+itoa(r1.ID))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var filtered dashboard.Overview
	decode(t, rec, &filtered)
	require.Equal(t, 1, filtered.TotalRunners)
}

func TestOverview_NoRunners(t *testing.T) {
	w := newWorld(t)
	lonely := testutil.User(t, w.db)
	rec := w.get(t, lonely, "/api/v1/dashboard/overview")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	body := rec.Body.String()
	require.Contains(t, body, `"recent_failures":[]`)
	require.Contains(t, body, `"cost_today":[]`)
	var out dashboard.Overview
	decode(t, rec, &out)
	require.Zero(t, out.TotalRunners)
	require.Zero(t, out.ActiveRunners)
	require.Zero(t, out.RunningJobs+out.PendingJobs+out.Failures24h)
	require.Equal(t, map[string]int64{"info": 0, "warning": 0, "critical": 0}, out.OpenInsights)

	rec = w.get(t, lonely, "/api/v1/dashboard/runner_utilization")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"runners":[]`)
}

func TestOverview_ForeignRunnerFilter404(t *testing.T) {
	w := newWorld(t)
	u, other := testutil.User(t, w.db), testutil.User(t, w.db)
	otherTeam := testutil.Team(t, w.db, other)
	foreign := testutil.Runner(t, w.db, other)
	testutil.Assign(t, w.db, otherTeam, foreign, false)
	for _, path := range []string{
		"/api/v1/dashboard/overview?runner_id=" + itoa(foreign.ID),
		"/api/v1/dashboard/overview?team_id=" + itoa(otherTeam.ID),
		"/api/v1/dashboard/runner_utilization?runner_id=" + itoa(foreign.ID),
	} {
		rec := w.get(t, u, path)
		require.Equal(t, http.StatusNotFound, rec.Code, path+" "+rec.Body.String())
	}
}

const utilWindow = "from=2026-03-01T00:00:00Z&to=2026-03-02T00:00:00Z"

var day0 = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

type utilResp struct {
	WindowSeconds float64 `json:"window_seconds"`
	Runners       []dashboard.Utilization
}

func TestUtilization_Basic(t *testing.T) {
	w := newWorld(t)
	u := testutil.User(t, w.db)
	tm := testutil.Team(t, w.db, u)
	r := testutil.Runner(t, w.db, u, func(r *runner.Runner) { r.MaxConcurrent = 2; r.Description = "alpha" })
	testutil.Assign(t, w.db, tm, r, false)
	w.job(t, r, "success", day0.Add(time.Hour), 7200)
	w.job(t, r, "failed", day0.Add(5*time.Hour), 7200)
	w.job(t, r, "success", day0.Add(-time.Hour), 7200) // outside the window

	rec := w.get(t, u, "/api/v1/dashboard/runner_utilization?"+utilWindow)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out utilResp
	decode(t, rec, &out)
	require.InDelta(t, 86400, out.WindowSeconds, 1e-9)
	require.Len(t, out.Runners, 1)
	got := out.Runners[0]
	require.Equal(t, r.ID, got.RunnerID)
	require.Equal(t, "alpha", got.Description)
	require.EqualValues(t, 2, got.MaxConcurrent)
	require.InDelta(t, 14400, got.BusySeconds, 1e-9)
	require.InDelta(t, 172800, got.CapacitySeconds, 1e-9)
	require.InDelta(t, 8.3, got.UtilizationPct, 1e-9)
}

func TestUtilization_ZeroConcurrentAndCap(t *testing.T) {
	w := newWorld(t)
	u := testutil.User(t, w.db)
	tm := testutil.Team(t, w.db, u)
	idle := testutil.Runner(t, w.db, u, func(r *runner.Runner) { r.MaxConcurrent = 4 })
	half := testutil.Runner(t, w.db, u, func(r *runner.Runner) { r.MaxConcurrent = 0 })
	over := testutil.Runner(t, w.db, u, func(r *runner.Runner) { r.MaxConcurrent = 1 })
	for _, r := range []runner.Runner{idle, half, over} {
		testutil.Assign(t, w.db, tm, r, false)
	}
	w.job(t, half, "success", day0.Add(time.Hour), 43200)
	w.job(t, over, "success", day0.Add(time.Hour), 80000)
	w.job(t, over, "success", day0.Add(2*time.Hour), 80000)

	rec := w.get(t, u, "/api/v1/dashboard/runner_utilization?"+utilWindow)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out utilResp
	decode(t, rec, &out)
	require.Len(t, out.Runners, 3)
	require.Equal(t, over.ID, out.Runners[0].RunnerID)
	require.InDelta(t, 100, out.Runners[0].UtilizationPct, 1e-9)
	require.Equal(t, half.ID, out.Runners[1].RunnerID)
	require.InDelta(t, 86400, out.Runners[1].CapacitySeconds, 1e-9, "max_concurrent 0 counts as 1")
	require.InDelta(t, 50, out.Runners[1].UtilizationPct, 1e-9)
	require.Equal(t, idle.ID, out.Runners[2].RunnerID)
	require.Zero(t, out.Runners[2].UtilizationPct)
}

func itoa(n uint64) string { return strconv.FormatUint(n, 10) }
