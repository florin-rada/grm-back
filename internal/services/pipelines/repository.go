// Package pipelines reads stored pipelines.
package pipelines

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/pipeline"
	"github.com/florin-rada/grm-back/internal/models/project"
)

// Repository reads the pipelines table.
type Repository struct{ db *gorm.DB }

// NewRepository returns a Repository on the public database.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

// ListForRunner returns one page of the pipelines that have at least one job
// on the runner, newest first, and the total number of matches. Empty status
// and ref, and nil from and to, do not filter; the window is [from, to) on
// the pipeline's created_at.
func (r *Repository) ListForRunner(ctx context.Context, runnerID uint64, status, ref string, from, to *time.Time, p httpapi.Page) ([]pipeline.Pipeline, int64, error) {
	tx := r.db.WithContext(ctx).Model(&pipeline.Pipeline{}).
		Where("EXISTS (SELECT 1 FROM jobs j WHERE j.pipeline_id = pipelines.id AND j.runner_id = ?)", runnerID)
	if status != "" {
		tx = tx.Where("pipelines.status = ?", status)
	}
	if ref != "" {
		tx = tx.Where("pipelines.ref = ?", ref)
	}
	if from != nil {
		tx = tx.Where("pipelines.created_at >= ?", from.UTC())
	}
	if to != nil {
		tx = tx.Where("pipelines.created_at < ?", to.UTC())
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count pipelines: %w", err)
	}
	out := []pipeline.Pipeline{}
	if total > 0 {
		err := tx.Order("pipelines.created_at DESC, pipelines.id DESC").
			Limit(p.PerPage).Offset(p.Offset()).Find(&out).Error
		if err != nil {
			return nil, 0, fmt.Errorf("list pipelines: %w", err)
		}
	}
	return out, total, nil
}

// Get returns a pipeline; ErrNotFound if it doesn't exist.
func (r *Repository) Get(ctx context.Context, id uint64) (pipeline.Pipeline, error) {
	var p pipeline.Pipeline
	if err := r.db.WithContext(ctx).First(&p, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return p, apperr.Wrap(apperr.ErrNotFound, "pipeline not found", nil)
		}
		return p, fmt.Errorf("get pipeline: %w", err)
	}
	return p, nil
}

// JobsOnRunners returns the jobs of the pipeline that ran on one of the given
// runners, oldest first. An empty runnerIDs gives no jobs.
func (r *Repository) JobsOnRunners(ctx context.Context, pipelineID uint64, runnerIDs []uint64) ([]job.Job, error) {
	out := []job.Job{}
	if len(runnerIDs) == 0 {
		return out, nil
	}
	err := r.db.WithContext(ctx).Where("pipeline_id = ? AND runner_id IN ?", pipelineID, runnerIDs).
		Order("created_at ASC, id ASC").Find(&out).Error
	if err != nil {
		return nil, fmt.Errorf("pipeline jobs: %w", err)
	}
	return out, nil
}

// Project returns a project; ErrNotFound if it doesn't exist.
func (r *Repository) Project(ctx context.Context, id uint64) (project.Project, error) {
	var p project.Project
	if err := r.db.WithContext(ctx).First(&p, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return p, apperr.Wrap(apperr.ErrNotFound, "project not found", nil)
		}
		return p, fmt.Errorf("get project: %w", err)
	}
	return p, nil
}
