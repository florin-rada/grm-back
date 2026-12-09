package alerts

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/models/alert"
	"github.com/florin-rada/grm-back/internal/models/insight"
)

func dec(s string) *decimal.Decimal { d := decimal.RequireFromString(s); return &d }

func TestThresholdPasses(t *testing.T) {
	mk := func(typ insight.Type, d insight.JSONMap) insight.Insight {
		return insight.Insight{Type: typ, Details: d}
	}
	tests := []struct {
		name string
		rule alert.Rule
		in   insight.Insight
		want bool
	}{
		{"no threshold", alert.Rule{Type: alert.RuleHighFailureRate},
			mk(insight.TypeHighFailureRate, nil), true},
		{"below", alert.Rule{Type: alert.RuleHighFailureRate, Threshold: dec("40")},
			mk(insight.TypeHighFailureRate, insight.JSONMap{"value": float64(30)}), false},
		{"equal", alert.Rule{Type: alert.RuleHighFailureRate, Threshold: dec("40")},
			mk(insight.TypeHighFailureRate, insight.JSONMap{"value": float64(40)}), true},
		{"above", alert.Rule{Type: alert.RuleHighFailureRate, Threshold: dec("40.5")},
			mk(insight.TypeHighFailureRate, insight.JSONMap{"value": 41.2}), true},
		{"missing value", alert.Rule{Type: alert.RuleCostSpike, Threshold: dec("1")},
			mk(insight.TypeCostSpike, insight.JSONMap{}), false},
		{"non-number value", alert.Rule{Type: alert.RuleCostSpike, Threshold: dec("1")},
			mk(insight.TypeCostSpike, insight.JSONMap{"value": "9"}), false},
		{"threshold not applicable", alert.Rule{Type: alert.RuleRunnerInactivity, Threshold: dec("99")},
			mk(insight.TypeUnderutilized, insight.JSONMap{"value": float64(1)}), true},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, thresholdPasses(tt.rule, tt.in), tt.name)
	}
}

func TestGroupByUser_DedupAndOrder(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a := insight.Insight{ID: 1, DetectedAt: t0}
	b := insight.Insight{ID: 2, DetectedAt: t0}
	c := insight.Insight{ID: 3, DetectedAt: t0.Add(time.Hour)}
	got := groupByUser(map[uint64][]pair{
		7: {{ruleID: 1, in: a}, {ruleID: 1, in: b}, {ruleID: 2, in: a}, {ruleID: 2, in: c}},
	})
	g := got[7]
	require.Len(t, g.pairs, 4)
	var ids []uint64
	for _, in := range g.insights {
		ids = append(ids, in.ID)
	}
	require.Equal(t, []uint64{3, 2, 1}, ids)
}
