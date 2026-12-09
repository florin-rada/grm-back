// Package offer holds the offer models.
package offer

import (
	"time"

	"gorm.io/gorm"
)

// Offer is a row of the offers table. BasePrice is in cents.
type Offer struct {
	ID             uint64 `gorm:"primaryKey"`
	Name           string
	Description    string
	MaxRunners     int
	BasePrice      int
	Currency       string
	MaxSyncRate    uint `gorm:"default:60"` // zero on Create falls back to the schema default
	Published      bool
	IsDefaultOffer bool
	CreatedAt      time.Time      `gorm:"precision:3"`
	UpdatedAt      time.Time      `gorm:"precision:3"`
	DeletedAt      gorm.DeletedAt `gorm:"precision:3"`
}

func (Offer) TableName() string { return "offers" }

// UserOffer is a row of the user_offers table.
type UserOffer struct {
	UserID  uint64 `gorm:"primaryKey;autoIncrement:false"`
	OfferID uint64
}

func (UserOffer) TableName() string { return "user_offers" }
