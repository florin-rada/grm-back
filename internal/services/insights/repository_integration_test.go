//go:build integration

package insights_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/insight"
	"github.com/florin-rada/grm-back/internal/services/insights"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func newInsight(runnerID uint64, typ insight.Type) insight.Insight {
	now := time.Now().UTC().Truncate(time.Millisecond)
	return insight.Insight{
		RunnerID: runnerID, Type: typ, Severity: insight.SeverityWarning,
		Description: "d", DetectedAt: now, LastSeenAt: now,
	}
}

func TestInsert_SecondOpenSameTypeConflicts(t *testing.T) {
	db := testutil.NewDB(t).Public
	r := testutil.Runner(t, db, testutil.User(t, db))
	repo := insights.NewRepository(db)
	ctx := context.Background()

	_, err := repo.Insert(ctx, newInsight(r.ID, insight.TypeZombie))
	require.NoError(t, err)
	_, err = repo.Insert(ctx, newInsight(r.ID, insight.TypeZombie))
	require.ErrorIs(t, err, apperr.ErrConflict)
	// a different type is fine
	_, err = repo.Insert(ctx, newInsight(r.ID, insight.TypeIdle))
	require.NoError(t, err)
}

func TestResolve_ThenInsertAllowed(t *testing.T) {
	db := testutil.NewDB(t).Public
	r := testutil.Runner(t, db, testutil.User(t, db))
	repo := insights.NewRepository(db)
	ctx := context.Background()

	in := testutil.Insight(t, db, r)
	ok, err := repo.Resolve(ctx, in.ID, time.Now().UTC(), nil, insight.ResolutionAuto)
	require.NoError(t, err)
	require.True(t, ok)

	_, err = repo.Insert(ctx, newInsight(r.ID, insight.TypeIdle))
	require.NoError(t, err)
	open, err := repo.Open(ctx)
	require.NoError(t, err)
	require.Len(t, open, 1)
	require.NotEqual(t, in.ID, open[0].ID)
}

func TestResolve_Twice_SecondFalse(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	r := testutil.Runner(t, db, u)
	repo := insights.NewRepository(db)
	ctx := context.Background()

	in := testutil.Insight(t, db, r)
	ok, err := repo.Resolve(ctx, in.ID, time.Now().UTC(), &u.ID, insight.ResolutionManual)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = repo.Resolve(ctx, in.ID, time.Now().UTC(), &u.ID, insight.ResolutionManual)
	require.NoError(t, err)
	require.False(t, ok)

	last, err := repo.LastManualResolve(ctx)
	require.NoError(t, err)
	require.Contains(t, last, insights.RunnerType{RunnerID: r.ID, Type: insight.TypeIdle})
}

func TestTouch_OnlyOpen(t *testing.T) {
	db := testutil.NewDB(t).Public
	r := testutil.Runner(t, db, testutil.User(t, db))
	repo := insights.NewRepository(db)
	ctx := context.Background()

	in := testutil.Insight(t, db, r)
	seen := time.Now().UTC().Truncate(time.Millisecond).Add(time.Minute)
	require.NoError(t, repo.Touch(ctx, in.ID, seen, map[string]any{"value": 5}, insight.SeverityCritical, "new"))
	open, err := repo.Open(ctx)
	require.NoError(t, err)
	require.Len(t, open, 1)
	require.Equal(t, insight.SeverityCritical, open[0].Severity)
	require.Equal(t, "new", open[0].Description)
	require.EqualValues(t, 5, open[0].Details["value"])
	require.True(t, seen.Equal(open[0].LastSeenAt))

	// A resolved row is never touched.
	ok, err := repo.Resolve(ctx, in.ID, seen, nil, "auto")
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, repo.Touch(ctx, in.ID, seen.Add(time.Hour), map[string]any{"value": 9}, insight.SeverityInfo, "late"))
	var got insight.Insight
	require.NoError(t, db.First(&got, in.ID).Error)
	require.Equal(t, "new", got.Description)
	require.True(t, seen.Equal(got.LastSeenAt))
}

func TestList_StatusFilter(t *testing.T) {
	db := testutil.NewDB(t).Public
	r := testutil.Runner(t, db, testutil.User(t, db))
	repo := insights.NewRepository(db)
	ctx := context.Background()
	page := httpapi.Page{Page: 1, PerPage: 25}

	resolvedAt := time.Now().UTC().Truncate(time.Millisecond)
	auto := insight.ResolutionAuto
	resolved := testutil.Insight(t, db, r, func(i *insight.Insight) {
		i.ResolvedAt, i.Resolution = &resolvedAt, &auto
	})
	open := testutil.Insight(t, db, r)

	ids := func(xs []insight.Insight) []uint64 {
		var out []uint64
		for _, x := range xs {
			out = append(out, x.ID)
		}
		return out
	}

	got, total, err := repo.List(ctx, []uint64{r.ID}, insights.ListFilter{}, page)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, []uint64{open.ID}, ids(got))

	got, total, err = repo.List(ctx, []uint64{r.ID}, insights.ListFilter{Status: "resolved"}, page)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, []uint64{resolved.ID}, ids(got))

	got, total, err = repo.List(ctx, []uint64{r.ID}, insights.ListFilter{Status: "all"}, page)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, got, 2)

	got, total, err = repo.List(ctx, []uint64{r.ID}, insights.ListFilter{Status: "all", Types: []insight.Type{insight.TypeZombie}}, page)
	require.NoError(t, err)
	require.EqualValues(t, 0, total)
	require.Empty(t, got)

	_, _, err = repo.List(ctx, []uint64{r.ID}, insights.ListFilter{Status: "bogus"}, page)
	require.ErrorIs(t, err, apperr.ErrValidation)

	got, total, err = repo.List(ctx, nil, insights.ListFilter{}, page)
	require.NoError(t, err)
	require.EqualValues(t, 0, total)
	require.NotNil(t, got)
	require.Empty(t, got)
}
