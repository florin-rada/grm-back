//go:build integration

package reports_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/services/reports"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func at(y int, mo time.Month, d, h int) time.Time { return time.Date(y, mo, d, h, 0, 0, 0, time.UTC) }

func createdAt(ts time.Time) func(*job.Job) { return func(j *job.Job) { j.CreatedAt = ts } }

func TestAggregate_GroupByRunnerAndDay(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	r1 := testutil.Runner(t, db.Public, u)
	r2 := testutil.Runner(t, db.Public, u)
	testutil.Job(t, db.Public, r1, createdAt(at(2026, 12, 1, 3)))
	testutil.Job(t, db.Public, r1, createdAt(at(2026, 12, 1, 20)), func(j *job.Job) { j.Status = "failed"; j.Duration = 0 })
	testutil.Job(t, db.Public, r1, createdAt(at(2026, 12, 2, 1)))
	testutil.Job(t, db.Public, r2, createdAt(at(2026, 12, 1, 5)))

	rows, err := reports.NewRepository(db.Public).Aggregate(context.Background(), reports.AggQuery{
		RunnerIDs: []uint64{r1.ID, r2.ID}, From: at(2026, 12, 1, 0), To: at(2026, 12, 3, 0),
		GroupBy: []reports.GroupKey{reports.GroupRunner, reports.GroupBucket}, Bucket: report.BucketDay,
	})
	require.NoError(t, err)
	require.Len(t, rows, 4)
	require.ElementsMatch(t, []reports.AggRow{
		{RunnerID: r1.ID, BucketStart: at(2026, 12, 1, 0), Status: "success", JobCount: 1, DurationSeconds: 60, DurationJobCount: 1},
		{RunnerID: r1.ID, BucketStart: at(2026, 12, 1, 0), Status: "failed", JobCount: 1},
		{RunnerID: r1.ID, BucketStart: at(2026, 12, 2, 0), Status: "success", JobCount: 1, DurationSeconds: 60, DurationJobCount: 1},
		{RunnerID: r2.ID, BucketStart: at(2026, 12, 1, 0), Status: "success", JobCount: 1, DurationSeconds: 60, DurationJobCount: 1},
	}, rows)
}

func TestAggregate_RespectsFromToExclusive(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	r := testutil.Runner(t, db.Public, u)
	testutil.Job(t, db.Public, r, createdAt(at(2026, 12, 1, 0))) // == from: in
	testutil.Job(t, db.Public, r, createdAt(at(2026, 12, 2, 0))) // == to: out
	testutil.Job(t, db.Public, r, createdAt(at(2026, 11, 30, 23)))

	rows, err := reports.NewRepository(db.Public).Aggregate(context.Background(), reports.AggQuery{
		RunnerIDs: []uint64{r.ID}, From: at(2026, 12, 1, 0), To: at(2026, 12, 2, 0),
	})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.EqualValues(t, 1, rows[0].JobCount)
}

func TestAggregate_WeekBucketAcrossYear(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	r := testutil.Runner(t, db.Public, u)
	testutil.Job(t, db.Public, r, createdAt(at(2026, 12, 28, 1))) // Monday
	testutil.Job(t, db.Public, r, createdAt(at(2027, 1, 3, 23)))  // Sunday, same week
	testutil.Job(t, db.Public, r, createdAt(at(2027, 1, 4, 0)))   // next Monday
	repo := reports.NewRepository(db.Public)

	rows, err := repo.Aggregate(context.Background(), reports.AggQuery{
		RunnerIDs: []uint64{r.ID}, From: at(2026, 12, 28, 0), To: at(2027, 1, 11, 0),
		GroupBy: []reports.GroupKey{reports.GroupBucket}, Bucket: report.BucketWeek,
	})
	require.NoError(t, err)
	got := map[time.Time]int64{}
	for _, row := range rows {
		got[row.BucketStart] += row.JobCount
	}
	require.Equal(t, map[time.Time]int64{at(2026, 12, 28, 0): 2, at(2027, 1, 4, 0): 1}, got)

	rows, err = repo.Aggregate(context.Background(), reports.AggQuery{
		RunnerIDs: []uint64{r.ID}, From: at(2026, 12, 28, 0), To: at(2027, 1, 11, 0),
		GroupBy: []reports.GroupKey{reports.GroupBucket}, Bucket: report.BucketMonth,
	})
	require.NoError(t, err)
	got = map[time.Time]int64{}
	for _, row := range rows {
		got[row.BucketStart] += row.JobCount
	}
	require.Equal(t, map[time.Time]int64{at(2026, 12, 1, 0): 1, at(2027, 1, 1, 0): 2}, got)

	rows, err = repo.Aggregate(context.Background(), reports.AggQuery{
		RunnerIDs: []uint64{r.ID}, From: at(2026, 12, 28, 0), To: at(2026, 12, 29, 0),
		GroupBy: []reports.GroupKey{reports.GroupBucket}, Bucket: report.BucketHour,
	})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, at(2026, 12, 28, 1), rows[0].BucketStart)
}

func TestAggregate_EmptyScopeReturnsNothing(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	r := testutil.Runner(t, db.Public, u)
	testutil.Job(t, db.Public, r)

	rows, err := reports.NewRepository(db.Public).Aggregate(context.Background(), reports.AggQuery{
		From: time.Now().Add(-48 * time.Hour), To: time.Now().Add(time.Hour),
	})
	require.NoError(t, err)
	require.Empty(t, rows)
}

func TestLoadRunnerMeta(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	t1 := testutil.Team(t, db.Public, u)
	t2 := testutil.Team(t, db.Public, u)
	r := testutil.Runner(t, db.Public, u, func(r *runner.Runner) { r.Tags = []string{"linux", "docker"} })
	bare := testutil.Runner(t, db.Public, u)
	testutil.Assign(t, db.Public, t1, r, false)
	testutil.Assign(t, db.Public, t2, r, false)
	repo := reports.NewRepository(db.Public)

	meta, err := repo.LoadRunnerMeta(context.Background(), []uint64{r.ID, bare.ID, 999999})
	require.NoError(t, err)
	require.Len(t, meta, 2)
	require.Equal(t, r.ID, meta[r.ID].Runner.ID)
	require.Equal(t, []string{"docker", "linux"}, meta[r.ID].Tags)
	require.Equal(t, []uint64{t1.ID, t2.ID}, meta[r.ID].TeamIDs)
	require.Empty(t, meta[bare.ID].Tags)
	require.Empty(t, meta[bare.ID].TeamIDs)
}
