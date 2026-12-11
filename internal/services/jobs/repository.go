// Package jobs searches stored jobs.
package jobs

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/job"
)

// Repository reads the jobs table.
type Repository struct{ db *gorm.DB }

// NewRepository returns a Repository on the public database.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// likeContains builds a LIKE pattern matching v anywhere, with v taken
// literally.
func likeContains(v string) string { return "%" + likeEscaper.Replace(v) + "%" }

// Search returns one page of jobs of the given runners, newest first unless
// a.Order is "asc" (created_at, then id), and the total number of matches.
// An empty runnerIDs gives an empty page without touching the database.
func (r *Repository) Search(ctx context.Context, runnerIDs []uint64, a job.SearchArgs, p httpapi.Page) ([]job.Job, int64, error) {
	if len(runnerIDs) == 0 {
		return []job.Job{}, 0, nil
	}
	tx := r.db.WithContext(ctx).Model(&job.Job{}).Where("runner_id IN ?", runnerIDs)
	like := func(col, v string) {
		if v != "" {
			// ILIKE: the search is case-insensitive, and LIKE is case-sensitive.
			// '\' is one backslash in a
			// standard PostgreSQL string literal (standard_conforming_strings).
			tx = tx.Where(col+` ILIKE ? ESCAPE '\'`, likeContains(v))
		}
	}
	like("name", a.Name)
	like("stage", a.Stage)
	like("branch", a.Branch)
	in := func(col string, n int, v any) {
		if n > 0 {
			tx = tx.Where(col+" IN ?", v)
		}
	}
	in("status", len(a.Statuses), a.Statuses)
	in("name", len(a.Names), a.Names)
	in("branch", len(a.Branches), a.Branches)
	in("project_id", len(a.ProjectIDs), a.ProjectIDs)
	if a.PipelineID != 0 {
		tx = tx.Where("pipeline_id = ?", a.PipelineID)
	}
	if a.ProjectID != 0 {
		tx = tx.Where("project_id = ?", a.ProjectID)
	}
	rng := func(col string, from, to *time.Time) {
		if from != nil {
			tx = tx.Where(col+" >= ?", from.UTC())
		}
		if to != nil {
			tx = tx.Where(col+" < ?", to.UTC())
		}
	}
	rng("created_at", a.CreatedFrom, a.CreatedTo)
	rng("started_at", a.StartedFrom, a.StartedTo)
	rng("finished_at", a.FinishedFrom, a.FinishedTo)

	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count jobs: %w", err)
	}
	dir := "DESC"
	if a.Order == "asc" {
		dir = "ASC"
	}
	out := []job.Job{}
	if total > 0 {
		err := tx.Order("created_at " + dir + ", id " + dir).
			Limit(p.PerPage).Offset(p.Offset()).Find(&out).Error
		if err != nil {
			return nil, 0, fmt.Errorf("search jobs: %w", err)
		}
	}
	return out, total, nil
}

// Latest returns the newest jobs of a runner, at most limit.
func (r *Repository) Latest(ctx context.Context, runnerID uint64, limit int) ([]job.Job, error) {
	out := []job.Job{}
	err := r.db.WithContext(ctx).Where("runner_id = ?", runnerID).
		Order("created_at DESC, id DESC").Limit(limit).Find(&out).Error
	if err != nil {
		return nil, fmt.Errorf("latest jobs: %w", err)
	}
	return out, nil
}
