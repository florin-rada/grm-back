//go:build integration

package cost_test

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/costmodel"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/services/access"
	"github.com/florin-rada/grm-back/internal/services/cost"
	"github.com/florin-rada/grm-back/internal/services/reports"
	"github.com/florin-rada/grm-back/internal/testutil"
)

var day0 = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

func calc(t *testing.T, db *gorm.DB) *cost.Calculator {
	acc := access.NewService(access.NewRepository(db))
	repo := reports.NewRepository(db)
	return cost.NewCalculator(reports.NewScoper(acc, repo), repo, cost.NewModelsRepository(db), testutil.CostConfig(t))
}

func filter(days int) report.Filter {
	return report.Filter{From: day0, To: day0.AddDate(0, 0, days), Bucket: report.BucketDay}
}

// jobAt inserts a job of the given duration seconds at noon of day.
func jobAt(t *testing.T, db *gorm.DB, r runner.Runner, day int, secs float64) {
	t.Helper()
	testutil.Job(t, db, r, func(j *job.Job) {
		j.CreatedAt = day0.AddDate(0, 0, day).Add(12 * time.Hour)
		j.Duration = secs
	})
}

func rateModel(t *testing.T, db *gorm.DB, typ costmodel.Type, tm *team.Team, rate, cur string, mut ...func(*costmodel.CostModel)) {
	t.Helper()
	testutil.CostModel(t, db, func(m *costmodel.CostModel) {
		m.Type, m.Rate, m.Currency = typ, decimal.RequireFromString(rate), cur
		if tm != nil {
			m.TeamID = &tm.ID
		}
		for _, f := range mut {
			f(m)
		}
	})
}

func amount(t *testing.T, m cost.Moneys, cur string) string {
	t.Helper()
	for _, x := range m {
		if x.Currency == cur {
			return x.Amount.Round(2).StringFixed(2)
		}
	}
	t.Fatalf("currency %s not found in %v", cur, m)
	return ""
}

func TestCostReport_ByRunner(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	tm := testutil.Team(t, db, u)
	a := testutil.Runner(t, db, u, func(r *runner.Runner) { r.Description = "alpha" })
	b := testutil.Runner(t, db, u, func(r *runner.Runner) { r.Description = "" })
	testutil.Assign(t, db, tm, a, false)
	testutil.Assign(t, db, tm, b, false)
	rateModel(t, db, costmodel.TypePerTeam, &tm, "0.5", "USD")
	rateModel(t, db, costmodel.TypePerRunner, &tm, "2", "USD", func(m *costmodel.CostModel) { m.RunnerID = &a.ID })
	jobAt(t, db, a, 0, 90)  // 1.5 min * 2 = 3.00
	jobAt(t, db, b, 1, 120) // 2 min * 0.5 = 1.00

	out, err := calc(t, db).Breakdown(context.Background(), u.ID, filter(3), "runner")
	require.NoError(t, err)
	require.Equal(t, "4.00", amount(t, out.Totals, "USD"))
	require.EqualValues(t, 0, out.UnpricedJobs)
	require.Len(t, out.Groups, 2)
	require.Equal(t, a.ID, out.Groups[0].ID)
	require.Equal(t, "alpha", out.Groups[0].Label)
	require.Equal(t, "3.00", amount(t, out.Groups[0].Costs, "USD"))
	require.EqualValues(t, 1, out.Groups[0].JobCount)
	require.Equal(t, "runner #", out.Groups[1].Label[:8])
	require.Equal(t, "1.00", amount(t, out.Groups[1].Costs, "USD"))
}

func TestCostReport_ByTeam_SharedRunnerCountsForEach(t *testing.T) {
	db := testutil.NewDB(t).Public
	u, stranger := testutil.User(t, db), testutil.User(t, db)
	t1, t2 := testutil.Team(t, db, u), testutil.Team(t, db, u)
	foreign := testutil.Team(t, db, stranger)
	r := testutil.Runner(t, db, u)
	testutil.Assign(t, db, t1, r, true)
	testutil.Assign(t, db, t2, r, true)
	testutil.Assign(t, db, foreign, r, true)
	rateModel(t, db, costmodel.TypePerTeam, &t1, "1", "USD")
	jobAt(t, db, r, 0, 60)

	out, err := calc(t, db).Breakdown(context.Background(), u.ID, filter(3), "team")
	require.NoError(t, err)
	require.Equal(t, "1.00", amount(t, out.Totals, "USD"))
	require.Len(t, out.Groups, 2) // the foreign team never appears
	byID := map[uint64]cost.CostGroup{}
	for _, g := range out.Groups {
		byID[g.ID] = g
		require.NotEqual(t, foreign.ID, g.ID)
	}
	require.EqualValues(t, 1, byID[t1.ID].JobCount)
	require.EqualValues(t, 1, byID[t2.ID].JobCount)
	require.Equal(t, t1.Name, byID[t1.ID].Label)
	require.Equal(t, t2.Name, byID[t2.ID].Label)
}

