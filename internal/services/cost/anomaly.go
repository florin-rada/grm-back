package cost

import (
	"time"

	"github.com/shopspring/decimal"
)

// DailyCost is the cost of one UTC day in one currency.
type DailyCost struct {
	Day    time.Time
	Amount decimal.Decimal
}

// Anomaly is a day whose cost is anomalously above its baseline.
type Anomaly struct {
	Day          time.Time `json:"day"`
	Currency     string    `json:"currency"`
	Cost         Money     `json:"cost"`
	BaselineMean Money     `json:"baseline_mean"`
	PctAbove     float64   `json:"pct_above"`
}

// DetectAnomalies flags the days of series on or after from whose cost exceeds
// the mean of the baselineDays days right before them (a rolling window) by
// more than thresholdPct percent. A day whose mean is not above minBaseline is never
// flagged, which also rules out dividing by zero. series must be dense (one
// entry per day, zeros included) and start at from - baselineDays. Everything
// is decimal; only the displayed PctAbove is a float64, rounded to 2 decimals.
func DetectAnomalies(series []DailyCost, currency string, from time.Time, baselineDays int, thresholdPct float64, minBaseline decimal.Decimal) []Anomaly {
	out := []Anomaly{}
	if baselineDays <= 0 {
		return out
	}
	n := decimal.NewFromInt(int64(baselineDays))
	threshold := decimal.NewFromFloat(thresholdPct)
	hundred := decimal.NewFromInt(100)
	for i := baselineDays; i < len(series); i++ {
		d := series[i]
		if d.Day.Before(from) {
			continue
		}
		sum := decimal.Zero
		for _, p := range series[i-baselineDays : i] {
			sum = sum.Add(p.Amount)
		}
		mean := sum.Div(n)
		if mean.IsZero() || !mean.GreaterThan(minBaseline) { // ADR-0010: mean > min
			continue
		}
		pct := d.Amount.Sub(mean).Div(mean).Mul(hundred)
		if !pct.GreaterThan(threshold) {
			continue
		}
		out = append(out, Anomaly{
			Day:          d.Day,
			Currency:     currency,
			Cost:         Money{Currency: currency, Amount: d.Amount},
			BaselineMean: Money{Currency: currency, Amount: mean},
			PctAbove:     pct.Round(2).InexactFloat64(),
		})
	}
	return out
}
