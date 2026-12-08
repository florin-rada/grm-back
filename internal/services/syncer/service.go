package syncer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	gl "gitlab.com/gitlab-org/api/client-go/v2"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/gitlabx"
	"github.com/florin-rada/grm-back/internal/models/runner"
)

// ClientProvider builds a GitLab client for a user and returns the instance
// URL it talks to. gitlabx.ClientFactory implements it.
type ClientProvider interface {
	ForUser(ctx context.Context, userID uint64) (*gl.Client, string, error)
}

// RunSummary counts what one SyncAll run did.
type RunSummary struct{ Runners, Succeeded, Failed, JobsUpserted, GapsLogged int }

// Service synchronizes runners from GitLab (ADR-0014).
type Service struct {
	repo    *Repository
	clients ClientProvider
	fr      FailureReporter
	cfg     config.Sync
	now     func() time.Time
	log     *slog.Logger
}

// NewService returns a Service. A nil now means time.Now, a nil log slog.Default.
func NewService(repo *Repository, clients ClientProvider, fr FailureReporter, cfg config.Sync, now func() time.Time, log *slog.Logger) *Service {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{repo: repo, clients: clients, fr: fr, cfg: cfg, now: now, log: log}
}

// SyncAll syncs every runner with sync_active = 1. An error on one runner
// never stops the others; it is returned only when listing the runners fails.
func (s *Service) SyncAll(ctx context.Context) (RunSummary, error) {
	runners, err := s.repo.RunnersToSync(ctx)
	if err != nil {
		return RunSummary{}, fmt.Errorf("list runners to sync: %w", err)
	}

	var (
		mu  sync.Mutex
		sum = RunSummary{Runners: len(runners)}
	)
	record := func(ctx context.Context, r runner.Runner, jobs int, gap bool, err error) {
		mu.Lock()
		if err == nil {
			sum.Succeeded++
			sum.JobsUpserted += jobs
		} else {
			sum.Failed++
		}
		if gap {
			sum.GapsLogged++
		}
		mu.Unlock()
		s.report(ctx, r, err)
	}

	byUser := map[uint64][]runner.Runner{}
	var userIDs []uint64
	for _, rt := range runners {
		if rt.SyncUserID == nil {
			record(ctx, rt.Runner, 0, false, errNoSyncUser)
			continue
		}
		id := *rt.SyncUserID
		if _, ok := byUser[id]; !ok {
			userIDs = append(userIDs, id)
		}
		byUser[id] = append(byUser[id], rt.Runner)
	}
	sort.Slice(userIDs, func(i, j int) bool { return userIDs[i] < userIDs[j] })

	var g errgroup.Group
	g.SetLimit(max(s.cfg.Concurrency, 1))
	for _, uid := range userIDs {
		c, inst, err := s.clients.ForUser(ctx, uid)
		for _, r := range byUser[uid] {
			if err != nil {
				record(ctx, r, 0, false, err)
				continue
			}
			g.Go(func() error {
				jobs, gap, err := s.syncRunnerSafe(ctx, c, inst, r)
				record(ctx, r, jobs, gap, err)
				return nil // never stop the others
			})
		}
	}
	_ = g.Wait()
	return sum, nil
}

var errNoSyncUser = errors.New("runner has no sync user")

// report tells the FailureReporter how the runner's sync ended. A reporter
// error is logged only. Nothing is reported when ctx is done: a shutdown is not
// a failure of the runner.
func (s *Service) report(ctx context.Context, r runner.Runner, err error) {
	defer func() { // a misbehaving reporter must not crash the synchronizer
		if p := recover(); p != nil {
			s.log.Error("failure reporter panicked", "runner_id", r.ID, "panic", fmt.Sprint(p))
		}
	}()
	if err == nil {
		if rerr := s.fr.RunnerSyncSucceeded(ctx, r.ID); rerr != nil {
			s.log.Error("report runner sync success", "runner_id", r.ID, "error", rerr)
		}
		return
	}
	if ctx.Err() != nil {
		return
	}
	var reason string
	if errors.Is(err, errNoSyncUser) {
		reason = ReasonNoSyncUser
	} else {
		reason = failureReason(err)
	}
	s.log.Warn("runner sync failed", "runner_id", r.ID, "gitlab_runner_id", r.GitlabRunnerID, "reason", reason, "error", err)
	if rerr := s.fr.RunnerSyncFailed(ctx, r.ID, reason); rerr != nil {
		s.log.Error("report runner sync failure", "runner_id", r.ID, "error", rerr)
	}
}

// syncRunnerSafe runs syncRunner with the per-runner timeout and turns a panic
// into an error, so one runner can never crash the process.
func (s *Service) syncRunnerSafe(ctx context.Context, c *gl.Client, inst string, r runner.Runner) (jobs int, gap bool, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic while syncing runner: %v", p)
		}
	}()
	rctx, cancel := context.WithTimeout(ctx, s.cfg.RunnerTimeout)
	defer cancel()
	return s.syncRunner(rctx, c, inst, r)
}

// SyncRunner syncs one runner with ADR-0014 steps 1-5 and returns the number of
// jobs written. A failed runner saves nothing, so its cursor does not move.
func (s *Service) SyncRunner(ctx context.Context, c *gl.Client, instanceURL string, r runner.Runner) (int, error) {
	n, _, err := s.syncRunner(ctx, c, instanceURL, r)
	return n, err
}