func TestCostReport_UnpricedJobs(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	tm := testutil.Team(t, db, u)
	priced := testutil.Runner(t, db, u)
	bare := testutil.Runner(t, db, u)
	testutil.Assign(t, db, tm, priced, false)
	testutil.Assign(t, db, tm, bare, false)
	rateModel(t, db, costmodel.TypePerRunner, &tm, "1", "USD", func(m *costmodel.CostModel) { m.RunnerID = &priced.ID })
	jobAt(t, db, priced, 0, 60)
	jobAt(t, db, bare, 0, 60)
	jobAt(t, db, bare, 1, 60)

	out, err := calc(t, db).Breakdown(context.Background(), u.ID, filter(3), "runner")
	require.NoError(t, err)
	require.EqualValues(t, 2, out.UnpricedJobs)
	require.Equal(t, "1.00", amount(t, out.Totals, "USD"))
	require.Len(t, out.Groups, 2)
	require.Equal(t, bare.ID, out.Groups[1].ID)
	require.Empty(t, out.Groups[1].Costs)
	require.EqualValues(t, 2, out.Groups[1].JobCount)
	require.EqualValues(t, 2, out.Groups[1].UnpricedJobs)
	require.InDelta(t, 120, out.Groups[1].DurationSeconds, 0.001)
}

func TestCostReport_MixedCurrencies(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	t1, t2 := testutil.Team(t, db, u), testutil.Team(t, db, u)
	r1, r2 := testutil.Runner(t, db, u), testutil.Runner(t, db, u)
	testutil.Assign(t, db, t1, r1, false)
	testutil.Assign(t, db, t2, r2, false)
	rateModel(t, db, costmodel.TypePerTeam, &t1, "1", "USD")
	rateModel(t, db, costmodel.TypePerTeam, &t2, "3", "EUR")
	jobAt(t, db, r1, 0, 60)
	jobAt(t, db, r2, 0, 60)

	out, err := calc(t, db).Breakdown(context.Background(), u.ID, filter(3), "none")
	require.NoError(t, err)
	require.Len(t, out.Totals, 2)
	require.Equal(t, "EUR", out.Totals[0].Currency)
	require.Equal(t, "3.00", amount(t, out.Totals, "EUR"))
	require.Equal(t, "1.00", amount(t, out.Totals, "USD"))
	require.NotNil(t, out.Groups)
	require.Empty(t, out.Groups)

	_, err = calc(t, db).Breakdown(context.Background(), u.ID, filter(3), "bogus")
	require.ErrorIs(t, err, apperr.ErrValidation)
}

func TestCostTrends_DenseAndZeroFilledCurrencies(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	t1, t2 := testutil.Team(t, db, u), testutil.Team(t, db, u)
	r1, r2 := testutil.Runner(t, db, u), testutil.Runner(t, db, u)
	testutil.Assign(t, db, t1, r1, false)
	testutil.Assign(t, db, t2, r2, false)
	rateModel(t, db, costmodel.TypePerTeam, &t1, "1", "USD")
	rateModel(t, db, costmodel.TypePerTeam, &t2, "3", "EUR")
	jobAt(t, db, r1, 0, 60)
	jobAt(t, db, r2, 2, 60)

	pts, err := calc(t, db).Trends(context.Background(), u.ID, filter(4))
	require.NoError(t, err)
	require.Len(t, pts, 4)
	for i, p := range pts {
		require.Equal(t, day0.AddDate(0, 0, i), p.BucketStart)
		require.Len(t, p.Costs, 2)
		require.Equal(t, "EUR", p.Costs[0].Currency)
	}
	require.Equal(t, "1.00", amount(t, pts[0].Costs, "USD"))
	require.Equal(t, "0.00", amount(t, pts[0].Costs, "EUR"))
	require.Equal(t, "0.00", amount(t, pts[1].Costs, "USD"))
	require.Equal(t, "3.00", amount(t, pts[2].Costs, "EUR"))

	// An empty scope still gives dense points, with no currencies.
	other := testutil.User(t, db)
	pts, err = calc(t, db).Trends(context.Background(), other.ID, filter(3))
	require.NoError(t, err)
	require.Len(t, pts, 3)
	for _, p := range pts {
		require.NotNil(t, p.Costs)
		require.Empty(t, p.Costs)
	}
}

