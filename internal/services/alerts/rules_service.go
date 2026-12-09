package alerts

import (
	"context"

	"github.com/shopspring/decimal"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/alert"
	teammodel "github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/services/access"
)

// RuleInput is the data of a rule write. Type is used by Create only.
// On Update, TeamIDSet and ThresholdSet tell an explicit null (clear the
// value) from an absent key (leave it unchanged); Create ignores them.
type RuleInput struct {
	Type         alert.RuleType
	TeamID       *uint64
	TeamIDSet    bool
	Threshold    *decimal.Decimal
	ThresholdSet bool
	Enabled      *bool
}

// RulesService manages a user's own alert rules.
type RulesService struct {
	repo   *RulesRepository
	access *access.Service
}

// NewRulesService returns a RulesService.
func NewRulesService(repo *RulesRepository, acc *access.Service) *RulesService {
	return &RulesService{repo: repo, access: acc}
}

func validateThreshold(t *decimal.Decimal) error {
	if t == nil {
		return nil
	}
	switch {
	case t.IsNegative():
		return apperr.Validation("threshold must be >= 0")
	// Reject absurd exponents before any arithmetic: Truncate and Cmp on
	// "1e1000000000" or "1e-1000000000" would allocate huge big.Ints.
	case t.Exponent() < -30 || t.Exponent() > 30:
		return apperr.Validation("threshold is out of range")
	case !t.Equal(t.Truncate(6)):
		return apperr.Validation("threshold must have at most 6 decimal places")
	case t.GreaterThanOrEqual(decimal.New(1, 12)):
		return apperr.Validation("threshold must be less than 1000000000000")
	}
	return nil
}

func (s *RulesService) checkTeam(ctx context.Context, actorID uint64, teamID *uint64) error {
	if teamID == nil {
		return nil
	}
	return s.access.Require(ctx, actorID, *teamID, teammodel.RoleMember)
}

// Create validates and stores a rule for the actor. Enabled defaults to true.
func (s *RulesService) Create(ctx context.Context, actorID uint64, in RuleInput) (alert.Rule, error) {
	if !in.Type.Valid() {
		return alert.Rule{}, apperr.Validation("type must be cost_spike, runner_health, runner_inactivity or high_failure_rate")
	}
	if err := validateThreshold(in.Threshold); err != nil {
		return alert.Rule{}, err
	}
	if err := s.checkTeam(ctx, actorID, in.TeamID); err != nil {
		return alert.Rule{}, err
	}
	rule := alert.Rule{
		UserID: actorID, TeamID: in.TeamID, Type: in.Type, Threshold: in.Threshold,
		Channel: alert.ChannelEmail, Enabled: true,
	}
	if in.Enabled != nil {
		rule.Enabled = *in.Enabled
	}
	if err := s.repo.Create(ctx, &rule); err != nil {
		return alert.Rule{}, err
	}
	return rule, nil
}

// List returns the actor's own rules.
func (s *RulesService) List(ctx context.Context, actorID uint64, p httpapi.Page) ([]alert.Rule, int64, error) {
	items, total, err := s.repo.ListOwn(ctx, actorID, p)
	if err != nil {
		return nil, 0, err
	}
	if items == nil {
		items = []alert.Rule{}
	}
	return items, total, nil
}

// Update changes team, threshold and enabled of the actor's rule; its type
// is immutable. Another user's rule is ErrNotFound.
func (s *RulesService) Update(ctx context.Context, actorID, id uint64, in RuleInput) (alert.Rule, error) {
	rule, err := s.repo.GetOwn(ctx, actorID, id)
	if err != nil {
		return alert.Rule{}, err
	}
	if in.Enabled == nil {
		return alert.Rule{}, apperr.Validation("enabled is required")
	}
	rule.Enabled = *in.Enabled
	if in.TeamIDSet {
		if err := s.checkTeam(ctx, actorID, in.TeamID); err != nil {
			return alert.Rule{}, err
		}
		rule.TeamID = in.TeamID
	}
	if in.ThresholdSet {
		if err := validateThreshold(in.Threshold); err != nil {
			return alert.Rule{}, err
		}
		rule.Threshold = in.Threshold
	}
	if err := s.repo.Update(ctx, &rule); err != nil {
		return alert.Rule{}, err
	}
	return s.repo.GetOwn(ctx, actorID, id)
}

// Delete removes the actor's rule. Another user's rule is ErrNotFound.
func (s *RulesService) Delete(ctx context.Context, actorID, id uint64) error {
	if _, err := s.repo.GetOwn(ctx, actorID, id); err != nil {
		return err
	}
	return s.repo.Delete(ctx, actorID, id)
}
