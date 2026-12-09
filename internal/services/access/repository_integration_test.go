//go:build integration

package access_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/services/access"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func TestVisibleRunnerIDs_UnionAcrossTeams(t *testing.T) {
	db := testutil.NewDB(t)
	me := testutil.User(t, db.Public)
	other := testutil.User(t, db.Public)
	t1 := testutil.Team(t, db.Public, me)
	t2 := testutil.Team(t, db.Public, other)
	testutil.Member(t, db.Public, t2, me, team.RoleMember)
	foreign := testutil.Team(t, db.Public, other)

	shared := testutil.Runner(t, db.Public, me)
	only1 := testutil.Runner(t, db.Public, me)
	alien := testutil.Runner(t, db.Public, other)
	testutil.Assign(t, db.Public, t1, shared, false)
	testutil.Assign(t, db.Public, t2, shared, false)
	testutil.Assign(t, db.Public, t1, only1, false)
	testutil.Assign(t, db.Public, foreign, alien, false)

	ids, err := access.NewRepository(db.Public).VisibleRunnerIDs(context.Background(), me.ID)
	require.NoError(t, err)
	require.Equal(t, []uint64{shared.ID, only1.ID}, ids)
}

func TestBestRunnerRole_MaxAcrossTeams(t *testing.T) {
	db := testutil.NewDB(t)
	me := testutil.User(t, db.Public)
	other := testutil.User(t, db.Public)
	t1 := testutil.Team(t, db.Public, other)
	t2 := testutil.Team(t, db.Public, other)
	testutil.Member(t, db.Public, t1, me, team.RoleMember)
	testutil.Member(t, db.Public, t2, me, team.RoleAdmin)
	r := testutil.Runner(t, db.Public, other)
	testutil.Assign(t, db.Public, t1, r, false)
	testutil.Assign(t, db.Public, t2, r, false)
	repo := access.NewRepository(db.Public)

	role, found, err := repo.BestRunnerRole(context.Background(), me.ID, r.ID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, team.RoleAdmin, role)

	_, found, err = repo.BestRunnerRole(context.Background(), 999999, r.ID)
	require.NoError(t, err)
	require.False(t, found)
}
