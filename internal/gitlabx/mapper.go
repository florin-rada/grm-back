package gitlabx

import (
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v2"

	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/pipeline"
	"github.com/florin-rada/grm-back/internal/models/project"
	"github.com/florin-rada/grm-back/internal/models/runner"
)

// RunnerFromDetails maps GitLab runner details to a runner row for the
// instance. Only GitLab-owned attributes are set; local fields (sync user,
// registered_by, ...) are left zero. A nil ContactedAt stays nil and the tags
// are copied (never nil).
func RunnerFromDetails(instanceURL string, rd *gl.RunnerDetails) runner.Runner {
	var contacted *time.Time
	if rd.ContactedAt != nil {
		t := *rd.ContactedAt
		contacted = &t
	}
	tags := make([]string, len(rd.TagList))
	copy(tags, rd.TagList)
	return runner.Runner{
		InstanceURL:    instanceURL,
		GitlabRunnerID: rd.ID,
		Description:    rd.Description,
		Active:         rd.Active,
		Paused:         rd.Paused,
		Online:         rd.Online,
		Status:         rd.Status,
		RunnerType:     rd.RunnerType,
		RunUntagged:    rd.RunUntagged,
		GitlabIsShared: rd.IsShared,
		Platform:       rd.Platform,
		Locked:         rd.Locked,
		MaximumTimeout: rd.MaximumTimeout,
		ContactedAt:    contacted,
		Tags:           tags,
	}
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// JobFromGitlab maps a GitLab job to a job row. RunnerID, ProjectID and
// PipelineID are left unset (resolved in the repository). Times are UTC and a
// nil StartedAt/FinishedAt stays nil; a nil CreatedAt becomes the zero time.
func JobFromGitlab(j *gl.Job) job.Job {
	var created time.Time
	if j.CreatedAt != nil {
		created = j.CreatedAt.UTC()
	}
	return job.Job{
		GitlabJobID:    j.ID,
		Name:           j.Name,
		Stage:          j.Stage,
		Status:         j.Status,
		Branch:         j.Ref,
		WebURL:         j.WebURL,
		CreatedAt:      created,
		StartedAt:      utcPtr(j.StartedAt),
		FinishedAt:     utcPtr(j.FinishedAt),
		Duration:       j.Duration,
		QueuedDuration: j.QueuedDuration,
	}
}

// ProjectFromJob maps the project embedded in a job. It reports false when the
// job carries no project.
func ProjectFromJob(instanceURL string, j *gl.Job) (project.Project, bool) {
	if j.Project == nil {
		return project.Project{}, false
	}
	return project.Project{
		InstanceURL:       instanceURL,
		GitlabProjectID:   j.Project.ID,
		Name:              j.Project.Name,
		PathWithNamespace: j.Project.PathWithNamespace,
		WebURL:            j.Project.WebURL,
	}, true
}

// PipelineFromJob maps the pipeline reference embedded in a job. It reports
// false when the job has no pipeline (zero id). The reference carries no
// timestamps, so CreatedAt and UpdatedAt stay nil.
func PipelineFromJob(instanceURL string, j *gl.Job) (pipeline.Pipeline, bool) {
	if j.Pipeline.ID == 0 {
		return pipeline.Pipeline{}, false
	}
	return pipeline.Pipeline{
		InstanceURL:      instanceURL,
		GitlabPipelineID: j.Pipeline.ID,
		Ref:              j.Pipeline.Ref,
		Status:           j.Pipeline.Status,
	}, true
}

// PipelineFromGitlab maps a full GitLab pipeline. Times are UTC.
func PipelineFromGitlab(instanceURL string, p *gl.Pipeline) pipeline.Pipeline {
	return pipeline.Pipeline{
		InstanceURL:      instanceURL,
		GitlabPipelineID: p.ID,
		IID:              p.IID,
		Ref:              p.Ref,
		Status:           p.Status,
		WebURL:           p.WebURL,
		CreatedAt:        utcPtr(p.CreatedAt),
		UpdatedAt:        utcPtr(p.UpdatedAt),
	}
}
