package dashboard

import (
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/services/cost"
)

func TestUtilizationPct(t *testing.T) {
	const day = 86400.0
	tests := []struct {
		name    string
		busy    float64
		conc    int64
		wantCap float64
		wantPct float64
	}{
		{"four hours of two slots", 4 * 3600, 2, 2 * day, 8.3},
		{"zero concurrency counts as one", 3600, 0, day, 4.2},
		{"negative concurrency counts as one", 3600, -3, day, 4.2},
		{"capped at 100", 5 * day, 2, 2 * day, 100},
		{"idle", 0, 4, 4 * day, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, p := UtilizationPct(tt.busy, day, tt.conc)
			require.InDelta(t, tt.wantCap, c, 1e-9)
			require.InDelta(t, tt.wantPct, p, 1e-9)
		})
	}
}

func TestUtilizationPct_ZeroWindow(t *testing.T) {
	c, p := UtilizationPct(10, 0, 0)
	require.Zero(t, c)
	require.Zero(t, p)
}

func TestFailureRate(t *testing.T) {
	require.Equal(t, 0.0, FailureRate(0, 0))
	require.Equal(t, 0.5, FailureRate(6, 6))
	require.Equal(t, 0.3333, FailureRate(1, 2))
	require.Equal(t, 0.6667, FailureRate(2, 1))
	require.Equal(t, 1.0, FailureRate(3, 0))
}

func TestRankFailures(t *testing.T) {
	stats := []FailureStat{
		{ID: 1, Label: "all failed, too few", Failed: 3},
		{ID: 2, Label: "half", Failed: 6, Success: 6},
		{ID: 3, Label: "half more jobs", Failed: 10, Success: 10},
		{ID: 4, Label: "half tie id", Failed: 6, Success: 6},
		{ID: 5, Label: "worst", Failed: 9, Success: 1},
		{ID: 6, Label: "clean", Success: 20},
	}
	got := RankFailures(stats, 10, 10)
	ids := []uint64{}
	for _, o := range got {
		ids = append(ids, o.ID)
	}
	require.Equal(t, []uint64{5, 3, 2, 4, 6}, ids)
	require.Equal(t, 0.9, *got[0].FailureRate)
	require.EqualValues(t, 10, got[0].JobCount)
	require.Len(t, RankFailures(stats, 10, 2), 2)
	require.Equal(t, []Offender{}, RankFailures(nil, 10, 5))
	require.Empty(t, RankFailures(stats, 1000, 5))
}

func TestTopByCurrency(t *testing.T) {
	usd := func(s string) cost.Moneys {
		return cost.Moneys{{Currency: "USD", Amount: decimal.RequireFromString(s)}}
	}
	groups := []cost.CostGroup{
		{ID: 1, Label: "a", Costs: usd("5")},
		{ID: 2, Label: "b", Costs: usd("7")},
		{ID: 3, Label: "c", Costs: usd("5")},
		{ID: 4, Label: "d", Costs: cost.Moneys{{Currency: "EUR", Amount: decimal.NewFromInt(1)}}},
		{ID: 5, Label: "unpriced"},
		{ID: 0, Label: "(no project)", Costs: usd("99")},
	}
	got := TopByCurrency(groups, 2)
	require.Len(t, got, 2)
	require.Equal(t, uint64(2), got["USD"][0].ID)
	require.Equal(t, uint64(1), got["USD"][1].ID, "ties break by id asc")
	require.Len(t, got["USD"], 2)
	require.Equal(t, uint64(4), got["EUR"][0].ID)
	require.Empty(t, TopByCurrency(nil, 5))
	require.NotNil(t, TopByCurrency(nil, 5))
}
