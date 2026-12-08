//go:build integration

package runners_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/services/runners"
	"github.com/florin-rada/grm-back/internal/testutil"
	"gorm.io/gorm"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func upsert(t *testing.T, repo *runners.Repository, db *gorm.DB, r runner.Runner) runner.Runner {
	t.Helper()
	var out runner.Runner
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		var err error
		out, err = repo.UpsertFromGitlab(context.Background(), tx, r)
		return err
	}))
	return out
}

func TestUpsertFromGitlab_UpdatesGitlabAttributesOnly(t *testing.T) {
	db := testutil.NewDB(t).Public
	repo := runners.NewRepository(db)
	first := testutil.User(t, db)
	second := testutil.User(t, db)
	uid := first.ID
	in := runner.Runner{InstanceURL: "https://gl/api/v4", GitlabRunnerID: 42, Description: "one", Paused: true,
		SyncActive: true, RegisteredBy: first.ID, SyncUserID: &uid, Tags: []string{"a", "b", "a"}}
	got := upsert(t, repo, db, in)
	require.NotZero(t, got.ID)
	require.Equal(t, []string{"a", "b"}, got.Tags)

	// A later upsert by someone else with new attributes and tags.
	sid := second.ID
	in.Description, in.Paused, in.Tags = "two", false, []string{"c"}
	in.RegisteredBy, in.SyncUserID, in.SyncActive = second.ID, &sid, false
	again := upsert(t, repo, db, in)
	require.Equal(t, got.ID, again.ID)
	stored, err := repo.Get(context.Background(), got.ID)
	require.NoError(t, err)
	require.Equal(t, "two", stored.Description)
	require.False(t, stored.Paused)
	require.Equal(t, []string{"c"}, stored.Tags)
	require.Equal(t, first.ID, stored.RegisteredBy)
	require.Equal(t, &uid, stored.SyncUserID)
	require.True(t, stored.SyncActive)
}

func TestList_FiltersAndTeams(t *testing.T) {
	db := testutil.NewDB(t).Public
	repo := runners.NewRepository(db)
	u := testutil.User(t, db)
	t1, t2 := testutil.Team(t, db, u), testutil.Team(t, db, u)
	a := testutil.Runner(t, db, u, func(r *runner.Runner) { r.Tags = []string{"go", "x"}; r.Online = true })
	b := testutil.Runner(t, db, u, func(r *runner.Runner) { r.Online = false; r.Status = "offline" })
	testutil.Assign(t, db, t1, a, true)
	testutil.Assign(t, db, t2, a, true)
	testutil.Assign(t, db, t2, b, false)
	ids := []uint64{a.ID, b.ID}
	p := httpapi.Page{Page: 1, PerPage: 10}
	ctx := context.Background()

	all, total, err := repo.List(ctx, ids, runners.ListFilter{}, p)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, all[0].Teams, 2)
	require.Equal(t, []string{"go", "x"}, all[0].Tags)
	require.Equal(t, []string{}, all[1].Tags)

	got, total, err := repo.List(ctx, ids, runners.ListFilter{Tag: "go"}, p)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, a.ID, got[0].ID)

	got, _, err = repo.List(ctx, ids, runners.ListFilter{TeamID: t1.ID}, p)
	require.NoError(t, err)
	require.Len(t, got, 1)

	off := false
	got, _, err = repo.List(ctx, ids, runners.ListFilter{Online: &off, Status: "offline"}, p)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, b.ID, got[0].ID)

	none, total, err := repo.List(ctx, nil, runners.ListFilter{}, p)
	require.NoError(t, err)
	require.Zero(t, total)
	require.Empty(t, none)
}

func TestRegisteredIDsAndSyncUser(t *testing.T) {
	db := testutil.NewDB(t).Public
	repo := runners.NewRepository(db)
	u := testutil.User(t, db)
	r := testutil.Runner(t, db, u)
	m, err := repo.RegisteredIDs(context.Background(), r.InstanceURL, []int64{r.GitlabRunnerID, 999999})
	require.NoError(t, err)
	require.Equal(t, map[int64]uint64{r.GitlabRunnerID: r.ID}, m)

	require.NoError(t, repo.SetSyncUser(context.Background(), r.ID, &u.ID))
	got, err := repo.FindByGitlabID(context.Background(), r.InstanceURL, r.GitlabRunnerID)
	require.NoError(t, err)
	require.Equal(t, &u.ID, got.SyncUserID)

	now := time.Now()
	got.Description, got.ContactedAt, got.Tags = "changed", &now, []string{"t"}
	require.NoError(t, repo.UpdateLocal(context.Background(), got))
	got, err = repo.Get(context.Background(), r.ID)
	require.NoError(t, err)
	require.Equal(t, "changed", got.Description)
	require.Equal(t, []string{"t"}, got.Tags)
}
