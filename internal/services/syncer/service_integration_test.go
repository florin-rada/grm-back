//go:build integration

package syncer_test

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	gl "gitlab.com/gitlab-org/api/client-go/v2"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/crypto"
	"github.com/florin-rada/grm-back/internal/gitlabx"
	"github.com/florin-rada/grm-back/internal/gitlabx/gitlabtest"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/project"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/credentials"
	"github.com/florin-rada/grm-back/internal/services/syncer"
	"github.com/florin-rada/grm-back/internal/testutil"
)

type failure struct {
	RunnerID uint64
	Reason   string
}

// recReporter records what the service reports.
type recReporter struct {
	mu        sync.Mutex
	failed    []failure
	succeeded []uint64
}

func (r *recReporter) RunnerSyncFailed(_ context.Context, id uint64, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failed = append(r.failed, failure{id, reason})
	return nil
}

func (r *recReporter) RunnerSyncSucceeded(_ context.Context, id uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.succeeded = append(r.succeeded, id)
	return nil
}

// logCapture is a slog.Handler that keeps every record.
type logCapture struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (l *logCapture) Enabled(context.Context, slog.Level) bool { return true }
func (l *logCapture) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recs = append(l.recs, r.Clone())
	return nil
}
func (l *logCapture) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *logCapture) WithGroup(string) slog.Handler      { return l }

func (l *logCapture) find(level slog.Level, msg string) []slog.Record {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []slog.Record
	for _, r := range l.recs {
		if r.Level == level && r.Message == msg {
			out = append(out, r)
		}
	}
	return out
}

type env struct {
	db      *gorm.DB
	fake    *gitlabtest.Fake
	creds   *credentials.Repository
	factory *gitlabx.ClientFactory
	rep     *recReporter
	logs    *logCapture
	svc     *syncer.Service
}

func newEnv(t *testing.T, mut ...func(*config.Sync)) *env {
	t.Helper()
	tdb := testutil.NewDB(t)
	fake := gitlabtest.New(t)
	sealer, err := crypto.NewSealer(make([]byte, 32))
	require.NoError(t, err)
	creds := credentials.NewRepository(tdb.Private, sealer)
	factory := gitlabx.NewClientFactory(creds, gitlabx.OAuthConfig(config.GitLab{
		ClientID: "id", ClientSecret: "secret", TokenURL: fake.TokenURL(), AuthURL: fake.RootURL() + "/oauth/authorize",
	}), nil)
	cfg := config.Sync{
		Interval: time.Minute, BackfillDays: 30, MaxPagesPerRun: 50, MaxOpenJobRefresh: 100,
		MaxNewPipelineFetch: 100, Concurrency: 4, RunnerTimeout: time.Minute,
	}
	for _, m := range mut {
		m(&cfg)
	}
	rep, logs := &recReporter{}, &logCapture{}
	svc := syncer.NewService(syncer.NewRepository(tdb.Public), factory, rep, cfg, nil, slog.New(logs))
	return &env{db: tdb.Public, fake: fake, creds: creds, factory: factory, rep: rep, logs: logs, svc: svc}
}

// userWithPAT creates a user whose PAT is for the fake GitLab.
func (e *env) userWithPAT(t *testing.T) user.User {
	t.Helper()
	u := testutil.User(t, e.db)
	require.NoError(t, e.creds.SetPAT(context.Background(), u.ID, e.fake.URL(), fmt.Sprintf("glpat-test-%d", u.ID)))
	return u
}

// runnerFor creates a runner synced by u (nil: no sync user) and registers it on the fake.
func (e *env) runnerFor(t *testing.T, u *user.User, mut ...func(*runner.Runner)) runner.Runner {
	t.Helper()
	owner := testutil.User(t, e.db)
	r := testutil.Runner(t, e.db, owner, func(r *runner.Runner) {
		r.InstanceURL = e.fake.URL()
		if u != nil {
			id := u.ID
			r.SyncUserID = &id
		}
		for _, m := range mut {
			m(r)
		}
	})
	e.fake.AddRunner(gl.RunnerDetails{ID: r.GitlabRunnerID, Description: "from gitlab", Active: true, Online: true, Status: "online", TagList: []string{"docker"}})
	return r
}

