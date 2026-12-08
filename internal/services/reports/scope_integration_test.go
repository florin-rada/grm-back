//go:build integration

package reports_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/services/access"
	"github.com/florin-rada/grm-back/internal/services/reports"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func newScoper(db *testutil.TestDB) *reports.Scoper {
	return reports.NewScoper(access.NewService(access.NewRepository(db.Public)), reports.NewRepository(db.Public))
}

func TestScopeRunners_TagsAnyMatch(t *testing.T) {
	db := testutil.NewDB(t)
	me := testutil.User(t, db.Public)
	tm := testutil.Team(t, db.Public, me)
	a := testutil.Runner(t, db.Public, me, func(r *runner.Runner) { r.Tags = []string{"docker"} })
	b := testutil.Runner(t, db.Public, me, func(r *runner.Runner) { r.Tags = []string{"linux", "gpu"} })
	c := testutil.Runner(t, db.Public, me, func(r *runner.Runner) { r.Tags = []string{"windows"} })
	for _, r := range []runner.Runner{a, b, c} {
		testutil.Assign(t, db.Public, tm, r, false)
	}
	// Tagged but not visible to me.
	other := testutil.User(t, db.Public)
	foreign := testutil.Runner(t, db.Public, other, func(r *runner.Runner) { r.Tags = []string{"docker"} })
	testutil.Assign(t, db.Public, testutil.Team(t, db.Public, other), foreign, false)

	ids, err := newScoper(db).ScopeRunners(context.Background(), me.ID, report.Filter{Tags: []string{"docker", "gpu"}})
	require.NoError(t, err)
	require.Equal(t, []uint64{a.ID, b.ID}, ids)

	ids, err = newScoper(db).ScopeRunners(context.Background(), me.ID, report.Filter{Tags: []string{"nothing"}})
	require.NoError(t, err)
	require.Empty(t, ids)
}

func TestScopeRunners_ForeignTeam404(t *testing.T) {
	db := testutil.NewDB(t)
	me := testutil.User(t, db.Public)
	other := testutil.User(t, db.Public)
	foreign := testutil.Team(t, db.Public, other)

	_, err := newScoper(db).ScopeRunners(context.Background(), me.ID, report.Filter{TeamIDs: []uint64{foreign.ID}})
	require.ErrorIs(t, err, apperr.ErrNotFound)
}

func TestScopeRunners_ForeignRunnerID404(t *testing.T) {
	db := testutil.NewDB(t)
	me := testutil.User(t, db.Public)
	mine := testutil.Team(t, db.Public, me)
	ok := testutil.Runner(t, db.Public, me)
	testutil.Assign(t, db.Public, mine, ok, false)
	other := testutil.User(t, db.Public)
	alien := testutil.Runner(t, db.Public, other)
	testutil.Assign(t, db.Public, testutil.Team(t, db.Public, other), alien, false)

	_, err := newScoper(db).ScopeRunners(context.Background(), me.ID,
		report.Filter{RunnerIDs: []uint64{ok.ID, alien.ID}, Tags: []string{"x"}})
	require.ErrorIs(t, err, apperr.ErrNotFound)

	ids, err := newScoper(db).ScopeRunners(context.Background(), me.ID, report.Filter{RunnerIDs: []uint64{ok.ID}})
	require.NoError(t, err)
	require.Equal(t, []uint64{ok.ID}, ids)
}
