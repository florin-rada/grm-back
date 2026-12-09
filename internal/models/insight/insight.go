// Package insight holds the insight model: a detected runner health or
// optimisation finding (see docs/adr/0011-insights-and-alerts.md).
package insight

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
)

// Type is the kind of finding.
type Type string

const (
	TypeIdle            Type = "idle"
	TypeZombie          Type = "zombie"
	TypeUnderutilized   Type = "underutilized"
	TypeHighFailureRate Type = "high_failure_rate"
	TypeCostSpike       Type = "cost_spike"
	TypeSyncFailure     Type = "sync_failure"
)

// Severity ranks a finding.
type Severity string

const (
	SeverityInfo     Severity = "info"
	SeverityWarning  Severity = "warning"
	SeverityCritical Severity = "critical"
)

// Resolution values.
const (
	ResolutionAuto   = "auto"
	ResolutionManual = "manual"
)

// JSONMap is a JSON object stored in a JSON column. A nil map is stored as {}.
type JSONMap map[string]any

// Scan implements sql.Scanner.
func (m *JSONMap) Scan(src any) error {
	var b []byte
	switch v := src.(type) {
	case nil:
		*m = nil
		return nil
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		return fmt.Errorf("insight: cannot scan %T into JSONMap", src)
	}
	if len(b) == 0 {
		*m = nil
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return fmt.Errorf("insight: decode details: %w", err)
	}
	*m = out
	return nil
}

// Value implements driver.Valuer.
func (m JSONMap) Value() (driver.Value, error) {
	if m == nil {
		return "{}", nil
	}
	b, err := json.Marshal(map[string]any(m))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Insight is a row of the insights table. The generated open_key column is
// deliberately not mapped, so GORM never writes it.
type Insight struct {
	ID          uint64     `gorm:"primaryKey" json:"id"`
	RunnerID    uint64     `json:"runner_id"`
	Type        Type       `json:"type"`
	Severity    Severity   `json:"severity"`
	Description string     `json:"description"`
	Details     JSONMap    `gorm:"type:json" json:"details"`
	DetectedAt  time.Time  `json:"detected_at"`
	LastSeenAt  time.Time  `json:"last_seen_at"`
	ResolvedAt  *time.Time `json:"resolved_at"`
	ResolvedBy  *uint64    `json:"resolved_by"`
	Resolution  *string    `json:"resolution"`
}

// TableName implements gorm's Tabler.
func (Insight) TableName() string { return "insights" }
