package projects

import (
	"context"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/project"
)

type store interface {
	ListVisible(ctx context.Context, runnerIDs []uint64, q string, p httpapi.Page) ([]project.Project, int64, error)
	GetVisible(ctx context.Context, runnerIDs []uint64, id uint64) (project.Project, error)
}

type access interface {
	VisibleRunnerIDs(ctx context.Context, userID uint64) ([]uint64, error)
}

// Service serves projects within the caller's visibility.
type Service struct {
	repo   store
	access access
}

// NewService returns a Service.
func NewService(r store, a access) *Service { return &Service{repo: r, access: a} }

// List returns the projects with a job on a runner the actor can see.
func (s *Service) List(ctx context.Context, actorID uint64, q string, p httpapi.Page) ([]project.Project, int64, error) {
	ids, err := s.access.VisibleRunnerIDs(ctx, actorID)
	if err != nil {
		return nil, 0, err
	}
	if len(ids) == 0 {
		return []project.Project{}, 0, nil
	}
	return s.repo.ListVisible(ctx, ids, q, p)
}

// Get returns one project the actor can see; otherwise ErrNotFound.
func (s *Service) Get(ctx context.Context, actorID, id uint64) (project.Project, error) {
	ids, err := s.access.VisibleRunnerIDs(ctx, actorID)
	if err != nil {
		return project.Project{}, err
	}
	return s.repo.GetVisible(ctx, ids, id)
}
