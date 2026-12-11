//go:build integration && testauth

package reports_test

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
	reportsctl "github.com/florin-rada/grm-back/internal/controllers/reports"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/project"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/access"
	projectssvc "github.com/florin-rada/grm-back/internal/services/projects"
	reportssvc "github.com/florin-rada/grm-back/internal/services/reports"
	"github.com/florin-rada/grm-back/internal/services/users"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

// Fixed 3-day window; every job is created at noon of one of its days.
var (
	day0   = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	window = "from=2026-03-01T00:00:00Z&to=2026-03-04T00:00:00Z"
)

type world struct {
	h  http.Handler
	db *gorm.DB

	u, other     user.User
	teamA, teamB team.Team
	r1, r2, r4   runner.Runner // team A: r1 "alpha" [docker linux], r2 no description [docker], r4 untagged
	r3           runner.Runner // team B
	p1, p2       project.Project
}

func (w *world) job(t *testing.T, r runner.Runner, day int, status string, p *project.Project) {
	t.Helper()
	testutil.Job(t, w.db, r, func(j *job.Job) {
		j.Status = status
		j.CreatedAt = day0.AddDate(0, 0, day).Add(12 * time.Hour)
		if p != nil {
			id := p.ID
			j.ProjectID = &id
		}
	})
}

