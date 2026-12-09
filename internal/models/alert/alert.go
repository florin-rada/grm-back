// Package alert holds the alert rule model (see
// docs/adr/0011-insights-and-alerts.md).
package alert

import (
	"time"

	"github.com/shopspring/decimal"

	"github.com/florin-rada/grm-back/internal/models/insight"
)

// RuleType is the kind of alert rule.
type RuleType string

const (
	RuleCostSpike        RuleType = "cost_spike"
	RuleRunnerHealth     RuleType = "runner_health"
	RuleRunnerInactivity RuleType = "runner_inactivity"
	RuleHighFailureRate  RuleType = "high_failure_rate"
)

// ChannelEmail is the only delivery channel.
const ChannelEmail = "email"

// Rule is a user's alert rule. A nil TeamID covers every team the user is in;
// a nil Threshold matches every insight of the rule's types.
type Rule struct {
	ID        uint64           `gorm:"primaryKey" json:"id"`
	UserID    uint64           `json:"user_id"`
	TeamID    *uint64          `json:"team_id"`
	Type      RuleType         `json:"type"`
	Threshold *decimal.Decimal `gorm:"type:decimal(18,6)" json:"threshold"`
	Channel   string           `json:"channel"`
	Enabled   bool             `json:"enabled"`
	CreatedAt time.Time        `gorm:"precision:3" json:"created_at"`
	UpdatedAt time.Time        `gorm:"precision:3" json:"updated_at"`
}

// TableName implements gorm's Tabler.
func (Rule) TableName() string { return "alert_rules" }

// Valid reports whether t is a known rule type.
func (t RuleType) Valid() bool { return InsightTypes(t) != nil }

// InsightTypes returns the insight types a rule of type t reacts to; nil for
// an unknown type.
func InsightTypes(t RuleType) []insight.Type {
	switch t {
	case RuleCostSpike:
		return []insight.Type{insight.TypeCostSpike}
	case RuleHighFailureRate:
		return []insight.Type{insight.TypeHighFailureRate}
	case RuleRunnerInactivity:
		return []insight.Type{insight.TypeIdle, insight.TypeUnderutilized}
	case RuleRunnerHealth:
		return []insight.Type{insight.TypeZombie, insight.TypeSyncFailure}
	}
	return nil
}

// ThresholdApplies reports whether a rule's threshold is compared with
// details.value for insights of type it. For the other types of the rule the
// threshold is ignored (they always match).
func ThresholdApplies(t RuleType, it insight.Type) bool {
	switch t {
	case RuleCostSpike:
		return it == insight.TypeCostSpike
	case RuleHighFailureRate:
		return it == insight.TypeHighFailureRate
	case RuleRunnerInactivity:
		return it == insight.TypeIdle
	case RuleRunnerHealth:
		return it == insight.TypeZombie
	}
	return false
}
