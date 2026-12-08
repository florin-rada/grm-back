// Package project holds the project model.
package project

// Project is a row of the projects table.
type Project struct {
	ID                uint64 `gorm:"primaryKey"`
	InstanceURL       string
	GitlabProjectID   int64
	Name              string
	PathWithNamespace string
	WebURL            string
}

func (Project) TableName() string { return "projects" }
