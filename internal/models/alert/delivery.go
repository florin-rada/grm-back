package alert

import "time"

// Delivery records that an insight was emailed for a rule, so it is not sent
// again.
type Delivery struct {
	AlertRuleID uint64    `gorm:"primaryKey"`
	InsightID   uint64    `gorm:"primaryKey"`
	SentAt      time.Time `gorm:"precision:3"`
}

// TableName implements gorm's Tabler.
func (Delivery) TableName() string { return "alert_deliveries" }
