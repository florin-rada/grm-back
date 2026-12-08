//go:build integration

package syncer_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/pipeline"
	"github.com/florin-rada/grm-back/internal/models/project"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/services/syncer"
	"github.com/florin-rada/grm-back/internal/testutil"
	"gorm.io/gorm"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func ms() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

func count(t *testing.T, db *gorm.DB, model any) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Model(model).Count(&n).Error)
	return n
}

func newBatch(rn runner.Runner, status string) syncer.Batch {
	now := ms()
	rn.Tags = []string{"docker"}
	return syncer.Batch{
		Runner:   rn,
		Projects: []project.Project{{GitlabProjectID: 10, Name: "p", PathWithNamespace: "g/p", WebURL: "u"}},
		Pipelines: []syncer.PipelineWithProject{{
			Pipeline:        pipeline.Pipeline{GitlabPipelineID: 20, IID: 1, Ref: "main", Status: "running", CreatedAt: &now, UpdatedAt: &now},
			GitlabProjectID: 10,
		}},
		Jobs: []syncer.JobWithRefs{{
			Job:             job.Job{GitlabJobID: 30, Name: "build", Stage: "test", Status: status, CreatedAt: now},
			GitlabProjectID: 10, GitlabPipelineID: 20,
		}},
	}
}

func TestSaveBatch_InsertsAndLinks(t *testing.T) {
	db := testutil.NewDB(t).Public
	repo := syncer.NewRepository(db)
	rn := testutil.Runner(t, db, testutil.User(t, db))
	last := int64(30)
	b := newBatch(rn, "running")
	b.Runner.LastJobID = &last
	require.NoError(t, repo.SaveBatch(context.Background(), b))

	var p project.Project
	require.NoError(t, db.Where("gitlab_project_id = 10").Take(&p).Error)
	var pl pipeline.Pipeline
	require.NoError(t, db.Where("gitlab_pipeline_id = 20").Take(&pl).Error)
	require.NotNil(t, pl.ProjectID)
	require.Equal(t, p.ID, *pl.ProjectID)
	var j job.Job
	require.NoError(t, db.Where("gitlab_job_id = 30").Take(&j).Error)
	require.Equal(t, rn.ID, j.RunnerID)
	require.NotNil(t, j.ProjectID)
	require.Equal(t, p.ID, *j.ProjectID)
	require.NotNil(t, j.PipelineID)
	require.Equal(t, pl.ID, *j.PipelineID)

	var got runner.Runner
	require.NoError(t, db.First(&got, rn.ID).Error)
	require.NotNil(t, got.LastJobID)
	require.Equal(t, int64(30), *got.LastJobID)
	require.NotNil(t, got.LastSyncedAt)
	require.True(t, got.SyncActive)
	require.Equal(t, rn.RegisteredBy, got.RegisteredBy)
}

func TestSaveBatch_Idempotent(t *testing.T) {
	db := testutil.NewDB(t).Public
	repo := syncer.NewRepository(db)
	rn := testutil.Runner(t, db, testutil.User(t, db))
	ctx := context.Background()
	last := int64(30)
	b := newBatch(rn, "running")
	b.Runner.LastJobID = &last
	require.NoError(t, repo.SaveBatch(ctx, b))
	b2 := newBatch(rn, "success") // LastJobID nil: the cursor is kept
	require.NoError(t, repo.SaveBatch(ctx, b2))

	require.EqualValues(t, 1, count(t, db, &project.Project{}))
	require.EqualValues(t, 1, count(t, db, &pipeline.Pipeline{}))
	require.EqualValues(t, 1, count(t, db, &job.Job{}))
	var j job.Job
	require.NoError(t, db.Where("gitlab_job_id = 30").Take(&j).Error)
	require.Equal(t, "success", j.Status)
	require.NotNil(t, j.ProjectID)
	var got runner.Runner
	require.NoError(t, db.First(&got, rn.ID).Error)
	require.NotNil(t, got.LastJobID)
	require.Equal(t, int64(30), *got.LastJobID)
}

func TestSaveBatch_ReplacesTags(t *testing.T) {
	db := testutil.NewDB(t).Public
	repo := syncer.NewRepository(db)
	rn := testutil.Runner(t, db, testutil.User(t, db), func(r *runner.Runner) { r.Tags = []string{"old", "keep"} })
	b := syncer.Batch{Runner: rn}
	b.Runner.Tags = []string{"keep", "new", "new"}
	require.NoError(t, repo.SaveBatch(context.Background(), b))

	var tags []string
	require.NoError(t, db.Model(&runner.Tag{}).Where("runner_id = ?", rn.ID).Order("tag").Pluck("tag", &tags).Error)
	require.Equal(t, []string{"keep", "new"}, tags)
}

func TestOpenJobs_OnlyOpenStatuses_Limit(t *testing.T) {
	db := testutil.NewDB(t).Public
	repo := syncer.NewRepository(db)
	u := testutil.User(t, db)
	rn := testutil.Runner(t, db, u)
	other := testutil.Runner(t, db, u)
	p := testutil.Project(t, db)
	mk := func(r runner.Runner, status string, age time.Duration) job.Job {
		return testutil.Job(t, db, r, func(j *job.Job) {
			j.Status, j.ProjectID, j.CreatedAt = status, &p.ID, ms().Add(-age)
		})
	}
	oldest := mk(rn, "running", 3*time.Hour)
	mid := mk(rn, "pending", 2*time.Hour)
	mk(rn, "success", 4*time.Hour)
	mk(rn, "failed", 4*time.Hour)
	mk(other, "running", 5*time.Hour)
	mk(rn, "created", time.Hour)

	got, err := repo.OpenJobs(context.Background(), rn.ID, 10)
	require.NoError(t, err)
	require.Len(t, got, 3)
	require.Equal(t, oldest.ID, got[0].JobID)
	require.Equal(t, oldest.GitlabJobID, got[0].GitlabJobID)
	require.Equal(t, p.GitlabProjectID, got[0].GitlabProjectID)

	got, err = repo.OpenJobs(context.Background(), rn.ID, 2)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, mid.ID, got[1].JobID)
}

func TestRunnersToSync_SkipsInactive(t *testing.T) {
	db := testutil.NewDB(t).Public
	repo := syncer.NewRepository(db)
	u := testutil.User(t, db)
	a := testutil.Runner(t, db, u)
	testutil.Runner(t, db, u, func(r *runner.Runner) { r.SyncActive = false })
	c := testutil.Runner(t, db, u)

	got, err := repo.RunnersToSync(context.Background())
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, a.ID, got[0].ID)
	require.Equal(t, c.ID, got[1].ID)
}

func TestUnknownPipelineIDs(t *testing.T) {
	db := testutil.NewDB(t).Public
	repo := syncer.NewRepository(db)
	known := testutil.Pipeline(t, db)
	got, err := repo.UnknownPipelineIDs(context.Background(), known.InstanceURL,
		[]int64{known.GitlabPipelineID, 9001, 9001, 9000})
	require.NoError(t, err)
	require.Equal(t, []int64{9000, 9001}, got)
}
