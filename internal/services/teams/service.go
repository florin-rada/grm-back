package teams

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/services/access"
)

const (
	nameMax        = 100
	descriptionMax = 1000
)

type store interface {
	Create(ctx context.Context, actorID uint64, name, description string) (team.Team, error)
	ListForUser(ctx context.Context, userID uint64, limit, offset int) ([]TeamSummary, int64, error)
	Get(ctx context.Context, userID, teamID uint64) (TeamSummary, error)
	Update(ctx context.Context, actorID, teamID uint64, name, description string) (team.Team, error)
	Delete(ctx context.Context, actorID, teamID uint64) error
}

// Service implements team CRUD. Every method enforces the caller's role itself.
type Service struct {
	repo   store
	access *access.Service
}

// NewService returns a Service.
func NewService(repo store, acc *access.Service) *Service {
	return &Service{repo: repo, access: acc}
}

func validate(name, description string) (string, string, error) {
	name, description = strings.TrimSpace(name), strings.TrimSpace(description)
	if n := utf8.RuneCountInString(name); n < 1 || n > nameMax {
		return "", "", apperr.Validation("name must be 1 to 100 characters")
	}
	if utf8.RuneCountInString(description) > descriptionMax {
		return "", "", apperr.Validation("description must be at most 1000 characters")
	}
	return name, description, nil
}

// Create makes a non-personal team owned by the actor.
func (s *Service) Create(ctx context.Context, actorID uint64, name, description string) (team.Team, error) {
	name, description, err := validate(name, description)
	if err != nil {
		return team.Team{}, err
	}
	return s.repo.Create(ctx, actorID, name, description)
}

// ListForUser lists the teams the user belongs to.
func (s *Service) ListForUser(ctx context.Context, userID uint64, p httpapi.Page) ([]TeamSummary, int64, error) {
	return s.repo.ListForUser(ctx, userID, p.PerPage, p.Offset())
}

// Get returns a team to a member; non-members get ErrNotFound.
func (s *Service) Get(ctx context.Context, actorID, teamID uint64) (TeamSummary, error) {
	if err := s.access.Require(ctx, actorID, teamID, team.RoleMember); err != nil {
		return TeamSummary{}, err
	}
	return s.repo.Get(ctx, actorID, teamID)
}

// Update renames a team (admin). Personal teams yield ErrConflict.
func (s *Service) Update(ctx context.Context, actorID, teamID uint64, name, description string) (team.Team, error) {
	name, description, err := validate(name, description)
	if err != nil {
		return team.Team{}, err
	}
	if err := s.access.Require(ctx, actorID, teamID, team.RoleAdmin); err != nil {
		return team.Team{}, err
	}
	return s.repo.Update(ctx, actorID, teamID, name, description)
}

// Delete removes a team (owner) and runners left without a team.
func (s *Service) Delete(ctx context.Context, actorID, teamID uint64) error {
	if err := s.access.Require(ctx, actorID, teamID, team.RoleOwner); err != nil {
		return err
	}
	return s.repo.Delete(ctx, actorID, teamID)
}
