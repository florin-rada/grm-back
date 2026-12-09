// Package project holds the project model.
package project

// Project is a row of the projects table.
type Project struct {
	ID                uint64 `gorm:"primaryKey" json:"id"`
	InstanceURL       string `json:"instance_url"`
	GitlabProjectID   int64  `json:"gitlab_project_id"`
	Name              string `json:"name"`
	PathWithNamespace string `json:"path_with_namespace"`
	WebURL            string `json:"web_url"`
}

func (Project) TableName() string { return "projects" }
