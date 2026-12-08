// Package job holds the job model.
package job

import "time"

// OpenStatuses are the GitLab job statuses of jobs that have not finished.
var OpenStatuses = []string{"created", "pending", "running", "waiting_for_resource", "preparing", "scheduled"}

// FinishedStatuses are the statuses counted as finished runs.
var FinishedStatuses = []string{"success", "failed"}

// Job is a row of the jobs table. CreatedAt, StartedAt and FinishedAt are
// GitLab's values, not row times.
type Job struct {
	ID             uint64     `gorm:"primaryKey" json:"id"`
	RunnerID       uint64     `json:"runner_id"`
	GitlabJobID    int64      `json:"gitlab_job_id"`
	ProjectID      *uint64    `json:"project_id"`
	PipelineID     *uint64    `json:"pipeline_id"`
	Name           string     `json:"name"`
	Stage          string     `json:"stage"`
	Status         string     `json:"status"`
	Branch         string     `json:"branch"`
	WebURL         string     `json:"web_url"`
	CreatedAt      time.Time  `gorm:"autoCreateTime:false;precision:3" json:"created_at"`
	StartedAt      *time.Time `gorm:"precision:3" json:"started_at"`
	FinishedAt     *time.Time `gorm:"precision:3" json:"finished_at"`
	Duration       float64    `json:"duration"`
	QueuedDuration float64    `json:"queued_duration"`
	SyncedAt       time.Time  `gorm:"autoUpdateTime:false;->;precision:3" json:"synced_at"`
}

func (Job) TableName() string { return "jobs" }

// SearchArgs are the filters of a job search. From bounds are inclusive and
// To bounds exclusive.
type SearchArgs struct {
	Name, Stage, Branch string
	Statuses            []string
	// Names, Branches and ProjectIDs match exactly (any of); used by the
	// statistics filter.
	Names        []string
	Branches     []string
	ProjectIDs   []uint64
	PipelineID   uint64
	ProjectID    uint64
	CreatedFrom  *time.Time
	CreatedTo    *time.Time
	StartedFrom  *time.Time
	StartedTo    *time.Time
	FinishedFrom *time.Time
	FinishedTo   *time.Time
	// Order is "asc" or "desc" (default) by created_at.
	Order string
}