func TestCostReport_ForeignTeamFilter404(t *testing.T) {
	db := testutil.NewDB(t).Public
	u, other := testutil.User(t, db), testutil.User(t, db)
	foreign := testutil.Team(t, db, other)
	f := filter(3)
	f.TeamIDs = []uint64{foreign.ID}
	_, err := calc(t, db).Breakdown(context.Background(), u.ID, f, "runner")
	require.ErrorIs(t, err, apperr.ErrNotFound)
	_, err = calc(t, db).Trends(context.Background(), u.ID, f)
	require.ErrorIs(t, err, apperr.ErrNotFound)
}

func TestTopJobs_RankedByCostNotDuration(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	tm := testutil.Team(t, db, u)
	cheap := testutil.Runner(t, db, u)
	dear := testutil.Runner(t, db, u)
	testutil.Assign(t, db, tm, cheap, false)
	testutil.Assign(t, db, tm, dear, false)
	rateModel(t, db, costmodel.TypePerRunner, &tm, "0.1", "USD", func(m *costmodel.CostModel) { m.RunnerID = &cheap.ID })
	rateModel(t, db, costmodel.TypePerRunner, &tm, "1", "USD", func(m *costmodel.CostModel) { m.RunnerID = &dear.ID })
	// The dearer job is created FIRST (lower id), so id order can't produce
	// the expected ranking by accident.
	jobAt(t, db, dear, 0, 120)  // 2 min * 1.0 = 2.00
	jobAt(t, db, cheap, 0, 600) // 10 min * 0.1 = 1.00

	out, err := calc(t, db).TopJobs(context.Background(), u.ID, filter(3), 10)
	require.NoError(t, err)
	require.Len(t, out["USD"], 2)
	require.Equal(t, dear.ID, out["USD"][0].Job.RunnerID)
	require.Equal(t, "2.00", out["USD"][0].Cost.Amount.StringFixed(2))
	require.Equal(t, cheap.ID, out["USD"][1].Job.RunnerID)
	require.Equal(t, "1.00", out["USD"][1].Cost.Amount.StringFixed(2))

	out, err = calc(t, db).TopJobs(context.Background(), u.ID, filter(3), 1)
	require.NoError(t, err)
	require.Len(t, out["USD"], 1)
	require.Equal(t, dear.ID, out["USD"][0].Job.RunnerID, "the limit keeps the costliest job")
}

func TestTopJobs_PerCurrency(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	tm := testutil.Team(t, db, u)
	usd := testutil.Runner(t, db, u)
	eur := testutil.Runner(t, db, u)
	testutil.Assign(t, db, tm, usd, false)
	testutil.Assign(t, db, tm, eur, false)
	rateModel(t, db, costmodel.TypePerRunner, &tm, "1", "USD", func(m *costmodel.CostModel) { m.RunnerID = &usd.ID })
	rateModel(t, db, costmodel.TypePerRunner, &tm, "2", "EUR", func(m *costmodel.CostModel) { m.RunnerID = &eur.ID })
	jobAt(t, db, usd, 0, 60)
	jobAt(t, db, eur, 0, 60)

	out, err := calc(t, db).TopJobs(context.Background(), u.ID, filter(3), 10)
	require.NoError(t, err)
	require.Len(t, out, 2)
	require.Len(t, out["USD"], 1)
	require.Len(t, out["EUR"], 1)
	require.Equal(t, usd.ID, out["USD"][0].Job.RunnerID)
	require.Equal(t, "2.00", out["EUR"][0].Cost.Amount.StringFixed(2))
	require.Equal(t, "EUR", out["EUR"][0].Cost.Currency)

	runners, err := calc(t, db).TopRunners(context.Background(), u.ID, filter(3), 10)
	require.NoError(t, err)
	require.Len(t, runners["USD"], 1)
	require.Len(t, runners["EUR"], 1)
	require.EqualValues(t, 1, runners["EUR"][0].JobCount)
	require.Equal(t, "2.00", runners["EUR"][0].Cost.Amount.StringFixed(2))
}

func TestTopJobs_UnpricedExcluded(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	tm := testutil.Team(t, db, u)
	priced := testutil.Runner(t, db, u)
	unpriced := testutil.Runner(t, db, u)
	testutil.Assign(t, db, tm, priced, false)
	testutil.Assign(t, db, tm, unpriced, false)
	rateModel(t, db, costmodel.TypePerRunner, &tm, "1", "USD", func(m *costmodel.CostModel) { m.RunnerID = &priced.ID })
	jobAt(t, db, priced, 0, 60)
	jobAt(t, db, unpriced, 0, 6000)

	out, err := calc(t, db).TopJobs(context.Background(), u.ID, filter(3), 10)
	require.NoError(t, err)
	require.Len(t, out["USD"], 1)
	require.Equal(t, priced.ID, out["USD"][0].Job.RunnerID)

	runners, err := calc(t, db).TopRunners(context.Background(), u.ID, filter(3), 10)
	require.NoError(t, err)
	require.Len(t, runners["USD"], 1)
	require.Equal(t, priced.ID, runners["USD"][0].RunnerID)

	// No priced runner at all, or no runner in scope: empty maps, not nil.
	empty := testutil.User(t, db)
	out, err = calc(t, db).TopJobs(context.Background(), empty.ID, filter(3), 10)
	require.NoError(t, err)
	require.NotNil(t, out)
	require.Empty(t, out)
}

