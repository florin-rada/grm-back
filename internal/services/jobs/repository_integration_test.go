//go:build integration

package jobs_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/services/jobs"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func named(n string) func(*job.Job) { return func(j *job.Job) { j.Name = n } }

func ago(h int) func(*job.Job) {
	return func(j *job.Job) {
		j.CreatedAt = time.Now().UTC().Truncate(time.Millisecond).Add(-time.Duration(h) * time.Hour)
	}
}

func TestSearch_LikeEscapesWildcards(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	r := testutil.Runner(t, db.Public, u)
	lit := testutil.Job(t, db.Public, r, named("a%"))
	testutil.Job(t, db.Public, r, named("ab"))
	testutil.Job(t, db.Public, r, named("a_"))
	testutil.Job(t, db.Public, r, named("a\\b"))
	repo := jobs.NewRepository(db.Public)
	p := httpapi.Page{Page: 1, PerPage: 25}

	got, total, err := repo.Search(context.Background(), []uint64{r.ID}, job.SearchArgs{Name: "a%"}, p)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, got, 1)
	require.Equal(t, lit.ID, got[0].ID)

	got, _, err = repo.Search(context.Background(), []uint64{r.ID}, job.SearchArgs{Name: "a_"}, p)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "a_", got[0].Name)

	got, _, err = repo.Search(context.Background(), []uint64{r.ID}, job.SearchArgs{Name: `a\`}, p)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, `a\b`, got[0].Name)
}

func TestSearch_StatusMulti(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	r := testutil.Runner(t, db.Public, u)
	for _, s := range []string{"success", "failed", "running", "canceled"} {
		testutil.Job(t, db.Public, r, func(j *job.Job) { j.Status = s })
	}
	got, total, err := jobs.NewRepository(db.Public).Search(context.Background(), []uint64{r.ID},
		job.SearchArgs{Statuses: []string{"failed", "running"}}, httpapi.Page{Page: 1, PerPage: 25})
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.ElementsMatch(t, []string{"failed", "running"}, []string{got[0].Status, got[1].Status})
}

func TestSearch_Pagination_Total(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	r := testutil.Runner(t, db.Public, u)
	var ids []uint64 // newest first
	for h := 1; h <= 5; h++ {
		ids = append(ids, testutil.Job(t, db.Public, r, ago(h)).ID)
	}
	repo := jobs.NewRepository(db.Public)

	got, total, err := repo.Search(context.Background(), []uint64{r.ID}, job.SearchArgs{}, httpapi.Page{Page: 2, PerPage: 2})
	require.NoError(t, err)
	require.EqualValues(t, 5, total)
	require.Len(t, got, 2)
	require.Equal(t, []uint64{ids[2], ids[3]}, []uint64{got[0].ID, got[1].ID})

	got, _, err = repo.Search(context.Background(), []uint64{r.ID}, job.SearchArgs{Order: "asc"}, httpapi.Page{Page: 1, PerPage: 2})
	require.NoError(t, err)
	require.Equal(t, []uint64{ids[4], ids[3]}, []uint64{got[0].ID, got[1].ID})
}

func TestSearch_EmptyScope(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	testutil.Job(t, db.Public, testutil.Runner(t, db.Public, u))
	got, total, err := jobs.NewRepository(db.Public).Search(context.Background(), nil, job.SearchArgs{}, httpapi.Page{Page: 1, PerPage: 25})
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Empty(t, got)
	require.Zero(t, total)
}

func TestLatest_OrderAndLimit(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	r := testutil.Runner(t, db.Public, u)
	other := testutil.Runner(t, db.Public, u)
	testutil.Job(t, db.Public, r, ago(3))
	mid := testutil.Job(t, db.Public, r, ago(2))
	newest := testutil.Job(t, db.Public, r, ago(1))
	testutil.Job(t, db.Public, other, ago(0))
	got, err := jobs.NewRepository(db.Public).Latest(context.Background(), r.ID, 2)
	require.NoError(t, err)
	require.Equal(t, []uint64{newest.ID, mid.ID}, []uint64{got[0].ID, got[1].ID})
}
