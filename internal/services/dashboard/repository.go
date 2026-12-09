// Package dashboard composes the overview and utilization read models from
// the reports engine and the cost calculator.
package dashboard

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/models/job"
)

// RecentFailuresLimit is how many failed jobs the overview lists.
const RecentFailuresLimit = 10

// Repository runs the dashboard's job queries. Every method returns zero
// values without touching the database when runnerIDs is empty.
type Repository struct{ db *gorm.DB }

// NewRepository returns a Repository on the public database.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

// CountByStatus counts the jobs of the runners with the given status; a
// non-zero since limits it to created_at >= since.
func (r *Repository) CountByStatus(ctx context.Context, runnerIDs []uint64, status string, since time.Time) (int64, error) {
	if len(runnerIDs) == 0 {
		return 0, nil
	}
	tx := r.db.WithContext(ctx).Model(&job.Job{}).
		Where("runner_id IN ? AND status = ?", runnerIDs, status)
	if !since.IsZero() {
		tx = tx.Where("created_at >= ?", since.UTC())
	}
	var n int64
	if err := tx.Count(&n).Error; err != nil {
		return 0, fmt.Errorf("count %s jobs: %w", status, err)
	}
	return n, nil
}

// RecentFailures returns the latest failed jobs by created_at, id descending.
func (r *Repository) RecentFailures(ctx context.Context, runnerIDs []uint64, limit int) ([]job.Job, error) {
	out := []job.Job{}
	if len(runnerIDs) == 0 {
		return out, nil
	}
	err := r.db.WithContext(ctx).Where("runner_id IN ? AND status = ?", runnerIDs, "failed").
		Order("created_at DESC, id DESC").Limit(limit).Find(&out).Error
	if err != nil {
		return nil, fmt.Errorf("recent failures: %w", err)
	}
	return out, nil
}
