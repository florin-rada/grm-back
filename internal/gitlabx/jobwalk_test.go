package gitlabx

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	gl "gitlab.com/gitlab-org/api/client-go/v2"

	"github.com/florin-rada/grm-back/internal/gitlabx/gitlabtest"
)

func walkClient(t *testing.T, f *gitlabtest.Fake) *gl.Client {
	t.Helper()
	c, err := gl.NewClient("tok", gl.WithBaseURL(f.URL()))
	require.NoError(t, err)
	return c
}

// seedJobs adds jobs lo..hi; job i is created at base + i minutes.
func seedJobs(f *gitlabtest.Fake, runnerID, lo, hi int64, base time.Time) {
	jobs := make([]gl.Job, 0, hi-lo+1)
	for i := lo; i <= hi; i++ {
		ct := base.Add(time.Duration(i) * time.Minute)
		jobs = append(jobs, gl.Job{ID: i, CreatedAt: &ct})
	}
	f.AddRunnerJobs(runnerID, jobs)
}

func ids(jobs []*gl.Job) []int64 {
	out := make([]int64, len(jobs))
	for i, j := range jobs {
		out[i] = j.ID
	}
	return out
}

func TestWalkNewJobs_StopsAtCursor(t *testing.T) {
	f := gitlabtest.New(t)
	seedJobs(f, 5, 1, 250, time.Now().Add(-24*time.Hour))
	cursor := int64(200)
	res, err := WalkNewJobs(context.Background(), walkClient(t, f), 5, &cursor, WalkLimits{MaxPages: 50})
	require.NoError(t, err)
	require.Len(t, res.Jobs, 50)
	require.Equal(t, int64(250), res.Jobs[0].ID)
	require.Equal(t, int64(201), res.Jobs[49].ID)
	require.Equal(t, 1, res.Pages)
	require.False(t, res.HitPageCap)
	require.NotNil(t, res.HighestID)
	require.Equal(t, int64(250), *res.HighestID)
}

func TestWalkNewJobs_StopsAtHorizon(t *testing.T) {
	f := gitlabtest.New(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedJobs(f, 5, 1, 250, base)
	// Job i is created at base+i minutes; jobs 1..99 are before the horizon.
	horizon := base.Add(100 * time.Minute)
	res, err := WalkNewJobs(context.Background(), walkClient(t, f), 5, nil, WalkLimits{Horizon: horizon, MaxPages: 50})
	require.NoError(t, err)
	require.Len(t, res.Jobs, 151)
	require.Equal(t, int64(100), res.Jobs[len(res.Jobs)-1].ID)
	require.False(t, res.HitPageCap)
	require.Equal(t, int64(250), *res.HighestID)

	// With a cursor the horizon is ignored.
	cursor := int64(10)
	res, err = WalkNewJobs(context.Background(), walkClient(t, f), 5, &cursor, WalkLimits{Horizon: horizon, MaxPages: 50})
	require.NoError(t, err)
	require.Len(t, res.Jobs, 240)
}

func TestWalkNewJobs_PageCap(t *testing.T) {
	f := gitlabtest.New(t)
	seedJobs(f, 5, 1, 1000, time.Now().Add(-24*time.Hour))
	res, err := WalkNewJobs(context.Background(), walkClient(t, f), 5, nil, WalkLimits{MaxPages: 2})
	require.NoError(t, err)
	require.Len(t, res.Jobs, 200)
	require.True(t, res.HitPageCap)
	require.Equal(t, 2, res.Pages)
	require.Equal(t, int64(1000), *res.HighestID)
	require.Equal(t, int64(801), ids(res.Jobs)[199])
}

func TestWalkNewJobs_EmptyRunner(t *testing.T) {
	f := gitlabtest.New(t)
	res, err := WalkNewJobs(context.Background(), walkClient(t, f), 5, nil, WalkLimits{MaxPages: 5})
	require.NoError(t, err)
	require.Empty(t, res.Jobs)
	require.Nil(t, res.HighestID)
	require.False(t, res.HitPageCap)
}

func TestWalkNewJobs_ContextCancelled(t *testing.T) {
	f := gitlabtest.New(t)
	seedJobs(f, 5, 1, 10, time.Now())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := WalkNewJobs(ctx, walkClient(t, f), 5, nil, WalkLimits{MaxPages: 5})
	require.Error(t, err)
}

// A quiet runner whose jobs all predate the horizon still yields a cursor.
func TestWalkNewJobs_AllBeyondHorizon_SetsHighestID(t *testing.T) {
	f := gitlabtest.New(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedJobs(f, 5, 1, 20, base)
	res, err := WalkNewJobs(context.Background(), walkClient(t, f), 5, nil, WalkLimits{Horizon: base.Add(time.Hour), MaxPages: 50})
	require.NoError(t, err)
	require.Empty(t, res.Jobs)
	require.NotNil(t, res.HighestID)
	require.Equal(t, int64(20), *res.HighestID)
}