func TestTopRunners_OrderAndLimit(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	tm := testutil.Team(t, db, u)
	a := testutil.Runner(t, db, u, func(r *runner.Runner) { r.Description = "a" })
	b := testutil.Runner(t, db, u, func(r *runner.Runner) { r.Description = "" })
	testutil.Assign(t, db, tm, a, false)
	testutil.Assign(t, db, tm, b, false)
	rateModel(t, db, costmodel.TypePerTeam, &tm, "1", "USD")
	jobAt(t, db, a, 0, 60)
	jobAt(t, db, b, 0, 60)
	jobAt(t, db, b, 1, 60)

	out, err := calc(t, db).TopRunners(context.Background(), u.ID, filter(3), 10)
	require.NoError(t, err)
	require.Len(t, out["USD"], 2)
	require.Equal(t, b.ID, out["USD"][0].RunnerID)
	require.EqualValues(t, 2, out["USD"][0].JobCount)
	require.Equal(t, "runner #", out["USD"][0].Description[:8])
	require.Equal(t, "2.00", out["USD"][0].Cost.Amount.StringFixed(2))
	require.Equal(t, "a", out["USD"][1].Description)

	out, err = calc(t, db).TopRunners(context.Background(), u.ID, filter(3), 1)
	require.NoError(t, err)
	require.Len(t, out["USD"], 1)
}

func TestTopRunners_LimitBounds(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	for _, l := range []int{0, 101, -1} {
		_, err := calc(t, db).TopRunners(context.Background(), u.ID, filter(3), l)
		require.ErrorIs(t, err, apperr.ErrValidation, l)
		_, err = calc(t, db).TopJobs(context.Background(), u.ID, filter(3), l)
		require.ErrorIs(t, err, apperr.ErrValidation, l)
	}
}

func TestAnomalies_BaselineIncludesZeroDaysAndPreFromWindow(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	tm := testutil.Team(t, db, u)
	r := testutil.Runner(t, db, u)
	testutil.Assign(t, db, tm, r, false)
	rateModel(t, db, costmodel.TypePerTeam, &tm, "1", "USD")
	unpriced := testutil.Runner(t, db, u) // no team, no model: excluded
	jobAt(t, db, unpriced, 7, 6000)

	// The reported window is days 7..9; days 0..6 are the pre-from baseline.
	jobAt(t, db, r, 0, 4200) // 70.00 on day 0; days 1..6 have no jobs (zero)
	jobAt(t, db, r, 7, 960)  // 16.00 -> mean(days 0..6) = 10.00 -> +60 %
	jobAt(t, db, r, 9, 300)  // 5.00 -> mean(days 2..8) = 16/7 -> +118.75 %
	f := report.Filter{From: day0.AddDate(0, 0, 7), To: day0.AddDate(0, 0, 10), Bucket: report.BucketWeek}

	got, err := calc(t, db).Anomalies(context.Background(), u.ID, f)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, day0.AddDate(0, 0, 7), got[0].Day)
	require.Equal(t, "USD", got[0].Currency)
	require.Equal(t, "16.00", got[0].Cost.Amount.Round(2).StringFixed(2))
	require.Equal(t, "10.00", got[0].BaselineMean.Amount.Round(2).StringFixed(2))
	require.Equal(t, 60.0, got[0].PctAbove)
	require.Equal(t, day0.AddDate(0, 0, 9), got[1].Day)
	require.Equal(t, 118.75, got[1].PctAbove)
}

func TestAnomalies_EmptyScopeAndForeignTeam(t *testing.T) {
	db := testutil.NewDB(t).Public
	u, stranger := testutil.User(t, db), testutil.User(t, db)
	foreign := testutil.Team(t, db, stranger)

	got, err := calc(t, db).Anomalies(context.Background(), u.ID, filter(3))
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Empty(t, got)

	f := filter(3)
	f.TeamIDs = []uint64{foreign.ID}
	_, err = calc(t, db).Anomalies(context.Background(), u.ID, f)
	require.ErrorIs(t, err, apperr.ErrNotFound)
}
