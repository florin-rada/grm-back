package dashboard

import (
	"testing"

	"github.com/stretchr/testify/require"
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
