// Package runner holds the runner and runner tag models.
package runner

import "time"

// Runner is a row of the runners table.
type Runner struct {
	ID             uint64     `gorm:"primaryKey" json:"id"`
	InstanceURL    string     `json:"instance_url"`
	GitlabRunnerID int64      `json:"gitlab_runner_id"`
	Description    string     `json:"description"`
	Active         bool       `json:"active"`
	Paused         bool       `json:"paused"`
	Online         bool       `json:"online"`
	Status         string     `json:"status"`
	RunnerType     string     `json:"runner_type"`
	RunUntagged    bool       `json:"run_untagged"`
	GitlabIsShared bool       `json:"gitlab_is_shared"`
	Platform       string     `json:"platform"`
	Locked         bool       `json:"locked"`
	MaximumTimeout int64      `json:"maximum_timeout"`
	ContactedAt    *time.Time `gorm:"precision:3" json:"contacted_at"`
	MaxConcurrent  int64      `json:"max_concurrent"`
	SyncActive     bool       `json:"sync_active"` // no gorm default tag on purpose: default:true would make false unsettable on Create; callers set it explicitly
	SyncUserID     *uint64    `json:"sync_user_id"`
	RegisteredBy   uint64     `json:"registered_by"`
	LastJobID      *int64     `json:"last_job_id"`
	LastSyncedAt   *time.Time `gorm:"precision:3" json:"last_synced_at"`
	CreatedAt      time.Time  `gorm:"precision:3" json:"created_at"`
	UpdatedAt      time.Time  `gorm:"precision:3" json:"updated_at"`
	// Tags live in runner_tags and are loaded separately.
	Tags []string `gorm:"-" json:"tags"`
}

func (Runner) TableName() string { return "runners" }

// Tag is a row of the runner_tags table.
type Tag struct {
	RunnerID uint64 `gorm:"primaryKey;autoIncrement:false"`
	Tag      string `gorm:"primaryKey"`
}

func (Tag) TableName() string { return "runner_tags" }
