package cost

import (
	"context"
	"errors"
	"slices"

	"github.com/shopspring/decimal"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/costmodel"
	teammodel "github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/services/access"
)

// CreateInput is the data of a new cost model.
type CreateInput struct {
	Type     costmodel.Type
	TeamID   *uint64
	RunnerID *uint64
	Tag      *string
	Rate     decimal.Decimal
	Currency string
}

// ModelsService manages cost models: global ones by system admins, the others
// by team admins.
type ModelsService struct {
	repo   *ModelsRepository
	access *access.Service
}

// NewModelsService returns a ModelsService.
func NewModelsService(repo *ModelsRepository, acc *access.Service) *ModelsService {
	return &ModelsService{repo: repo, access: acc}
}

// authorize checks the actor may write m: global needs a system admin, others
// a team admin (404 for non-members, 403 for plain members).
func (s *ModelsService) authorize(ctx context.Context, actorID uint64, m costmodel.CostModel) error {
	if m.Type == costmodel.TypeGlobal {
		ok, err := s.access.IsAdmin(ctx, actorID)
		if err != nil {
			return err
		}
		if !ok {
			return apperr.Wrap(apperr.ErrForbidden, "only an admin can manage the global cost model", nil)
		}
		return nil
	}
	if m.TeamID == nil {
		return apperr.Validation("team_id is required")
	}
	return s.access.Require(ctx, actorID, *m.TeamID, teammodel.RoleAdmin)
}

// Create validates, authorizes and stores a cost model.
func (s *ModelsService) Create(ctx context.Context, actorID uint64, in CreateInput) (costmodel.CostModel, error) {
	m := costmodel.CostModel{
		Type: in.Type, TeamID: in.TeamID, RunnerID: in.RunnerID, Tag: in.Tag,
		Rate: in.Rate, Currency: in.Currency, CreatedBy: actorID,
	}
	if err := m.Validate(); err != nil {
		return costmodel.CostModel{}, apperr.Validation(err.Error())
	}
	if err := s.authorize(ctx, actorID, m); err != nil {
		return costmodel.CostModel{}, err
	}
	if m.Type == costmodel.TypePerRunner {
		ok, err := s.repo.RunnerAssigned(ctx, *m.TeamID, *m.RunnerID)
		if err != nil {
			return costmodel.CostModel{}, err
		}
		if !ok {
			return costmodel.CostModel{}, apperr.Validation("the runner is not assigned to the team")
		}
	}
	if err := s.repo.Create(ctx, &m); err != nil {
		if database.IsUniqueViolation(err) {
			return costmodel.CostModel{}, duplicateErr(m.Type, err)
		}
		return costmodel.CostModel{}, err
	}
	return m, nil
}

func duplicateErr(t costmodel.Type, cause error) error {
	if t == costmodel.TypeGlobal {
		return apperr.Wrap(apperr.ErrConflict, "only one global cost model can exist", cause)
	}
	return apperr.Wrap(apperr.ErrConflict, "a cost model already exists for this scope", cause)
}

// List returns the global models and the models of the actor's teams.
// teamID, when set, must be one of the actor's teams (else ErrNotFound).
func (s *ModelsService) List(ctx context.Context, actorID uint64, teamID *uint64, typ *costmodel.Type, p httpapi.Page) ([]costmodel.CostModel, int64, error) {
	teams, err := s.repo.UserTeamIDs(ctx, actorID)
	if err != nil {
		return nil, 0, err
	}
	if teamID != nil {
		if !slices.Contains(teams, *teamID) {
			return nil, 0, apperr.Wrap(apperr.ErrNotFound, "team not found", nil)
		}
	}
	items, total, err := s.repo.List(ctx, teams, teamID, typ, p)
	if err != nil {
		return nil, 0, err
	}
	if items == nil {
		items = []costmodel.CostModel{}
	}
	return items, total, nil
}

// load returns the stored model and authorizes a write on it. A team model of
// a team the actor isn't in is ErrNotFound; a global model is visible to all,
// so a non-admin gets ErrForbidden.
func (s *ModelsService) load(ctx context.Context, actorID, id uint64) (costmodel.CostModel, error) {
	m, err := s.repo.Get(ctx, id)
	if err != nil {
		return m, err
	}
	if err := s.authorize(ctx, actorID, m); err != nil {
		// A team the actor isn't in must answer exactly like a missing id.
		if errors.Is(err, apperr.ErrNotFound) {
			return m, apperr.Wrap(apperr.ErrNotFound, "cost model not found", nil)
		}
		return m, err
	}
	return m, nil
}

// Update changes the rate and currency of a model; its scope is immutable.
func (s *ModelsService) Update(ctx context.Context, actorID, id uint64, rate decimal.Decimal, currency string) (costmodel.CostModel, error) {
	m, err := s.load(ctx, actorID, id)
	if err != nil {
		return costmodel.CostModel{}, err
	}
	m.Rate, m.Currency = rate, currency
	if err := m.Validate(); err != nil {
		return costmodel.CostModel{}, apperr.Validation(err.Error())
	}
	if err := s.repo.UpdateRate(ctx, &m); err != nil {
		return costmodel.CostModel{}, err
	}
	return s.repo.Get(ctx, id)
}

// Delete removes a model.
func (s *ModelsService) Delete(ctx context.Context, actorID, id uint64) error {
	if _, err := s.load(ctx, actorID, id); err != nil {
		return err
	}
	return s.repo.Delete(ctx, id)
}
