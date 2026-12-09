package jobs

import (
	"context"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/models/team"
)

type store interface {
	Search(ctx context.Context, runnerIDs []uint64, a job.SearchArgs, p httpapi.Page) ([]job.Job, int64, error)
	Latest(ctx context.Context, runnerID uint64, limit int) ([]job.Job, error)
}

type access interface {
	RequireRunner(ctx context.Context, userID, runnerID uint64, min team.Role) error
}

type scoper interface {
	ScopeRunners(ctx context.Context, userID uint64, f report.Filter) ([]uint64, error)
}

// Service serves job searches within the caller's visibility.
type Service struct {
	repo   store
	access access
	scope  scoper
}

// NewService returns a Service.
func NewService(r store, a access, s scoper) *Service {
	return &Service{repo: r, access: a, scope: s}
}

// ListRunnerJobs searches the jobs of one runner the actor can see.
func (s *Service) ListRunnerJobs(ctx context.Context, actorID, runnerID uint64, a job.SearchArgs, p httpapi.Page) ([]job.Job, int64, error) {
	if err := s.access.RequireRunner(ctx, actorID, runnerID, team.RoleMember); err != nil {
		return nil, 0, err
	}
	return s.repo.Search(ctx, []uint64{runnerID}, a, p)
}

// LatestRunnerJobs returns the newest jobs of one runner the actor can see.
func (s *Service) LatestRunnerJobs(ctx context.Context, actorID, runnerID uint64, limit int) ([]job.Job, error) {
	if err := s.access.RequireRunner(ctx, actorID, runnerID, team.RoleMember); err != nil {
		return nil, err
	}
	return s.repo.Latest(ctx, runnerID, limit)
}

// SearchStatistics pages through the jobs matching f within the actor's scope.
// The window is [f.From, f.To) on created_at.
func (s *Service) SearchStatistics(ctx context.Context, actorID uint64, f report.Filter, p httpapi.Page) ([]job.Job, int64, error) {
	ids, err := s.scope.ScopeRunners(ctx, actorID, f)
	if err != nil {
		return nil, 0, err
	}
	if len(ids) == 0 {
		return []job.Job{}, 0, nil
	}
	from, to := f.From, f.To
	a := job.SearchArgs{
		Statuses: f.Statuses, Names: f.Names, Branches: f.Branches, ProjectIDs: f.ProjectIDs,
		CreatedFrom: &from, CreatedTo: &to,
	}
	return s.repo.Search(ctx, ids, a, p)
}