func newWorld(t *testing.T) *world {
	t.Helper()
	db := testutil.NewDB(t)
	usersSvc := users.NewService(users.NewRepository(db.Public))
	mw := auth.NewMiddleware(usersSvc, nil, config.Session{RevalidateInterval: time.Minute}, nil)
	acc := access.NewService(access.NewRepository(db.Public))
	repo := reportssvc.NewRepository(db.Public)
	svc := reportssvc.NewService(repo, acc, reportssvc.NewScoper(acc, repo),
		projectssvc.NewService(projectssvc.NewRepository(db.Public), acc))
	store := cookie.NewStore([]byte("test-secret-test-secret-test-secret"))
	store.Options(sessions.Options{Path: "/", MaxAge: int(time.Hour.Seconds()), HttpOnly: true})
	w := &world{db: db.Public}
	w.h = httpapi.NewRouter(httpapi.Deps{
		Config: &config.Config{}, Sessions: store, Auth: mw.RequireAuth(),
		Registrars: []httpapi.RouteRegistrar{auth.NewGitLabController(config.GitLab{}, nil, nil, nil, nil), reportsctl.New(svc)},
	})

	w.u, w.other = testutil.User(t, w.db), testutil.User(t, w.db)
	w.teamA, w.teamB = testutil.Team(t, w.db, w.u), testutil.Team(t, w.db, w.other)
	w.r1 = testutil.Runner(t, w.db, w.u, func(r *runner.Runner) { r.Description = "alpha"; r.Tags = []string{"docker", "linux"} })
	w.r2 = testutil.Runner(t, w.db, w.u, func(r *runner.Runner) { r.Description = ""; r.Tags = []string{"docker"} })
	w.r4 = testutil.Runner(t, w.db, w.u)
	w.r3 = testutil.Runner(t, w.db, w.other)
	for _, r := range []runner.Runner{w.r1, w.r2, w.r4} {
		testutil.Assign(t, w.db, w.teamA, r, false)
	}
	testutil.Assign(t, w.db, w.teamB, w.r3, false)
	w.p1, w.p2 = testutil.Project(t, w.db), testutil.Project(t, w.db)

	w.job(t, w.r1, 0, "success", nil)
	w.job(t, w.r1, 0, "success", nil)
	w.job(t, w.r1, 1, "failed", &w.p1)
	w.job(t, w.r1, 2, "success", nil)
	w.job(t, w.r2, 1, "success", &w.p1)
	w.job(t, w.r2, 2, "failed", nil)
	w.job(t, w.r4, 2, "success", nil)
	w.job(t, w.r3, 0, "success", &w.p1) // not visible to w.u
	w.job(t, w.r3, 1, "success", &w.p2) // p2 only on a foreign runner
	return w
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

func itoa(n uint64) string { return strconv.FormatUint(n, 10) }

func counts(pts []reportssvc.SeriesPoint) []int64 {
	out := make([]int64, 0, len(pts))
	for _, p := range pts {
		out = append(out, p.JobCount)
	}
	return out
}

func TestRunnerReport_TotalsAndDenseSeries(t *testing.T) {
	w := newWorld(t)
	rec := w.get(t, w.u, "/api/v1/reports/runners/"+itoa(w.r1.ID)+"?"+window)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out reportssvc.RunnerReport
	decode(t, rec, &out)
	require.Equal(t, w.r1.ID, out.Runner.ID)
	require.EqualValues(t, 4, out.Totals.JobCount)
	require.EqualValues(t, 3, out.Totals.StatusCounts["success"])
	require.EqualValues(t, 1, out.Totals.StatusCounts["failed"])
	require.InDelta(t, 0.25, out.Totals.FailureRate, 1e-9)
	require.Equal(t, []int64{2, 1, 1}, counts(out.Series))
	require.Equal(t, day0, out.Series[0].BucketStart)

	// Filters still apply: a status filter that matches nothing keeps the dense series.
	rec = w.get(t, w.u, "/api/v1/reports/runners/"+itoa(w.r1.ID)+"?"+window+"&status=canceled")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	decode(t, rec, &out)
	require.EqualValues(t, 0, out.Totals.JobCount)
	require.Equal(t, []int64{0, 0, 0}, counts(out.Series))
}

func TestTeamReport_ByRunnerSorted(t *testing.T) {
	w := newWorld(t)
	rec := w.get(t, w.u, "/api/v1/reports/teams/"+itoa(w.teamA.ID)+"?"+window)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out reportssvc.TeamReport
	decode(t, rec, &out)
	require.Equal(t, w.teamA.ID, out.Team.ID)
	require.EqualValues(t, 7, out.Totals.JobCount)
	require.Equal(t, []int64{2, 2, 3}, counts(out.Series))
	require.Len(t, out.ByRunner, 3)
	require.Equal(t, w.r1.ID, out.ByRunner[0].ID)
	require.Equal(t, "alpha", out.ByRunner[0].Label)
	require.EqualValues(t, 4, out.ByRunner[0].Stats.JobCount)
	require.Equal(t, w.r2.ID, out.ByRunner[1].ID)
	require.Equal(t, "runner #"+strconv.FormatInt(w.r2.GitlabRunnerID, 10), out.ByRunner[1].Label)
	require.Equal(t, itoa(w.r2.ID), out.ByRunner[1].Key)
	require.Equal(t, w.r4.ID, out.ByRunner[2].ID)
}

func TestProjectReport_OnlyVisibleRunners(t *testing.T) {
	w := newWorld(t)
	rec := w.get(t, w.u, "/api/v1/reports/projects/"+itoa(w.p1.ID)+"?"+window)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out reportssvc.ProjectReport
	decode(t, rec, &out)
	require.Equal(t, w.p1.ID, out.Project.ID)
	require.EqualValues(t, 2, out.Totals.JobCount, "r3's job on p1 is not visible")
	require.Equal(t, []int64{0, 2, 0}, counts(out.Series))
	require.Len(t, out.ByRunner, 2)
	require.Equal(t, w.r1.ID, out.ByRunner[0].ID)
	require.Equal(t, w.r2.ID, out.ByRunner[1].ID)

	// Outside the window the project is still visible: zero totals, dense series.
	rec = w.get(t, w.u, "/api/v1/reports/projects/"+itoa(w.p1.ID)+"?from=2026-01-01T00:00:00Z&to=2026-01-04T00:00:00Z")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	decode(t, rec, &out)
	require.EqualValues(t, 0, out.Totals.JobCount)
	require.Equal(t, []int64{0, 0, 0}, counts(out.Series))
	require.NotNil(t, out.ByRunner)
	require.Empty(t, out.ByRunner)
}

func TestTagsReport_JobCountedPerTag_Untagged(t *testing.T) {
	w := newWorld(t)
	rec := w.get(t, w.u, "/api/v1/reports/tags?"+window)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out reportssvc.TagsReport
	decode(t, rec, &out)
	got := map[string]int64{}
	keys := []string{}
	for _, b := range out.ByTag {
		got[b.Key] = b.Stats.JobCount
		keys = append(keys, b.Key)
	}
	require.Equal(t, map[string]int64{"docker": 6, "linux": 4, "(untagged)": 1}, got)
	require.Equal(t, []string{"docker", "linux", "(untagged)"}, keys, "sorted by job_count desc")

	rec = w.get(t, w.u, "/api/v1/reports/tags?"+window+"&tag=linux")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	decode(t, rec, &out)
	require.Len(t, out.ByTag, 2) // r1's jobs count under both of its tags
}

func TestSummary(t *testing.T) {
	w := newWorld(t)
	rec := w.get(t, w.u, "/api/v1/reports/summary?"+window)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out reportssvc.SummaryReport
	decode(t, rec, &out)
	require.Equal(t, 3, out.RunnerCount)
	require.EqualValues(t, 7, out.Totals.JobCount)
	require.Equal(t, map[string]int64{"success": 5, "failed": 2}, out.ByStatus)
	require.Equal(t, []int64{2, 2, 3}, counts(out.Series))
}

func TestSummary_NoRunners(t *testing.T) {
	w := newWorld(t)
	lonely := testutil.User(t, w.db)
	rec := w.get(t, lonely, "/api/v1/reports/summary?"+window)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out reportssvc.SummaryReport
	decode(t, rec, &out)
	require.Equal(t, 0, out.RunnerCount)
	require.EqualValues(t, 0, out.Totals.JobCount)
	require.Equal(t, []int64{0, 0, 0}, counts(out.Series))
	require.NotNil(t, out.ByStatus)
	require.Empty(t, out.ByStatus)

	rec = w.get(t, lonely, "/api/v1/reports/tags?"+window)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"by_tag":[]`)
}

func TestReports_Foreign404(t *testing.T) {
	w := newWorld(t)
	for _, path := range []string{
		"/api/v1/reports/teams/" + itoa(w.teamB.ID),
		"/api/v1/reports/runners/" + itoa(w.r3.ID),
		"/api/v1/reports/projects/" + itoa(w.p2.ID),
	} {
		rec := w.get(t, w.u, path+"?"+window)
		require.Equal(t, http.StatusNotFound, rec.Code, path+" "+rec.Body.String())
	}
}
