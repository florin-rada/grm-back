package alert

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/models/insight"
)

func TestInsightTypes_Mapping(t *testing.T) {
	tests := []struct {
		rule RuleType
		want []insight.Type
	}{
		{RuleCostSpike, []insight.Type{insight.TypeCostSpike}},
		{RuleHighFailureRate, []insight.Type{insight.TypeHighFailureRate}},
		{RuleRunnerInactivity, []insight.Type{insight.TypeIdle, insight.TypeUnderutilized}},
		{RuleRunnerHealth, []insight.Type{insight.TypeZombie, insight.TypeSyncFailure}},
		{"bogus", nil},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, InsightTypes(tt.rule), tt.rule)
	}
}

func TestThresholdApplies(t *testing.T) {
	tests := []struct {
		rule RuleType
		it   insight.Type
		want bool
	}{
		{RuleCostSpike, insight.TypeCostSpike, true},
		{RuleHighFailureRate, insight.TypeHighFailureRate, true},
		{RuleRunnerInactivity, insight.TypeIdle, true},
		{RuleRunnerInactivity, insight.TypeUnderutilized, false},
		{RuleRunnerHealth, insight.TypeZombie, true},
		{RuleRunnerHealth, insight.TypeSyncFailure, false},
		{RuleCostSpike, insight.TypeIdle, false},
		{"bogus", insight.TypeIdle, false},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, ThresholdApplies(tt.rule, tt.it), "%s/%s", tt.rule, tt.it)
	}
}
