// Package alerts manages alert rules and their delivery.
package alerts

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/alert"
)

// RulesRepository persists alert rules.
type RulesRepository struct{ db *gorm.DB }

// NewRulesRepository returns a RulesRepository on the public database.
func NewRulesRepository(db *gorm.DB) *RulesRepository { return &RulesRepository{db: db} }

// Create inserts r and fills its generated fields.
func (r *RulesRepository) Create(ctx context.Context, rule *alert.Rule) error {
	if err := r.db.WithContext(ctx).Create(rule).Error; err != nil {
		return err
	}
	return r.db.WithContext(ctx).First(rule, rule.ID).Error
}

// GetOwn returns the user's rule, or ErrNotFound when it is missing or
// belongs to someone else.
func (r *RulesRepository) GetOwn(ctx context.Context, userID, id uint64) (alert.Rule, error) {
	var rule alert.Rule
	err := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", id, userID).First(&rule).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return rule, apperr.Wrap(apperr.ErrNotFound, "alert rule not found", nil)
	}
	return rule, err
}

// ListOwn returns the user's rules ordered by id.
func (r *RulesRepository) ListOwn(ctx context.Context, userID uint64, p httpapi.Page) ([]alert.Rule, int64, error) {
	q := r.db.WithContext(ctx).Model(&alert.Rule{}).Where("user_id = ?", userID)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []alert.Rule
	err := q.Order("id").Limit(p.PerPage).Offset(p.Offset()).Find(&out).Error
	return out, total, err
}

// Update writes the mutable fields of rule (team, threshold, enabled).
func (r *RulesRepository) Update(ctx context.Context, rule *alert.Rule) error {
	return r.db.WithContext(ctx).Model(&alert.Rule{}).Where("id = ?", rule.ID).
		Updates(map[string]any{"team_id": rule.TeamID, "threshold": rule.Threshold, "enabled": rule.Enabled}).Error
}

// Delete removes the user's rule by id.
func (r *RulesRepository) Delete(ctx context.Context, userID, id uint64) error {
	return r.db.WithContext(ctx).Where("id = ? AND user_id = ?", id, userID).Delete(&alert.Rule{}).Error
}
