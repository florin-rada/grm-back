// Package tracking stores landing page tracking events.
package tracking

import (
	"context"

	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/models/tracking"
)

type Repository struct{ db *gorm.DB }

func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

// AddEvent records one event for the visitor identified by uuid.
func (r *Repository) AddEvent(ctx context.Context, uuid string, action tracking.EventType, target, referrer string) error {
	return r.db.WithContext(ctx).Create(&tracking.Event{
		UUID: uuid, Action: action, Target: target, Referrer: referrer,
	}).Error
}
