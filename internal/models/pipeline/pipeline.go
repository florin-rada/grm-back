// Package pipeline holds the pipeline model.
package pipeline

import "time"

// Pipeline is a row of the pipelines table. CreatedAt and UpdatedAt are
// GitLab's values, so GORM's automatic times are disabled.
type Pipeline struct {
	ID               uint64 `gorm:"primaryKey"`
	InstanceURL      string
	GitlabPipelineID int64
	ProjectID        *uint64
	IID              int64 `gorm:"column:iid"`
	Ref              string
	Status           string
	WebURL           string
	CreatedAt        *time.Time `gorm:"autoCreateTime:false;precision:3"`
	UpdatedAt        *time.Time `gorm:"autoUpdateTime:false;precision:3"`
}

func (Pipeline) TableName() string { return "pipelines" }
