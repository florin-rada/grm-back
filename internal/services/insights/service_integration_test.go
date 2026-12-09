//go:build integration

package insights_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/models/costmodel"
	"github.com/florin-rada/grm-back/internal/models/insight"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/services/cost"
	"github.com/florin-rada/grm-back/internal/services/insights"
	"github.com/florin-rada/grm-back/internal/services/reports"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func thresholds() config.Insights {
	return config.Insights{
		Interval: 15 * time.Minute, Window: 168 * time.Hour, IdleAfter: 24 * time.Hour,
		ZombieAfter: 24 * time.Hour, UnderutilizedMinJobs: 5, FailureMinJobs: 10,
		FailureRatePct: 25, CostSpikePct: 50, ManualResolveSnooze: 24 * time.Hour,
	}
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func facts(t *testing.T, db *gorm.DB) *insights.FactsLoader {
	t.Helper()
	calc := cost.NewCalculator(nil, reports.NewRepository(db), cost.NewModelsRepository(db), testutil.CostConfig(t))
	return insights.NewFactsLoader(db, reports.NewRepository(db), calc)
}

func newService(t *testing.T, db *gorm.DB, now time.Time) *insights.Service {
	t.Helper()
	return insights.NewService(insights.NewRepository(db), facts(t, db), thresholds(),
		func() time.Time { return now }, quiet())
}

// zombieRunner is offline and unseen for 48h, so only the zombie detector fires.
func zombieRunner(t *testing.T, db *gorm.DB, now time.Time) runner.Runner {
	t.Helper()
	return testutil.Runner(t, db, testutil.User(t, db), func(r *runner.Runner) {
		c := now.Add(-48 * time.Hour)
		r.Online, r.ContactedAt = false, &c
	})
}

func openOf(t *testing.T, db *gorm.DB, runnerID uint64) []insight.Insight {
	t.Helper()
	var out []insight.Insight
	require.NoError(t, db.Where("runner_id = ? AND resolved_at IS NULL", runnerID).Order("id").Find(&out).Error)
	return out
}

func allOf(t *testing.T, db *gorm.DB, runnerID uint64, typ insight.Type) []insight.Insight {
	t.Helper()
	var out []insight.Insight
	require.NoError(t, db.Where("runner_id = ? AND type = ?", runnerID, typ).Order("id").Find(&out).Error)
	return out
}

func TestRun_OpensInsight(t *testing.T) {
	db := testutil.NewDB(t).Public
	now := time.Now().UTC().Truncate(time.Millisecond)
	r := zombieRunner(t, db, now)

	res, err := newService(t, db, now).Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, res.Opened)
	require.Len(t, res.NewInsightIDs, 1)

	open := openOf(t, db, r.ID)
	require.Len(t, open, 1)
	require.Equal(t, res.NewInsightIDs[0], open[0].ID)
	require.Equal(t, insight.TypeZombie, open[0].Type)
	require.Equal(t, insight.SeverityCritical, open[0].Severity)
	require.WithinDuration(t, now, open[0].DetectedAt, time.Second)
	require.WithinDuration(t, now, open[0].LastSeenAt, time.Second)
}

func TestRun_SecondRunUpdatesNotDuplicates(t *testing.T) {
	db := testutil.NewDB(t).Public
	now := time.Now().UTC().Truncate(time.Millisecond)
	r := zombieRunner(t, db, now)
	ctx := context.Background()

	_, err := newService(t, db, now).Run(ctx)
	require.NoError(t, err)
	later := now.Add(15 * time.Minute)
	res, err := newService(t, db, later).Run(ctx)
	require.NoError(t, err)
	require.Equal(t, 0, res.Opened)
	require.Equal(t, 1, res.Updated)

	rows := allOf(t, db, r.ID, insight.TypeZombie)
	require.Len(t, rows, 1)
	require.WithinDuration(t, later, rows[0].LastSeenAt, time.Second)
	require.WithinDuration(t, now, rows[0].DetectedAt, time.Second)
}

func TestRun_AutoResolvesWhenConditionClears(t *testing.T) {
	db := testutil.NewDB(t).Public
	now := time.Now().UTC().Truncate(time.Millisecond)
	r := zombieRunner(t, db, now)
	ctx := context.Background()

	_, err := newService(t, db, now).Run(ctx)
	require.NoError(t, err)

	c := now
	require.NoError(t, db.Model(&runner.Runner{}).Where("id = ?", r.ID).
		Updates(map[string]any{"online": true, "contacted_at": c}).Error)
	res, err := newService(t, db, now.Add(time.Minute)).Run(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, res.AutoResolved)

	rows := allOf(t, db, r.ID, insight.TypeZombie)
	require.Len(t, rows, 1)
	require.NotNil(t, rows[0].ResolvedAt)
	require.NotNil(t, rows[0].Resolution)
	require.Equal(t, insight.ResolutionAuto, *rows[0].Resolution)
	require.Nil(t, rows[0].ResolvedBy)
}

func TestRun_ManualResolveSnooze(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ago        time.Duration
		wantRows   int
		wantOpened int
		wantSnooze int
	}{
		{"within snooze", time.Hour, 1, 0, 1},
		{"after snooze", 25 * time.Hour, 2, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testutil.NewDB(t).Public
			now := time.Now().UTC().Truncate(time.Millisecond)
			r := zombieRunner(t, db, now)
			at := now.Add(-tc.ago)
			manual := insight.ResolutionManual
			testutil.Insight(t, db, r, func(in *insight.Insight) {
				in.Type, in.Severity = insight.TypeZombie, insight.SeverityCritical
				in.ResolvedAt, in.Resolution = &at, &manual
			})

			res, err := newService(t, db, now).Run(context.Background())
			require.NoError(t, err)
			require.Equal(t, tc.wantOpened, res.Opened)
			require.Equal(t, tc.wantSnooze, res.Snoozed)
			require.Len(t, allOf(t, db, r.ID, insight.TypeZombie), tc.wantRows)
			require.Len(t, openOf(t, db, r.ID), tc.wantOpened)
		})
	}
}

