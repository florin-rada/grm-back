//go:build integration

package cost_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/models/costmodel"
	"github.com/florin-rada/grm-back/internal/services/cost"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func TestForRunners_TeamsAndGlobalOnly(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	t1, t2 := testutil.Team(t, db, u), testutil.Team(t, db, u)
	g := testutil.CostModel(t, db)
	m1 := testutil.CostModel(t, db, func(m *costmodel.CostModel) { m.Type, m.TeamID = costmodel.TypePerTeam, &t1.ID })
	testutil.CostModel(t, db, func(m *costmodel.CostModel) { m.Type, m.TeamID = costmodel.TypePerTeam, &t2.ID })
	repo := cost.NewModelsRepository(db)

	got, err := repo.ForRunners(context.Background(), []uint64{t1.ID})
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, g.ID, got[0].ID)
	require.Equal(t, m1.ID, got[1].ID)

	got, err = repo.ForRunners(context.Background(), nil)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, g.ID, got[0].ID)
}
