package cost

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func dailySeries(start time.Time, amounts ...string) []DailyCost {
	out := make([]DailyCost, len(amounts))
	for i, a := range amounts {
		out[i] = DailyCost{Day: start.AddDate(0, 0, i), Amount: decimal.RequireFromString(a)}
	}
	return out
}

func TestDetectAnomalies(t *testing.T) {
	from := time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)
	start := from.AddDate(0, 0, -7)
	one := decimal.NewFromInt(1)

	t.Run("above threshold", func(t *testing.T) {
		got := DetectAnomalies(dailySeries(start, "10", "10", "10", "10", "10", "10", "10", "16.00"), "USD", from, 7, 50, one)
		require.Len(t, got, 1)
		require.Equal(t, from, got[0].Day)
		require.Equal(t, "USD", got[0].Currency)
		require.Equal(t, "16.00", got[0].Cost.Amount.StringFixed(2))
		require.Equal(t, "10.00", got[0].BaselineMean.Amount.StringFixed(2))
		require.Equal(t, 60.0, got[0].PctAbove)
	})
	t.Run("below threshold", func(t *testing.T) {
		got := DetectAnomalies(dailySeries(start, "10", "10", "10", "10", "10", "10", "10", "14.00"), "USD", from, 7, 50, one)
		require.NotNil(t, got)
		require.Empty(t, got)
	})
	t.Run("exactly at threshold is not an anomaly", func(t *testing.T) {
		got := DetectAnomalies(dailySeries(start, "10", "10", "10", "10", "10", "10", "10", "15.00"), "USD", from, 7, 50, one)
		require.Empty(t, got)
	})
	t.Run("baseline under minimum", func(t *testing.T) {
		got := DetectAnomalies(dailySeries(start, "0.5", "0.5", "0.5", "0.5", "0.5", "0.5", "0.5", "5.00"), "USD", from, 7, 50, one)
		require.Empty(t, got)
	})
	t.Run("baseline exactly at minimum is not evaluated", func(t *testing.T) {
		got := DetectAnomalies(dailySeries(start, "1", "1", "1", "1", "1", "1", "1", "5.00"), "USD", from, 7, 50, one)
		require.Empty(t, got)
	})
	t.Run("zero baseline never divides", func(t *testing.T) {
		got := DetectAnomalies(dailySeries(start, "0", "0", "0", "0", "0", "0", "0", "5.00"), "USD", from, 7, 50, decimal.Zero)
		require.Empty(t, got)
	})
	t.Run("rolling window, pre-from days not reported", func(t *testing.T) {
		// day index 7 (from) = 10, index 8 = 20: mean of days 1..7 is 10 -> +100 %.
		// The spike at index 0 (before from) is outside that window and not reported.
		got := DetectAnomalies(dailySeries(start, "50", "10", "10", "10", "10", "10", "10", "10", "20"), "EUR", from, 7, 50, one)
		require.Len(t, got, 1)
		require.Equal(t, from.AddDate(0, 0, 1), got[0].Day)
		require.Equal(t, 100.0, got[0].PctAbove)
	})
	t.Run("short series", func(t *testing.T) {
		require.Empty(t, DetectAnomalies(dailySeries(start, "10", "10"), "USD", from, 7, 50, one))
	})
}