func (e *env) reload(t *testing.T, id uint64) runner.Runner {
	t.Helper()
	var r runner.Runner
	require.NoError(t, e.db.First(&r, id).Error)
	return r
}

func (e *env) jobsOf(t *testing.T, runnerID uint64) map[int64]job.Job {
	t.Helper()
	var rows []job.Job
	require.NoError(t, e.db.Where("runner_id = ?", runnerID).Find(&rows).Error)
	out := map[int64]job.Job{}
	for _, j := range rows {
		out[j.GitlabJobID] = j
	}
	return out
}

func (e *env) runnerJobRequests(rn runner.Runner) int {
	path := fmt.Sprintf("/api/v4/runners/%d/jobs", rn.GitlabRunnerID)
	n := 0
	for _, r := range e.fake.Requests() {
		if r.URL.Path == path {
			n++
		}
	}
	return n
}

func glJob(id int64, status string, created time.Time) gl.Job {
	return gl.Job{
		ID: id, Name: "build", Stage: "test", Status: status, Ref: "main", CreatedAt: &created,
		Project:  &gl.Project{ID: 10, Name: "p", PathWithNamespace: "g/p", WebURL: "https://gitlab.example.com/g/p"},
		Pipeline: gl.JobPipeline{ID: 700 + id, ProjectID: 10, Ref: "main", Status: status},
	}
}

func (e *env) syncOne(t *testing.T, u user.User, rn runner.Runner) (int, error) {
	t.Helper()
	c, inst, err := e.factory.ForUser(context.Background(), u.ID)
	require.NoError(t, err)
	return e.svc.SyncRunner(context.Background(), c, inst, rn)
}

func TestSyncRunner_FirstSync_BackfillsWithinHorizon(t *testing.T) {
	e := newEnv(t)
	u := e.userWithPAT(t)
	rn := e.runnerFor(t, &u)
	now := time.Now().UTC()
	e.fake.AddRunnerJobs(rn.GitlabRunnerID, []gl.Job{
		glJob(1, "success", now.Add(-40*24*time.Hour)), // before the horizon
		glJob(2, "success", now.Add(-10*24*time.Hour)),
		glJob(3, "failed", now.Add(-time.Hour)),
	})

	n, err := e.syncOne(t, u, rn)
	require.NoError(t, err)
	require.Equal(t, 2, n)

	jobs := e.jobsOf(t, rn.ID)
	require.Len(t, jobs, 2)
	require.Contains(t, jobs, int64(2))
	require.Contains(t, jobs, int64(3))
	require.NotNil(t, jobs[3].ProjectID)
	require.NotNil(t, jobs[3].PipelineID)

	got := e.reload(t, rn.ID)
	require.NotNil(t, got.LastJobID)
	require.Equal(t, int64(3), *got.LastJobID)
	require.NotNil(t, got.LastSyncedAt)
	require.Equal(t, "from gitlab", got.Description)
	var tags []runner.Tag
	require.NoError(t, e.db.Where("runner_id = ?", rn.ID).Find(&tags).Error)
	require.Len(t, tags, 1)
	require.Equal(t, "docker", tags[0].Tag)
}

