// Package costmodel holds the cost model (a price per minute of job run time)
// and its shape validation (see docs/adr/0010-cost-model-and-calculation.md).
package costmodel

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// Type is the scope level of a cost model.
type Type string

const (
	TypePerRunner Type = "per_runner"
	TypePerTag    Type = "per_tag"
	TypePerTeam   Type = "per_team"
	TypeGlobal    Type = "global"
)

const maxTagLen = 255

var currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)

// CostModel is a row of the cost_models table. Rate is a price per minute.
type CostModel struct {
	ID        uint64          `gorm:"primaryKey" json:"id"`
	Type      Type            `json:"type"`
	TeamID    *uint64         `json:"team_id"`
	RunnerID  *uint64         `json:"runner_id"`
	Tag       *string         `json:"tag"`
	Rate      decimal.Decimal `gorm:"type:decimal(18,6)" json:"rate"`
	Currency  string          `json:"currency"`
	CreatedBy uint64          `json:"created_by"`
	CreatedAt time.Time       `gorm:"precision:3" json:"created_at"`
	UpdatedAt time.Time       `gorm:"precision:3" json:"updated_at"`
	// ScopeKey is the unique key of the model's scope, computed by BeforeSave.
	ScopeKey string `gorm:"column:scope_key" json:"-"`
}

func (CostModel) TableName() string { return "cost_models" }

// ComputeScopeKey returns CONCAT_WS(':', type, IFNULL(team_id,”),
// IFNULL(runner_id,”), IFNULL(tag,”)), e.g. "per_tag:5::docker". The
// application computes it because a stored generated column can't coexist with
// the ON DELETE CASCADE foreign keys in MySQL 8.
func (m CostModel) ComputeScopeKey() string {
	var team, runner, tag string
	if m.TeamID != nil {
		team = strconv.FormatUint(*m.TeamID, 10)
	}
	if m.RunnerID != nil {
		runner = strconv.FormatUint(*m.RunnerID, 10)
	}
	if m.Tag != nil {
		tag = *m.Tag
	}
	return strings.Join([]string{string(m.Type), team, runner, tag}, ":")
}

// BeforeSave keeps scope_key in step with the scope columns on Create and
// Save. It cannot see a Model(...).Updates(map or struct) SET list, so the
// scope columns (type, team_id, runner_id, tag) are immutable after create:
// updates may change only rate and currency.
func (m *CostModel) BeforeSave(_ *gorm.DB) error {
	m.ScopeKey = m.ComputeScopeKey()
	return nil
}

// Validate checks the shape rules: global has no team, runner or tag; per_team
// has a team only; per_runner has a team and a runner; per_tag has a team and a
// non-empty tag of at most 255 bytes. The rate is >= 0 and the currency is
// three upper-case letters.
func (m CostModel) Validate() error {
	var errs []error
	has := func(ok bool, what string, want bool) {
		if ok != want {
			if want {
				errs = append(errs, fmt.Errorf("%s is required for type %s", what, m.Type))
			} else {
				errs = append(errs, fmt.Errorf("%s must not be set for type %s", what, m.Type))
			}
		}
	}
	hasTeam, hasRunner, hasTag := m.TeamID != nil, m.RunnerID != nil, m.Tag != nil
	switch m.Type {
	case TypeGlobal:
		has(hasTeam, "team_id", false)
		has(hasRunner, "runner_id", false)
		has(hasTag, "tag", false)
	case TypePerTeam:
		has(hasTeam, "team_id", true)
		has(hasRunner, "runner_id", false)
		has(hasTag, "tag", false)
	case TypePerRunner:
		has(hasTeam, "team_id", true)
		has(hasRunner, "runner_id", true)
		has(hasTag, "tag", false)
	case TypePerTag:
		has(hasTeam, "team_id", true)
		has(hasRunner, "runner_id", false)
		has(hasTag, "tag", true)
		if hasTag && (strings.TrimSpace(*m.Tag) == "" || utf8.RuneCountInString(*m.Tag) > maxTagLen) {
			errs = append(errs, fmt.Errorf("tag must be 1 to %d characters", maxTagLen))
		}
	default:
		errs = append(errs, fmt.Errorf("unknown type %q", m.Type))
	}
	// DECIMAL(18,6): at most 6 decimals and 12 integer digits, so what is
	// stored is exactly what was accepted.
	// Reject absurd exponents before any arithmetic: Truncate and Cmp on
	// "1e1000000000" or "1e-1000000000" would allocate huge big.Ints.
	if e := m.Rate.Exponent(); e < -30 || e > 30 {
		errs = append(errs, errors.New("rate is out of range"))
	} else {
		if !m.Rate.Equal(m.Rate.Truncate(6)) {
			errs = append(errs, errors.New("rate must have at most 6 decimal places"))
		}
		if m.Rate.GreaterThanOrEqual(decimal.New(1, 12)) {
			errs = append(errs, errors.New("rate must be less than 1000000000000"))
		}
	}
	if m.Rate.IsNegative() {
		errs = append(errs, errors.New("rate must be >= 0"))
	}
	if !currencyRe.MatchString(m.Currency) {
		errs = append(errs, errors.New("currency must be 3 upper-case letters"))
	}
	return errors.Join(errs...)
}
