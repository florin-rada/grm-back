package access

import (
	"context"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/team"
)

type policyStore interface {
	TeamRole(ctx context.Context, userID, teamID uint64) (team.Role, bool, error)
	BestRunnerRole(ctx context.Context, userID, runnerID uint64) (team.Role, bool, error)
	VisibleRunnerIDs(ctx context.Context, userID uint64) ([]uint64, error)
	IsAdmin(ctx context.Context, userID uint64) (bool, error)
}

// Service applies the authorization policy. Non-members always get
// ErrNotFound so a team's or runner's existence isn't revealed.
type Service struct{ repo policyStore }

// NewService returns a Service backed by repo.
func NewService(repo policyStore) *Service { return &Service{repo: repo} }

// Role returns the user's role in the team, or ErrNotFound for non-members.
func (s *Service) Role(ctx context.Context, userID, teamID uint64) (team.Role, error) {
	role, found, err := s.repo.TeamRole(ctx, userID, teamID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", apperr.Wrap(apperr.ErrNotFound, "team not found", nil)
	}
	return role, nil
}

// Require checks the user has at least min in the team.
func (s *Service) Require(ctx context.Context, userID, teamID uint64, min team.Role) error {
	_, err := s.RequireRole(ctx, userID, teamID, min)
	return err
}

// RequireRole is Require that also returns the caller's role.
func (s *Service) RequireRole(ctx context.Context, userID, teamID uint64, min team.Role) (team.Role, error) {
	role, err := s.Role(ctx, userID, teamID)
	if err != nil {
		return "", err
	}
	if !role.AtLeast(min) {
		return "", apperr.Wrap(apperr.ErrForbidden, "insufficient team role", nil)
	}
	return role, nil
}

// RequireRunner checks the user has at least min in any team the runner is
// assigned to.
func (s *Service) RequireRunner(ctx context.Context, userID, runnerID uint64, min team.Role) error {
	role, found, err := s.repo.BestRunnerRole(ctx, userID, runnerID)
	if err != nil {
		return err
	}
	if !found {
		return apperr.Wrap(apperr.ErrNotFound, "runner not found", nil)
	}
	if !role.AtLeast(min) {
		return apperr.Wrap(apperr.ErrForbidden, "insufficient team role", nil)
	}
	return nil
}

// VisibleRunnerIDs returns the runner ids visible to the user.
func (s *Service) VisibleRunnerIDs(ctx context.Context, userID uint64) ([]uint64, error) {
	return s.repo.VisibleRunnerIDs(ctx, userID)
}

// IsAdmin reports whether the user is a system admin.
func (s *Service) IsAdmin(ctx context.Context, userID uint64) (bool, error) {
	return s.repo.IsAdmin(ctx, userID)
}
