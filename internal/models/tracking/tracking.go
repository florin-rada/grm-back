// Package tracking holds the landing page tracking models.
package tracking

import "time"

type EventType string

const (
	Visit        EventType = "visit"
	CallToAction EventType = "call_to_action"
	Leave        EventType = "leave"
	Register     EventType = "register"
)

// Event is a row of the tracking_events table.
type Event struct {
	ID        uint64 `gorm:"primaryKey"`
	UUID      string `gorm:"column:uuid"`
	Action    EventType
	Target    string
	Referrer  string
	Timestamp time.Time `gorm:"precision:3;autoCreateTime"` // filled with now on insert when zero
}

func (Event) TableName() string { return "tracking_events" }

// Visitor is a row of the tracking_visitors table.
type Visitor struct {
	UUID    string `gorm:"column:uuid;primaryKey"`
	IP      string `gorm:"column:ip"`
	Country string
}

func (Visitor) TableName() string { return "tracking_visitors" }
