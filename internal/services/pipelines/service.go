package pipelines

import (
	"context"
	"time"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/pipeline"
	"github.com/florin-rada/grm-back/internal/models/project"
	"github.com/florin-rada/grm-back/internal/models/team"
)

type store interface {
	ListForRunner(ctx context.Context, runnerID uint64, status, ref string, from, to *time.Time, p httpapi.Page) ([]pipeline.Pipeline, int64, error)
	Get(ctx context.Context, id uint64) (pipeline.Pipeline, error)
	JobsOnRunners(ctx context.Context, pipelineID uint64, runnerIDs []uint64) ([]job.Job, error)
	Project(ctx context.Context, id uint64) (project.Project, error)
}

type access interface {
	RequireRunner(ctx context.Context, userID, runnerID uint64, min team.Role) error
	VisibleRunnerIDs(ctx context.Context, userID uint64) ([]uint64, error)
}

// PipelineDetail is a pipeline with its project and the jobs the viewer may see.
type PipelineDetail struct {
	Pipeline pipeline.Pipeline `json:"pipeline"`
	Project  *project.Project  `json:"project"`
	Jobs     []job.Job         `json:"jobs"`
}

// Service serves pipelines within the caller's visibility.
type Service struct {
	repo   store
	access access
}

// NewService returns a Service.
func NewService(r store, a access) *Service { return &Service{repo: r, access: a} }

// ListForRunner lists the pipelines with a job on one runner the actor can see.
func (s *Service) ListForRunner(ctx context.Context, actorID, runnerID uint64, status, ref string, from, to *time.Time, p httpapi.Page) ([]pipeline.Pipeline, int64, error) {
	if err := s.access.RequireRunner(ctx, actorID, runnerID, team.RoleMember); err != nil {
		return nil, 0, err
	}
	return s.repo.ListForRunner(ctx, runnerID, status, ref, from, to, p)
}

// Get returns a pipeline with only its jobs on runners the actor can see. A
// pipeline without such a job is reported as not found.
func (s *Service) Get(ctx context.Context, actorID, pipelineID uint64) (PipelineDetail, error) {
	notFound := apperr.Wrap(apperr.ErrNotFound, "pipeline not found", nil)
	ids, err := s.access.VisibleRunnerIDs(ctx, actorID)
	if err != nil {
		return PipelineDetail{}, err
	}
	if len(ids) == 0 {
		return PipelineDetail{}, notFound
	}
	p, err := s.repo.Get(ctx, pipelineID)
	if err != nil {
		return PipelineDetail{}, err
	}
	jobs, err := s.repo.JobsOnRunners(ctx, pipelineID, ids)
	if err != nil {
		return PipelineDetail{}, err
	}
	if len(jobs) == 0 {
		return PipelineDetail{}, notFound
	}
	d := PipelineDetail{Pipeline: p, Jobs: jobs}
	if p.ProjectID != nil {
		pr, err := s.repo.Project(ctx, *p.ProjectID)
		if err != nil {
			return PipelineDetail{}, err
		}
		d.Project = &pr
	}
	return d, nil
}
