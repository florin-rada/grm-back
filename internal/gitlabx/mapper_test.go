package gitlabx

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	gl "gitlab.com/gitlab-org/api/client-go/v2"
)

func TestRunnerFromDetails_NilContactedAt(t *testing.T) {
	rd := &gl.RunnerDetails{ID: 7, Description: "d", TagList: []string{"a", "b"}, Paused: true}
	r := RunnerFromDetails("https://gl.example.com/api/v4", rd)
	require.Nil(t, r.ContactedAt)
	require.Equal(t, int64(7), r.GitlabRunnerID)
	require.Equal(t, "https://gl.example.com/api/v4", r.InstanceURL)
	require.True(t, r.Paused)
	require.Equal(t, []string{"a", "b"}, r.Tags)
	rd.TagList[0] = "x"
	require.Equal(t, "a", r.Tags[0], "tags are copied")
}

func TestRunnerFromDetails_ContactedAtAndEmptyTags(t *testing.T) {
	now := time.Now()
	r := RunnerFromDetails("u", &gl.RunnerDetails{ContactedAt: &now})
	require.NotNil(t, r.ContactedAt)
	require.True(t, now.Equal(*r.ContactedAt))
	require.NotNil(t, r.Tags)
	require.Empty(t, r.Tags)
}

func TestJobFromGitlab_NilPipelineAndProject(t *testing.T) {
	j := JobFromGitlab(&gl.Job{ID: 9, Name: "build", Ref: "main", WebURL: "u"})
	require.Equal(t, int64(9), j.GitlabJobID)
	require.Equal(t, "main", j.Branch)
	require.Equal(t, "u", j.WebURL)
	require.Nil(t, j.StartedAt)
	require.Nil(t, j.FinishedAt)
	require.Nil(t, j.ProjectID)
	require.Nil(t, j.PipelineID)

	_, ok := ProjectFromJob("i", &gl.Job{})
	require.False(t, ok)
	_, ok = PipelineFromJob("i", &gl.Job{})
	require.False(t, ok)
}

func TestJobFromGitlab_TimesUTC(t *testing.T) {
	zone := time.FixedZone("x", 2*3600)
	c := time.Date(2026, 1, 1, 12, 0, 0, 0, zone)
	s := c.Add(time.Minute)
	f := c.Add(time.Hour)
	j := JobFromGitlab(&gl.Job{CreatedAt: &c, StartedAt: &s, FinishedAt: &f, Duration: 3, QueuedDuration: 1})
	require.Equal(t, time.UTC, j.CreatedAt.Location())
	require.Equal(t, 10, j.CreatedAt.Hour())
	require.Equal(t, time.UTC, j.StartedAt.Location())
	require.Equal(t, time.UTC, j.FinishedAt.Location())
	require.True(t, c.Equal(j.CreatedAt))
	require.Equal(t, 3.0, j.Duration)
	require.Equal(t, 1.0, j.QueuedDuration)
}

func TestProjectAndPipelineFromJob(t *testing.T) {
	j := &gl.Job{
		Project:  &gl.Project{ID: 4, Name: "n", PathWithNamespace: "g/n", WebURL: "pu"},
		Pipeline: gl.JobPipeline{ID: 8, ProjectID: 4, Ref: "main", Status: "running"},
	}
	p, ok := ProjectFromJob("inst", j)
	require.True(t, ok)
	require.Equal(t, "inst", p.InstanceURL)
	require.Equal(t, int64(4), p.GitlabProjectID)
	require.Equal(t, "g/n", p.PathWithNamespace)
	pl, ok := PipelineFromJob("inst", j)
	require.True(t, ok)
	require.Equal(t, int64(8), pl.GitlabPipelineID)
	require.Equal(t, "main", pl.Ref)
	require.Equal(t, "running", pl.Status)
	require.Nil(t, pl.CreatedAt)
}

func TestPipelineFromGitlab(t *testing.T) {
	zone := time.FixedZone("x", 3600)
	c := time.Date(2026, 1, 1, 12, 0, 0, 0, zone)
	pl := PipelineFromGitlab("inst", &gl.Pipeline{ID: 8, IID: 2, Ref: "r", Status: "success", WebURL: "w", CreatedAt: &c})
	require.Equal(t, int64(8), pl.GitlabPipelineID)
	require.Equal(t, int64(2), pl.IID)
	require.Equal(t, time.UTC, pl.CreatedAt.Location())
	require.Nil(t, pl.UpdatedAt)
}