func (s *Service) syncRunner(ctx context.Context, c *gl.Client, instanceURL string, r runner.Runner) (int, bool, error) {
	if instanceURL != r.InstanceURL {
		return 0, false, errInstanceMismatch
	}

	// Step 1: runner attributes and tags.
	rd, resp, err := c.Runners.GetRunnerDetails(r.GitlabRunnerID, gl.WithContext(ctx))
	if err != nil {
		if isNotFound(err, resp) {
			return 0, false, fmt.Errorf("%w: %w", errRunnerNotFound, err)
		}
		return 0, false, fmt.Errorf("get runner details: %w", err)
	}
	now := s.now().UTC()
	rn := gitlabx.RunnerFromDetails(r.InstanceURL, rd)
	rn.ID, rn.MaxConcurrent = r.ID, r.MaxConcurrent
	rn.LastSyncedAt = &now

	// Step 2: walk the new jobs.
	limits := gitlabx.WalkLimits{MaxPages: s.cfg.MaxPagesPerRun}
	if r.LastJobID == nil {
		limits.Horizon = now.Add(-time.Duration(s.cfg.BackfillDays) * 24 * time.Hour)
	}
	walk, err := gitlabx.WalkNewJobs(ctx, c, r.GitlabRunnerID, r.LastJobID, limits)
	if err != nil {
		return 0, false, fmt.Errorf("walk runner jobs: %w", err)
	}
	gap := walk.HitPageCap
	if gap {
		s.log.Warn("sync gap", "runner_id", r.ID, "gitlab_runner_id", r.GitlabRunnerID,
			"pages", walk.Pages, "highest_job_id", walk.HighestID)
	}
	rn.LastJobID = walk.HighestID // nil keeps the stored cursor

	var b Batch
	b.Runner = rn
	pipeProject := map[int64]int64{} // gitlab pipeline id -> gitlab project id
	addJob := func(j *gl.Job, projectID int64) {
		jr := JobWithRefs{Job: gitlabx.JobFromGitlab(j), GitlabProjectID: projectID}
		if p, ok := gitlabx.ProjectFromJob(r.InstanceURL, j); ok {
			b.Projects = append(b.Projects, p)
			jr.GitlabProjectID = p.GitlabProjectID
		}
		if p, ok := gitlabx.PipelineFromJob(r.InstanceURL, j); ok {
			jr.GitlabPipelineID = p.GitlabPipelineID
			b.Pipelines = append(b.Pipelines, PipelineWithProject{Pipeline: p, GitlabProjectID: jr.GitlabProjectID})
			if jr.GitlabProjectID != 0 {
				pipeProject[p.GitlabPipelineID] = jr.GitlabProjectID
			}
		}
		b.Jobs = append(b.Jobs, jr)
	}
	for _, j := range walk.Jobs {
		addJob(j, 0)
	}

	// Step 3: refresh jobs that were not finished when last seen. They come
	// after the walked jobs, so the fresher copy wins on a duplicate id.
	open, err := s.repo.OpenJobs(ctx, r.ID, s.cfg.MaxOpenJobRefresh)
	if err != nil {
		return 0, false, fmt.Errorf("list open jobs: %w", err)
	}
	for _, oj := range open {
		j, resp, err := c.Jobs.GetJob(oj.GitlabProjectID, oj.GitlabJobID, gl.WithContext(ctx))
		if err != nil {
			if isNotFound(err, resp) {
				s.log.Info("open job not found on gitlab, skipped", "runner_id", r.ID,
					"gitlab_job_id", oj.GitlabJobID, "gitlab_project_id", oj.GitlabProjectID)
				continue
			}
			return 0, false, fmt.Errorf("refresh open job %d: %w", oj.GitlabJobID, err)
		}
		addJob(j, oj.GitlabProjectID)
	}

	// Step 4: full details for pipelines not stored yet, up to the cap. The rest
	// keep the fields embedded in their jobs.
	gids := make([]int64, 0, len(b.Pipelines))
	for _, p := range b.Pipelines {
		gids = append(gids, p.GitlabPipelineID)
	}
	unknown, err := s.repo.UnknownPipelineIDs(ctx, r.InstanceURL, gids)
	if err != nil {
		return 0, false, fmt.Errorf("find unknown pipelines: %w", err)
	}
	if len(unknown) > s.cfg.MaxNewPipelineFetch {
		unknown = unknown[:s.cfg.MaxNewPipelineFetch]
	}
	for _, pid := range unknown {
		projectID := pipeProject[pid]
		if projectID == 0 {
			continue
		}
		p, _, err := c.Pipelines.GetPipeline(projectID, pid, gl.WithContext(ctx))
		if err != nil {
			if gitlabx.IsAuthError(err) || ctx.Err() != nil {
				return 0, false, fmt.Errorf("get pipeline %d: %w", pid, err)
			}
			s.log.Warn("pipeline details unavailable, using the job's fields", "runner_id", r.ID,
				"gitlab_pipeline_id", pid, "error", err)
			continue
		}
		b.Pipelines = append(b.Pipelines, PipelineWithProject{
			Pipeline: gitlabx.PipelineFromGitlab(r.InstanceURL, p), GitlabProjectID: projectID,
		})
	}

	// Step 5: one transaction.
	if err := s.repo.SaveBatch(ctx, b); err != nil {
		return 0, false, fmt.Errorf("save sync batch: %w", err)
	}
	return len(b.Jobs), gap, nil
}

func isNotFound(err error, resp *gl.Response) bool {
	return errors.Is(err, gl.ErrNotFound) || (resp != nil && resp.StatusCode == http.StatusNotFound)
}
