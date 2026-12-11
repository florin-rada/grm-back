// Package projects reads stored projects.
package projects

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/project"
)

// Repository reads the projects table.
type Repository struct{ db *gorm.DB }

// NewRepository returns a Repository on the public database.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// likeContains builds a LIKE pattern matching v anywhere, with v taken
// literally.
func likeContains(v string) string { return "%" + likeEscaper.Replace(v) + "%" }

const visibleJob = "EXISTS (SELECT 1 FROM jobs j WHERE j.project_id = projects.id AND j.runner_id IN ?)"

// ListVisible returns one page of the projects with at least one job on one
// of the runners, ordered by name (case-insensitively) then id, and the total. q matches a
// substring of the name or path. An empty runnerIDs gives an empty page
// without touching the database.
func (r *Repository) ListVisible(ctx context.Context, runnerIDs []uint64, q string, p httpapi.Page) ([]project.Project, int64, error) {
	if len(runnerIDs) == 0 {
		return []project.Project{}, 0, nil
	}
	tx := r.db.WithContext(ctx).Model(&project.Project{}).Where(visibleJob, runnerIDs)
	if q != "" {
		pat := likeContains(q)
		// ILIKE: the search is case-insensitive, and LIKE is case-sensitive.
		// '\' is one backslash in a standard
		// PostgreSQL string literal (standard_conforming_strings).
		tx = tx.Where(`(projects.name ILIKE ? ESCAPE '\' OR projects.path_with_namespace ILIKE ? ESCAPE '\')`, pat, pat)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count projects: %w", err)
	}
	out := []project.Project{}
	if total > 0 {
		err := tx.Order("lower(projects.name) ASC, projects.name ASC, projects.id ASC").
			Limit(p.PerPage).Offset(p.Offset()).Find(&out).Error
		if err != nil {
			return nil, 0, fmt.Errorf("list projects: %w", err)
		}
	}
	return out, total, nil
}

// GetVisible returns a project with a job on one of the runners; otherwise
// ErrNotFound, as for a missing project.
func (r *Repository) GetVisible(ctx context.Context, runnerIDs []uint64, id uint64) (project.Project, error) {
	var p project.Project
	if len(runnerIDs) == 0 {
		return p, apperr.Wrap(apperr.ErrNotFound, "project not found", nil)
	}
	err := r.db.WithContext(ctx).Where(visibleJob, runnerIDs).First(&p, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return p, apperr.Wrap(apperr.ErrNotFound, "project not found", nil)
	}
	if err != nil {
		return p, fmt.Errorf("get project: %w", err)
	}
	return p, nil
}
