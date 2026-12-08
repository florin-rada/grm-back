package insights

import (
	"context"
	"errors"
	"time"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/insight"
	"github.com/florin-rada/grm-back/internal/models/team"
)

type accessChecker interface {
	RequireRunner(ctx context.Context, userID, runnerID uint64, min team.Role) error
	VisibleRunnerIDs(ctx context.Context, userID uint64) ([]uint64, error)
}

// QueryService serves insights to users: listing and manual resolution.
type QueryService struct {
	repo   *Repository
	access accessChecker
	now    func() time.Time
}

// NewQueryService returns a QueryService; now supplies the clock.
func NewQueryService(repo *Repository, access accessChecker, now func() time.Time) *QueryService {
	return &QueryService{repo: repo, access: access, now: now}
}

var (
	validTypes = map[insight.Type]bool{
		insight.TypeIdle: true, insight.TypeZombie: true, insight.TypeUnderutilized: true,
		insight.TypeHighFailureRate: true, insight.TypeCostSpike: true, insight.TypeSyncFailure: true,
	}
	validSeverities = map[insight.Severity]bool{
		insight.SeverityInfo: true, insight.SeverityWarning: true, insight.SeverityCritical: true,
	}
)

// List returns the insights of the runners the actor can see. runnerIDs are
// the requested runners: one that isn't visible gives ErrNotFound, and an
// empty request means every visible runner.
func (s *QueryService) List(ctx context.Context, actorID uint64, runnerIDs []uint64, f ListFilter, p httpapi.Page) ([]insight.Insight, int64, error) {
	for _, t := range f.Types {
		if !validTypes[t] {
			return nil, 0, apperr.Validation("unknown insight type " + string(t))
		}
	}
	for _, sv := range f.Severities {
		if !validSeverities[sv] {
			return nil, 0, apperr.Validation("unknown insight severity " + string(sv))
		}
	}
	visible, err := s.access.VisibleRunnerIDs(ctx, actorID)
	if err != nil {
		return nil, 0, err
	}
	ids := visible
	if len(runnerIDs) > 0 {
		set := make(map[uint64]bool, len(visible))
		for _, id := range visible {
			set[id] = true
		}
		ids = make([]uint64, 0, len(runnerIDs))
		for _, id := range runnerIDs {
			if !set[id] {
				return nil, 0, apperr.Wrap(apperr.ErrNotFound, "runner not found", nil)
			}
			ids = append(ids, id)
		}
	}
	return s.repo.List(ctx, ids, f, p)
}

// Resolve manually resolves an insight; the actor must be an admin of a team
// the runner belongs to. Non-members get 404, which also hides the insight.
func (s *QueryService) Resolve(ctx context.Context, actorID, insightID uint64) (insight.Insight, error) {
	in, err := s.repo.Get(ctx, insightID)
	if errors.Is(err, apperr.ErrNotFound) {
		return insight.Insight{}, insightNotFound()
	}
	if err != nil {
		return insight.Insight{}, err
	}
	if err := s.access.RequireRunner(ctx, actorID, in.RunnerID, team.RoleAdmin); err != nil {
		if errors.Is(err, apperr.ErrNotFound) {
			// Same 404 as a missing insight: don't reveal that it exists.
			return insight.Insight{}, insightNotFound()
		}
		return insight.Insight{}, err
	}
	ok, err := s.repo.Resolve(ctx, insightID, s.now(), &actorID, insight.ResolutionManual)
	if err != nil {
		return insight.Insight{}, err
	}
	if !ok {
		return insight.Insight{}, apperr.Wrap(apperr.ErrConflict, "insight already resolved", nil)
	}
	return s.repo.Get(ctx, insightID)
}

func insightNotFound() error { return apperr.Wrap(apperr.ErrNotFound, "insight not found", nil) }