func TestSyncRunner_SecondRun_OnlyNewJobs(t *testing.T) {
	e := newEnv(t)
	u := e.userWithPAT(t)
	rn := e.runnerFor(t, &u)
	now := time.Now().UTC()
	e.fake.AddRunnerJobs(rn.GitlabRunnerID, []gl.Job{
		glJob(1, "success", now.Add(-3*time.Hour)),
		glJob(2, "success", now.Add(-2*time.Hour)),
	})
	_, err := e.syncOne(t, u, rn)
	require.NoError(t, err)
	require.Equal(t, 1, e.runnerJobRequests(rn))

	e.fake.AddRunnerJobs(rn.GitlabRunnerID, []gl.Job{glJob(3, "success", now)})
	n, err := e.syncOne(t, u, e.reload(t, rn.ID))
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, 2, e.runnerJobRequests(rn), "the second run fetches exactly one page")

	require.Len(t, e.jobsOf(t, rn.ID), 3)
	got := e.reload(t, rn.ID)
	require.EqualValues(t, 3, *got.LastJobID)

	// A run with nothing new keeps the cursor.
	n, err = e.syncOne(t, u, got)
	require.NoError(t, err)
	require.Equal(t, 0, n)
	require.EqualValues(t, 3, *e.reload(t, rn.ID).LastJobID)
}

func TestSync_RefreshesOpenJobs(t *testing.T) {
	e := newEnv(t)
	u := e.userWithPAT(t)
	last := int64(5)
	rn := e.runnerFor(t, &u, func(r *runner.Runner) { r.LastJobID = &last })
	p := testutil.Project(t, e.db, func(p *project.Project) { p.InstanceURL = e.fake.URL() })
	stored := testutil.Job(t, e.db, rn, func(j *job.Job) {
		j.GitlabJobID, j.Status, j.ProjectID = 5, "running", &p.ID
	})
	// A second open job that GitLab no longer knows: skipped, not a failure.
	gone := testutil.Job(t, e.db, rn, func(j *job.Job) {
		j.GitlabJobID, j.Status, j.ProjectID = 4, "running", &p.ID
	})

	finished := time.Now().UTC().Truncate(time.Second)
	done := glJob(5, "success", stored.CreatedAt)
	done.FinishedAt = &finished
	done.Duration = 42
	e.fake.SetJob(p.GitlabProjectID, 5, done)

	n, err := e.syncOne(t, u, rn)
	require.NoError(t, err)
	require.Equal(t, 1, n)

	var got job.Job
	require.NoError(t, e.db.First(&got, stored.ID).Error)
	require.Equal(t, "success", got.Status)
	require.NotNil(t, got.FinishedAt)
	require.EqualValues(t, 42, got.Duration)
	require.Equal(t, stored.RunnerID, got.RunnerID)

	var still job.Job
	require.NoError(t, e.db.First(&still, gone.ID).Error)
	require.Equal(t, "running", still.Status)
	require.NotEmpty(t, e.logs.find(slog.LevelInfo, "open job not found on gitlab, skipped"))
}

func TestSync_PageCapSetsCursorAndLogsGap(t *testing.T) {
	e := newEnv(t, func(c *config.Sync) { c.MaxPagesPerRun = 2 })
	u := e.userWithPAT(t)
	rn := e.runnerFor(t, &u)
	now := time.Now().UTC()
	var jobs []gl.Job
	for id := int64(1); id <= 250; id++ {
		j := glJob(id, "success", now.Add(-time.Duration(300-id)*time.Minute))
		j.Project, j.Pipeline = nil, gl.JobPipeline{}
		jobs = append(jobs, j)
	}
	e.fake.AddRunnerJobs(rn.GitlabRunnerID, jobs)

	sum, err := e.svc.SyncAll(context.Background())
	require.NoError(t, err)
	require.Equal(t, syncer.RunSummary{Runners: 1, Succeeded: 1, JobsUpserted: 200, GapsLogged: 1}, sum)

	gaps := e.logs.find(slog.LevelWarn, "sync gap")
	require.Len(t, gaps, 1)
	var attrs []string
	gaps[0].Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, a.Key+"="+a.Value.String())
		return true
	})
	require.Contains(t, strings.Join(attrs, " "), fmt.Sprintf("runner_id=%d", rn.ID))
	require.Contains(t, strings.Join(attrs, " "), "pages=2")

	require.Len(t, e.jobsOf(t, rn.ID), 200)
	require.EqualValues(t, 250, *e.reload(t, rn.ID).LastJobID)
	before := e.runnerJobRequests(rn)

	// The next run doesn't read the skipped pages again.
	sum, err = e.svc.SyncAll(context.Background())
	require.NoError(t, err)
	require.Equal(t, 0, sum.GapsLogged)
	require.Equal(t, before+1, e.runnerJobRequests(rn))
}

