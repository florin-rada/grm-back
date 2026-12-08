package reports_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/services/reports"
)

func TestFoldStats_AvgIgnoresZeroDuration(t *testing.T) {
	s := reports.FoldStats([]reports.AggRow{
		{Status: "success", JobCount: 3, DurationSeconds: 120, DurationJobCount: 2},
		{Status: "canceled", JobCount: 1},
	})
	require.EqualValues(t, 4, s.JobCount)
	require.Equal(t, 120.0, s.DurationSeconds)
	require.Equal(t, 60.0, s.AvgDurationSeconds)
	require.Equal(t, map[string]int64{"success": 3, "canceled": 1}, s.StatusCounts)
}

func TestFoldStats_Empty(t *testing.T) {
	s := reports.FoldStats(nil)
	require.NotNil(t, s.StatusCounts)
	require.Zero(t, s.AvgDurationSeconds)
	require.Zero(t, s.FailureRate)
}

func TestFoldStats_FailureRate(t *testing.T) {
	s := reports.FoldStats([]reports.AggRow{
		{Status: "success", JobCount: 3},
		{Status: "failed", JobCount: 1},
		{Status: "canceled", JobCount: 2},
	})
	require.Equal(t, 0.25, s.FailureRate)

	s = reports.FoldStats([]reports.AggRow{{Status: "success", JobCount: 2}, {Status: "failed", JobCount: 1}})
	require.Equal(t, 0.3333, s.FailureRate)
}

func TestFoldSeries_DenseFillsGaps(t *testing.T) {
	d := func(day int) time.Time { return time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC) }
	pts := reports.FoldSeries([]reports.AggRow{
		{BucketStart: d(1), Status: "success", JobCount: 1, DurationSeconds: 10, DurationJobCount: 1},
		{BucketStart: d(3), Status: "failed", JobCount: 2},
	}, d(1), d(4), report.BucketDay)
	require.Len(t, pts, 3)
	require.Equal(t, d(1), pts[0].BucketStart)
	require.EqualValues(t, 1, pts[0].JobCount)
	require.Equal(t, d(2), pts[1].BucketStart)
	require.Zero(t, pts[1].JobCount)
	require.NotNil(t, pts[1].StatusCounts)
	require.EqualValues(t, 2, pts[2].JobCount)
	require.Equal(t, 1.0, pts[2].FailureRate)
}

func TestFoldSeries_WeekAndMonthStep(t *testing.T) {
	from := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC) // Wednesday
	pts := reports.FoldSeries(nil, from, time.Date(2027, 1, 12, 0, 0, 0, 0, time.UTC), report.BucketWeek)
	require.Len(t, pts, 3)
	require.Equal(t, time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC), pts[0].BucketStart)
	pts = reports.FoldSeries(nil, from, time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC), report.BucketMonth)
	require.Len(t, pts, 2)
	require.Equal(t, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), pts[1].BucketStart)
}

func TestFoldBy_MultiKey(t *testing.T) {
	rows := []reports.AggRow{
		{RunnerID: 1, Status: "success", JobCount: 2},
		{RunnerID: 2, Status: "failed", JobCount: 1},
	}
	tags := map[uint64][]string{1: {"docker", "linux"}, 2: {"docker"}}
	out := reports.FoldBy(rows, func(r reports.AggRow) []string { return tags[r.RunnerID] })
	require.Len(t, out, 2)
	require.EqualValues(t, 3, out["docker"].JobCount)
	require.EqualValues(t, 2, out["linux"].JobCount)
	require.Equal(t, 0.3333, out["docker"].FailureRate)
}
