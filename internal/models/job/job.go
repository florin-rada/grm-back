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
	ID             uint64 `gorm:"primaryKey"`
	RunnerID       uint64
	GitlabJobID    int64
	ProjectID      *uint64
	PipelineID     *uint64
	Name           string
	Stage          string
	Status         string
	Branch         string
	WebURL         string
	CreatedAt      time.Time  `gorm:"autoCreateTime:false;precision:3"`
	StartedAt      *time.Time `gorm:"precision:3"`
	FinishedAt     *time.Time `gorm:"precision:3"`
	Duration       float64
	QueuedDuration float64
	SyncedAt       time.Time `gorm:"autoUpdateTime:false;->;precision:3"`
}

func (Job) TableName() string { return "jobs" }

// SearchArgs are the filters of a job search.
type SearchArgs struct {
	Name, Stage, Branch string
	Statuses            []string
	PipelineID          uint64
	ProjectID           uint64
	CreatedFrom         *time.Time
	CreatedTo           *time.Time
	StartedFrom         *time.Time
	StartedTo           *time.Time
	FinishedFrom        *time.Time
	FinishedTo          *time.Time
	// Order is "asc" or "desc" (default) by created_at.
	Order string
}
