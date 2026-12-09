//go:build integration

package teams_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/services/access"
	"github.com/florin-rada/grm-back/internal/services/offers"
	"github.com/florin-rada/grm-back/internal/services/teams"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func TestRepository_CreateDuplicateAndMembership(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	s := teams.NewService(teams.NewRepository(db.Public), access.NewService(access.NewRepository(db.Public)), offers.NewRepository(db.Public))
	ctx := context.Background()

	tm, err := s.Create(ctx, u.ID, "A", "")
	require.NoError(t, err)
	require.False(t, tm.IsPersonal)
	sum, err := s.Get(ctx, u.ID, tm.ID)
	require.NoError(t, err)
	require.Equal(t, team.RoleOwner, sum.Role)
	require.EqualValues(t, 1, sum.MemberCount)

	_, err = s.Create(ctx, u.ID, "A", "")
	require.ErrorIs(t, err, apperr.ErrConflict)
}

func TestRepository_ListPaginates(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	s := teams.NewService(teams.NewRepository(db.Public), access.NewService(access.NewRepository(db.Public)), offers.NewRepository(db.Public))
	ctx := context.Background()
	for _, n := range []string{"a", "b", "c"} {
		_, err := s.Create(ctx, u.ID, n, "")
		require.NoError(t, err)
	}
	items, total, err := s.ListForUser(ctx, u.ID, httpapi.Page{Page: 2, PerPage: 2})
	require.NoError(t, err)
	require.EqualValues(t, 3, total)
	require.Len(t, items, 1)
}

func TestRepository_ConcurrentDeleteIsSafe(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	tm := testutil.Team(t, db.Public, u)
	s := teams.NewService(teams.NewRepository(db.Public), access.NewService(access.NewRepository(db.Public)), offers.NewRepository(db.Public))

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = s.Delete(context.Background(), u.ID, tm.ID) }()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else {
			require.ErrorIs(t, err, apperr.ErrNotFound)
		}
	}
	require.Equal(t, 1, ok)
}
