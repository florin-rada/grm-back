package reports

import (
	"context"
	"sort"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/services/access"
)

// Scoper resolves a report filter to the runner ids a user may report on.
type Scoper struct {
	access *access.Service
	repo   *Repository
}

// NewScoper returns a Scoper.
func NewScoper(a *access.Service, r *Repository) *Scoper { return &Scoper{access: a, repo: r} }

// ScopeRunners returns the runners visible to the user, intersected with
// f.RunnerIDs, the runners of f.TeamIDs and the runners having any of f.Tags
// (each only when set), ascending. A requested runner that isn't visible, or
// a team the user isn't a member of, gives ErrNotFound. An empty result is a
// nil slice, never "all".
func (s *Scoper) ScopeRunners(ctx context.Context, userID uint64, f report.Filter) ([]uint64, error) {
	visible, err := s.access.VisibleRunnerIDs(ctx, userID)
	if err != nil {
		return nil, err
	}
	scope := toSet(visible)

	if len(f.RunnerIDs) > 0 {
		req := map[uint64]struct{}{}
		for _, id := range f.RunnerIDs {
			if _, ok := scope[id]; !ok {
				return nil, apperr.Wrap(apperr.ErrNotFound, "runner not found", nil)
			}
			req[id] = struct{}{}
		}
		scope = req
	}
	if len(f.TeamIDs) > 0 {
		for _, id := range f.TeamIDs {
			if err := s.access.Require(ctx, userID, id, team.RoleMember); err != nil {
				return nil, err
			}
		}
		ids, err := s.repo.TeamRunnerIDs(ctx, f.TeamIDs)
		if err != nil {
			return nil, err
		}
		scope = intersect(scope, ids)
	}
	if len(f.Tags) > 0 {
		ids, err := s.repo.RunnersWithAnyTag(ctx, setToSlice(scope), f.Tags)
		if err != nil {
			return nil, err
		}
		scope = intersect(scope, ids)
	}
	return setToSlice(scope), nil
}

func toSet(ids []uint64) map[uint64]struct{} {
	m := make(map[uint64]struct{}, len(ids))
	for _, id := range ids {
		m[id] = struct{}{}
	}
	return m
}

func intersect(set map[uint64]struct{}, ids []uint64) map[uint64]struct{} {
	out := map[uint64]struct{}{}
	for _, id := range ids {
		if _, ok := set[id]; ok {
			out[id] = struct{}{}
		}
	}
	return out
}

func setToSlice(set map[uint64]struct{}) []uint64 {
	if len(set) == 0 {
		return nil
	}
	out := make([]uint64, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