func TestRun_DoesNotTouchSyncFailure(t *testing.T) {
	db := testutil.NewDB(t).Public
	now := time.Now().UTC().Truncate(time.Millisecond)
	// An online, recently contacted runner with a recent job: nothing fires.
	r := testutil.Runner(t, db, testutil.User(t, db), func(r *runner.Runner) {
		c := now
		r.ContactedAt = &c
	})
	for i := 0; i < 6; i++ {
		testutil.Job(t, db, r, func(j *job.Job) { j.CreatedAt = now.Add(-time.Hour) })
	}
	old := now.Add(-3 * time.Hour)
	sf := testutil.Insight(t, db, r, func(in *insight.Insight) {
		in.Type, in.Severity = insight.TypeSyncFailure, insight.SeverityCritical
		in.DetectedAt, in.LastSeenAt = old, old
	})

	res, err := newService(t, db, now).Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, 0, res.AutoResolved)
	require.Equal(t, 0, res.Updated)

	var got insight.Insight
	require.NoError(t, db.First(&got, sf.ID).Error)
	require.Nil(t, got.ResolvedAt)
	require.WithinDuration(t, old, got.LastSeenAt, time.Second)
}

func TestDBFailureReporter_OpenThenResolve(t *testing.T) {
	db := testutil.NewDB(t).Public
	now := time.Now().UTC().Truncate(time.Millisecond)
	r := testutil.Runner(t, db, testutil.User(t, db))
	later := now.Add(time.Minute)
	clock := now
	rep := insights.NewDBFailureReporter(insights.NewRepository(db), func() time.Time { return clock }, quiet())
	ctx := context.Background()

	require.NoError(t, rep.RunnerSyncFailed(ctx, r.ID, "gitlab unauthorized"))
	rows := allOf(t, db, r.ID, insight.TypeSyncFailure)
	require.Len(t, rows, 1)
	require.Equal(t, insight.SeverityCritical, rows[0].Severity)
	require.Equal(t, "Sync failed: gitlab unauthorized", rows[0].Description)
	require.Equal(t, "gitlab unauthorized", rows[0].Details["reason"])

	clock = later
	require.NoError(t, rep.RunnerSyncFailed(ctx, r.ID, "gitlab error"))
	rows = allOf(t, db, r.ID, insight.TypeSyncFailure)
	require.Len(t, rows, 1)
	require.Equal(t, "gitlab error", rows[0].Details["reason"])
	require.WithinDuration(t, later, rows[0].LastSeenAt, time.Second)

	require.NoError(t, rep.RunnerSyncSucceeded(ctx, r.ID))
	rows = allOf(t, db, r.ID, insight.TypeSyncFailure)
	require.Len(t, rows, 1)
	require.NotNil(t, rows[0].ResolvedAt)
	require.Equal(t, insight.ResolutionAuto, *rows[0].Resolution)

	// no open row: success is a no-op; a deleted runner is not an error
	require.NoError(t, rep.RunnerSyncSucceeded(ctx, r.ID))
	require.NoError(t, rep.RunnerSyncFailed(ctx, 999999, "gitlab error"))
}

func TestFactsLoader_WindowsAndLastJob(t *testing.T) {
	db := testutil.NewDB(t).Public
	now := time.Now().UTC().Truncate(time.Millisecond)
	u := testutil.User(t, db)
	testutil.CostModel(t, db, func(m *costmodel.CostModel) { m.Rate = decimal.NewFromInt(2); m.Currency = "EUR" })
	busy := testutil.Runner(t, db, u)
	// not sync-active: still loaded
	idle := testutil.Runner(t, db, u, func(r *runner.Runner) { r.SyncActive = false })

	mk := func(status string, ago time.Duration) {
		testutil.Job(t, db, busy, func(j *job.Job) {
			j.Status, j.CreatedAt, j.Duration = status, now.Add(-ago), 60
		})
	}
	mk("success", time.Hour)
	mk("success", 48*time.Hour)
	mk("failed", 72*time.Hour)
	mk("success", 10*24*time.Hour) // previous window
	mk("success", 20*24*time.Hour) // before both windows: ignored

	out, err := facts(t, db).Load(context.Background(), now, thresholds())
	require.NoError(t, err)
	require.Len(t, out, 2)
	byID := map[uint64]insights.RunnerFacts{}
	for _, f := range out {
		byID[f.Runner.ID] = f
	}

	f := byID[busy.ID]
	require.EqualValues(t, 3, f.JobsInWindow)
	require.EqualValues(t, 2, f.SuccessInWindow)
	require.EqualValues(t, 1, f.FailedInWindow)
	require.True(t, f.Priced)
	require.Equal(t, "EUR", f.Currency)
	require.True(t, f.CostCurrent.Equal(decimal.NewFromInt(6)), f.CostCurrent.String()) // 3 x 60s at 2/min
	require.True(t, f.CostPrevious.Equal(decimal.NewFromInt(2)), f.CostPrevious.String())
	require.NotNil(t, f.LastJobAt)
	require.WithinDuration(t, now.Add(-time.Hour), *f.LastJobAt, time.Second)

	g := byID[idle.ID]
	require.EqualValues(t, 0, g.JobsInWindow)
	require.Nil(t, g.LastJobAt)
}
