// Package insights stores and serves runner insights.
package insights

import (
	"context"
	"errors"
	"time"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/insight"
)

// Status filter values for List.
const (
	StatusOpen     = "open"
	StatusResolved = "resolved"
	StatusAll      = "all"
)

// Repository persists insights.
type Repository struct{ db *gorm.DB }

// NewRepository returns a Repository on the public database.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

// RunnerType identifies a (runner, insight type) pair.
type RunnerType struct {
	RunnerID uint64
	Type     insight.Type
}

// ListFilter narrows List. Empty slices mean no filter; an empty Status is open.
type ListFilter struct {
	Types      []insight.Type
	Severities []insight.Severity
	Status     string
}

func isDuplicate(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}

// Open returns every open insight, system-wide.
func (r *Repository) Open(ctx context.Context) ([]insight.Insight, error) {
	var out []insight.Insight
	err := r.db.WithContext(ctx).Where("resolved_at IS NULL").Order("id").Find(&out).Error
	return out, err
}

// LastManualResolve returns, per (runner, type), the latest manual resolution time.
func (r *Repository) LastManualResolve(ctx context.Context) (map[RunnerType]time.Time, error) {
	type row struct {
		RunnerID uint64
		Type     insight.Type
		At       time.Time
	}
	var rows []row
	err := r.db.WithContext(ctx).Model(&insight.Insight{}).
		Select("runner_id, type, MAX(resolved_at) AS at").
		Where("resolution = ?", insight.ResolutionManual).
		Group("runner_id, type").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[RunnerType]time.Time, len(rows))
	for _, x := range rows {
		out[RunnerType{RunnerID: x.RunnerID, Type: x.Type}] = x.At
	}
	return out, nil
}

// OpenFor returns the open insight of (runnerID, typ), or nil if there is none.
func (r *Repository) OpenFor(ctx context.Context, runnerID uint64, typ insight.Type) (*insight.Insight, error) {
	var in insight.Insight
	err := r.db.WithContext(ctx).Where("runner_id = ? AND type = ? AND resolved_at IS NULL", runnerID, typ).Take(&in).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &in, nil
}

// Insert stores a new open insight and returns its id. A second open insight
// for the same (runner, type) returns apperr.ErrConflict.
func (r *Repository) Insert(ctx context.Context, in insight.Insight) (uint64, error) {
	if err := r.db.WithContext(ctx).Create(&in).Error; err != nil {
		if isDuplicate(err) {
			return 0, apperr.Wrap(apperr.ErrConflict, "an open insight of this type already exists for the runner", err)
		}
		return 0, err
	}
	return in.ID, nil
}

// Touch refreshes an open insight; resolved rows are left untouched.
func (r *Repository) Touch(ctx context.Context, id uint64, lastSeen time.Time, details map[string]any, sev insight.Severity, desc string) error {
	return r.db.WithContext(ctx).Model(&insight.Insight{}).
		Where("id = ? AND resolved_at IS NULL", id).
		Updates(map[string]any{
			"last_seen_at": lastSeen,
			"details":      insight.JSONMap(details),
			"severity":     string(sev),
			"description":  desc,
		}).Error
}

// Resolve closes an open insight. It returns false if it was already resolved
// (or does not exist).
func (r *Repository) Resolve(ctx context.Context, id uint64, at time.Time, by *uint64, resolution string) (bool, error) {
	res := r.db.WithContext(ctx).Exec(
		"UPDATE insights SET resolved_at = ?, resolved_by = ?, resolution = ? WHERE id = ? AND resolved_at IS NULL",
		at, by, resolution, id)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// List returns the insights of runnerIDs matching f, newest first, and the total count.
func (r *Repository) List(ctx context.Context, runnerIDs []uint64, f ListFilter, p httpapi.Page) ([]insight.Insight, int64, error) {
	if len(runnerIDs) == 0 {
		return []insight.Insight{}, 0, nil
	}
	q := r.db.WithContext(ctx).Model(&insight.Insight{}).Where("runner_id IN ?", runnerIDs)
	switch f.Status {
	case "", StatusOpen:
		q = q.Where("resolved_at IS NULL")
	case StatusResolved:
		q = q.Where("resolved_at IS NOT NULL")
	case StatusAll:
	default:
		return nil, 0, apperr.Validation("status must be open, resolved or all")
	}
	if len(f.Types) > 0 {
		q = q.Where("type IN ?", f.Types)
	}
	if len(f.Severities) > 0 {
		q = q.Where("severity IN ?", f.Severities)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	out := []insight.Insight{}
	err := q.Order("detected_at DESC, id DESC").Limit(p.PerPage).Offset(p.Offset()).Find(&out).Error
	return out, total, err
}

// Get returns the insight with the given id, or ErrNotFound.
func (r *Repository) Get(ctx context.Context, id uint64) (insight.Insight, error) {
	var in insight.Insight
	err := r.db.WithContext(ctx).Take(&in, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return insight.Insight{}, apperr.Wrap(apperr.ErrNotFound, "insight not found", nil)
	}
	return in, err
}

// OpenCountsBySeverity counts the open insights of the given runners per
// severity. All three severities are always present, zero-filled. Empty
// runnerIDs give zeros without a query.
func (r *Repository) OpenCountsBySeverity(ctx context.Context, runnerIDs []uint64) (map[string]int64, error) {
	out := map[string]int64{
		string(insight.SeverityInfo):     0,
		string(insight.SeverityWarning):  0,
		string(insight.SeverityCritical): 0,
	}
	if len(runnerIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		Severity string
		N        int64
	}
	err := r.db.WithContext(ctx).Model(&insight.Insight{}).
		Select("severity, COUNT(*) AS n").
		Where("runner_id IN ? AND resolved_at IS NULL", runnerIDs).
		Group("severity").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if _, ok := out[row.Severity]; ok {
			out[row.Severity] = row.N
		}
	}
	return out, nil
}
