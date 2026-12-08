// Package pipeline holds the pipeline model.
package pipeline

import "time"

// Pipeline is a row of the pipelines table. CreatedAt and UpdatedAt are
// GitLab's values, so GORM's automatic times are disabled.
type Pipeline struct {
	ID               uint64     `gorm:"primaryKey" json:"id"`
	InstanceURL      string     `json:"instance_url"`
	GitlabPipelineID int64      `json:"gitlab_pipeline_id"`
	ProjectID        *uint64    `json:"project_id"`
	IID              int64      `gorm:"column:iid" json:"iid"`
	Ref              string     `json:"ref"`
	Status           string     `json:"status"`
	WebURL           string     `json:"web_url"`
	CreatedAt        *time.Time `gorm:"autoCreateTime:false;precision:3" json:"created_at"`
	UpdatedAt        *time.Time `gorm:"autoUpdateTime:false;precision:3" json:"updated_at"`
}

func (Pipeline) TableName() string { return "pipelines" }
