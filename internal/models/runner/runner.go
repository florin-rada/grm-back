// Package runner holds the runner and runner tag models.
package runner

import "time"

// Runner is a row of the runners table.
type Runner struct {
	ID             uint64 `gorm:"primaryKey"`
	InstanceURL    string
	GitlabRunnerID int64
	Description    string
	Active         bool
	Paused         bool
	Online         bool
	Status         string
	RunnerType     string
	RunUntagged    bool
	GitlabIsShared bool
	Platform       string
	Locked         bool
	MaximumTimeout int64
	ContactedAt    *time.Time `gorm:"precision:3"`
	MaxConcurrent  int64
	SyncActive     bool // no gorm default tag on purpose: default:true would make false unsettable on Create; callers set it explicitly
	SyncUserID     *uint64
	RegisteredBy   uint64
	LastJobID      *int64
	LastSyncedAt   *time.Time `gorm:"precision:3"`
	CreatedAt      time.Time  `gorm:"precision:3"`
	UpdatedAt      time.Time  `gorm:"precision:3"`
	// Tags live in runner_tags and are loaded separately.
	Tags []string `gorm:"-"`
}

func (Runner) TableName() string { return "runners" }

// Tag is a row of the runner_tags table.
type Tag struct {
	RunnerID uint64 `gorm:"primaryKey;autoIncrement:false"`
	Tag      string `gorm:"primaryKey"`
}

func (Tag) TableName() string { return "runner_tags" }
