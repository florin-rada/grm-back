package insights

import (
	"fmt"
	"math"
	"time"

	"github.com/shopspring/decimal"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/models/insight"
	"github.com/florin-rada/grm-back/internal/models/runner"
)

// RunnerFacts are the inputs the detectors need for one runner.
type RunnerFacts struct {
	Runner          runner.Runner
	LastJobAt       *time.Time
	JobsInWindow    int64
	SuccessInWindow int64
	FailedInWindow  int64
	CostCurrent     decimal.Decimal // last Window
	CostPrevious    decimal.Decimal // the Window before
	Priced          bool
	Currency        string
}

// Finding is one detected condition. Details always carries "value" (a
// float64 rounded to one decimal) for the threshold-based types.
type Finding struct {
	Type        insight.Type
	Severity    insight.Severity
	Description string
	Details     map[string]any
}

// Detect applies the detectors of ADR-0011 to one runner and returns the
// findings in a stable order: zombie, idle, underutilized, high_failure_rate,
// cost_spike. It is pure; now is injected.
func Detect(f RunnerFacts, th config.Insights, now time.Time) []Finding {
	var out []Finding

	zombie := false
	if !f.Runner.Online {
		ref := f.Runner.CreatedAt
		if f.Runner.ContactedAt != nil {
			ref = *f.Runner.ContactedAt
		}
		if now.Sub(ref) > th.ZombieAfter {
			zombie = true
			h := hours(now.Sub(ref))
			out = append(out, Finding{
				Type: insight.TypeZombie, Severity: insight.SeverityCritical,
				Description: fmt.Sprintf("Offline, no contact for %dh", int64(h)),
				Details:     map[string]any{"value": h},
			})
		}
	}

	idle := false
	if f.Runner.Online && !zombie {
		switch {
		case f.LastJobAt == nil && now.Sub(f.Runner.CreatedAt) > th.IdleAfter:
			// Never ran a job: idle only once it has been registered longer
			// than IdleAfter, so details.value (hours) agrees with the
			// threshold and a fresh runner isn't flagged.
			idle = true
			h := hours(now.Sub(f.Runner.CreatedAt))
			out = append(out, Finding{
				Type: insight.TypeIdle, Severity: insight.SeverityWarning,
				Description: fmt.Sprintf("No jobs since registration %dh ago", int64(h)),
				Details:     map[string]any{"value": h},
			})
		case f.LastJobAt != nil && now.Sub(*f.LastJobAt) > th.IdleAfter:
			idle = true
			h := hours(now.Sub(*f.LastJobAt))
			out = append(out, Finding{
				Type: insight.TypeIdle, Severity: insight.SeverityWarning,
				Description: fmt.Sprintf("No jobs for %dh", int64(h)),
				Details:     map[string]any{"value": h},
			})
		}
	}

	if f.Runner.Online && !zombie && !idle && f.JobsInWindow < int64(th.UnderutilizedMinJobs) {
		out = append(out, Finding{
			Type: insight.TypeUnderutilized, Severity: insight.SeverityInfo,
			Description: fmt.Sprintf("Only %d jobs in last %s", f.JobsInWindow, days(th.Window)),
			Details:     map[string]any{"value": round1(float64(f.JobsInWindow))},
		})
	}

	// The minimum-jobs gate counts all jobs in the window (ADR-0011); the
	// rate itself is over finished jobs, as in the reports engine.
	if finished := f.SuccessInWindow + f.FailedInWindow; finished > 0 && f.JobsInWindow >= int64(th.FailureMinJobs) {
		pct := float64(f.FailedInWindow) / float64(finished) * 100
		if pct > th.FailureRatePct {
			out = append(out, Finding{
				Type: insight.TypeHighFailureRate, Severity: insight.SeverityWarning,
				Description: fmt.Sprintf("Failure rate %.1f%% over last %s (%d/%d)",
					round1(pct), days(th.Window), f.FailedInWindow, finished),
				Details: map[string]any{
					"value": round1(pct), "failed": f.FailedInWindow, "finished": finished,
				},
			})
		}
	}

	if f.Priced && f.CostPrevious.IsPositive() {
		inc := f.CostCurrent.Sub(f.CostPrevious).Div(f.CostPrevious).Mul(decimal.NewFromInt(100))
		if inc.GreaterThan(decimal.NewFromFloat(th.CostSpikePct)) {
			v := round1(inc.InexactFloat64())
			// Money is shown half-up to 2 decimals, as everywhere in the API.
			prev, cur := f.CostPrevious.Round(2).StringFixed(2), f.CostCurrent.Round(2).StringFixed(2)
			out = append(out, Finding{
				Type: insight.TypeCostSpike, Severity: insight.SeverityWarning,
				Description: fmt.Sprintf("Cost up %.1f%% (%s -> %s %s)", v,
					prev, cur, f.Currency),
				Details: map[string]any{
					"value": v, "currency": f.Currency,
					"current": cur, "previous": prev,
				},
			})
		}
	}
	return out
}

// hours returns d in hours, rounded to one decimal.
func hours(d time.Duration) float64 { return round1(d.Hours()) }

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// days renders a window as whole days ("7d"), or hours when it is shorter than a day.
func days(d time.Duration) string {
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh", int64(d.Hours()))
	}
	return fmt.Sprintf("%dd", int64(d.Hours()/24))
}
