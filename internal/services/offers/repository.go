// Package offers reads the offers assigned to users.
package offers

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/models/offer"
)

type Repository struct{ db *gorm.DB }

func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

// ForUser returns the user's offer, or the default offer when none is assigned.
func (r *Repository) ForUser(ctx context.Context, userID uint64) (offer.Offer, error) {
	var o offer.Offer
	err := r.db.WithContext(ctx).
		Joins("JOIN user_offers uo ON uo.offer_id = offers.id AND uo.user_id = ?", userID).
		First(&o).Error
	if err == nil {
		return o, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return offer.Offer{}, err
	}
	err = r.db.WithContext(ctx).Where("is_default_offer = ?", true).First(&o).Error
	return o, err
}