func TestSyncAll_NoSyncUser_ReportsFailure(t *testing.T) {
	e := newEnv(t)
	rn := e.runnerFor(t, nil)

	sum, err := e.svc.SyncAll(context.Background())
	require.NoError(t, err)
	require.Equal(t, syncer.RunSummary{Runners: 1, Failed: 1}, sum)
	require.Equal(t, []failure{{rn.ID, "no sync user"}}, e.rep.failed)
	require.Empty(t, e.rep.succeeded)
}

func TestSyncAll_NoCredentials_ReportsFailureForEveryRunnerOfTheUser(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db) // no credentials stored
	a, b := e.runnerFor(t, &u), e.runnerFor(t, &u)

	sum, err := e.svc.SyncAll(context.Background())
	require.NoError(t, err)
	require.Equal(t, 2, sum.Failed)
	require.ElementsMatch(t, []failure{{a.ID, "no gitlab credentials"}, {b.ID, "no gitlab credentials"}}, e.rep.failed)
}

func TestSyncAll_OneUserUnauthorized_OthersContinue(t *testing.T) {
	e := newEnv(t)
	bad, good := e.userWithPAT(t), e.userWithPAT(t)
	badRunner, goodRunner := e.runnerFor(t, &bad), e.runnerFor(t, &good)
	now := time.Now().UTC()
	e.fake.AddRunnerJobs(badRunner.GitlabRunnerID, []gl.Job{glJob(1, "success", now)})
	e.fake.AddRunnerJobs(goodRunner.GitlabRunnerID, []gl.Job{glJob(2, "success", now)})
	e.fake.FailNext(fmt.Sprintf("/runners/%d", badRunner.GitlabRunnerID), 401)

	sum, err := e.svc.SyncAll(context.Background())
	require.NoError(t, err)
	require.Equal(t, syncer.RunSummary{Runners: 2, Succeeded: 1, Failed: 1, JobsUpserted: 1}, sum)
	require.Equal(t, []failure{{badRunner.ID, "gitlab unauthorized"}}, e.rep.failed)
	require.Equal(t, []uint64{goodRunner.ID}, e.rep.succeeded)

	require.Nil(t, e.reload(t, badRunner.ID).LastJobID, "a failed runner's cursor doesn't move")
	require.Empty(t, e.jobsOf(t, badRunner.ID))
	require.EqualValues(t, 2, *e.reload(t, goodRunner.ID).LastJobID)
}

func TestSyncAll_RunnerNotFoundOnGitlab(t *testing.T) {
	e := newEnv(t)
	u := e.userWithPAT(t)
	rn := e.runnerFor(t, &u)
	// Point the row at a GitLab runner id the fake doesn't know.
	require.NoError(t, e.db.Model(&runner.Runner{}).Where("id = ?", rn.ID).Update("gitlab_runner_id", 987655).Error)

	_, err := e.svc.SyncAll(context.Background())
	require.NoError(t, err)
	require.Equal(t, []failure{{rn.ID, "runner not found on gitlab"}}, e.rep.failed)
}

func TestSyncRunner_InstanceMismatch(t *testing.T) {
	e := newEnv(t)
	u := e.userWithPAT(t)
	rn := e.runnerFor(t, &u, func(r *runner.Runner) { r.InstanceURL = "https://other.example.com/api/v4" })

	sum, err := e.svc.SyncAll(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, sum.Failed)
	require.Equal(t, []failure{{rn.ID, "instance mismatch"}}, e.rep.failed)
	for _, r := range e.fake.Requests() {
		require.NotContains(t, r.URL.Path, "/runners/", "no GitLab call is made on a mismatch")
	}
}
