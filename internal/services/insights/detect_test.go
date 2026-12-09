package insights

import (
	"slices"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/models/insight"
	"github.com/florin-rada/grm-back/internal/models/runner"
)

func TestDetect(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	ago := func(h float64) *time.Time {
		v := now.Add(-time.Duration(h * float64(time.Hour)))
		return &v
	}
	th := config.Insights{
		Window: 168 * time.Hour, IdleAfter: 24 * time.Hour, ZombieAfter: 24 * time.Hour,
		UnderutilizedMinJobs: 5, FailureMinJobs: 10, FailureRatePct: 25, CostSpikePct: 50,
	}
	// healthy returns facts for an online, busy, healthy runner; rows tweak it.
	healthy := func(mod func(*RunnerFacts)) RunnerFacts {
		f := RunnerFacts{
			Runner:          runner.Runner{Online: true, ContactedAt: ago(0.1), CreatedAt: *ago(1000)},
			LastJobAt:       ago(1),
			JobsInWindow:    40,
			SuccessInWindow: 38,
			FailedInWindow:  2,
		}
		if mod != nil {
			mod(&f)
		}
		return f
	}
	d := decimal.RequireFromString

	type want struct {
		typ   insight.Type
		sev   insight.Severity
		value float64
	}
	tests := []struct {
		name string
		f    RunnerFacts
		want []want
	}{
		{"healthy", healthy(nil), nil},
		{"zombie", healthy(func(f *RunnerFacts) {
			f.Runner.Online = false
			f.Runner.ContactedAt = ago(30)
		}), []want{{insight.TypeZombie, insight.SeverityCritical, 30}}},
		{"offline but contacted recently", healthy(func(f *RunnerFacts) {
			f.Runner.Online = false
			f.Runner.ContactedAt = ago(1)
		}), nil},
		{"never contacted, old runner is zombie", healthy(func(f *RunnerFacts) {
			f.Runner.Online = false
			f.Runner.ContactedAt = nil
		}), []want{{insight.TypeZombie, insight.SeverityCritical, 1000}}},
		{"never contacted, new runner is not zombie", healthy(func(f *RunnerFacts) {
			f.Runner.Online = false
			f.Runner.ContactedAt = nil
			f.Runner.CreatedAt = *ago(2)
		}), nil},
		{"zombie suppresses idle and underutilized", healthy(func(f *RunnerFacts) {
			f.Runner.Online = false
			f.Runner.ContactedAt = ago(30)
			f.LastJobAt = nil
			f.JobsInWindow, f.SuccessInWindow, f.FailedInWindow = 0, 0, 0
		}), []want{{insight.TypeZombie, insight.SeverityCritical, 30}}},
		{"idle", healthy(func(f *RunnerFacts) { f.LastJobAt = ago(30) }),
			[]want{{insight.TypeIdle, insight.SeverityWarning, 30}}},
		{"idle with no jobs ever", healthy(func(f *RunnerFacts) { f.LastJobAt = nil }),
			[]want{{insight.TypeIdle, insight.SeverityWarning, 1000}}},
		{"new runner with no jobs is not idle yet", healthy(func(f *RunnerFacts) {
			f.LastJobAt = nil
			f.Runner.CreatedAt = *ago(2)
			f.JobsInWindow, f.SuccessInWindow, f.FailedInWindow = 0, 0, 0
		}), []want{{insight.TypeUnderutilized, insight.SeverityInfo, 0}}},
		{"idle suppresses underutilized", healthy(func(f *RunnerFacts) {
			f.LastJobAt = ago(30)
			f.JobsInWindow, f.SuccessInWindow, f.FailedInWindow = 3, 3, 0
		}), []want{{insight.TypeIdle, insight.SeverityWarning, 30}}},
		{"underutilized", healthy(func(f *RunnerFacts) {
			f.LastJobAt = ago(1)
			f.JobsInWindow, f.SuccessInWindow, f.FailedInWindow = 3, 3, 0
		}), []want{{insight.TypeUnderutilized, insight.SeverityInfo, 3}}},
		{"failure 30% with 20 jobs", healthy(func(f *RunnerFacts) {
			f.JobsInWindow, f.SuccessInWindow, f.FailedInWindow = 20, 14, 6
		}), []want{{insight.TypeHighFailureRate, insight.SeverityWarning, 30}}},
		{"failure 50% with only 4 jobs", healthy(func(f *RunnerFacts) {
			f.JobsInWindow, f.SuccessInWindow, f.FailedInWindow = 4, 2, 2
		}), []want{{insight.TypeUnderutilized, insight.SeverityInfo, 4}}},
		{"failure at exactly the threshold is not flagged", healthy(func(f *RunnerFacts) {
			f.JobsInWindow, f.SuccessInWindow, f.FailedInWindow = 20, 15, 5
		}), nil},
		{"many jobs but none finished", healthy(func(f *RunnerFacts) {
			f.JobsInWindow, f.SuccessInWindow, f.FailedInWindow = 20, 0, 0
		}), nil},
		{"cost spike 100 to 160", healthy(func(f *RunnerFacts) {
			f.Priced, f.Currency = true, "EUR"
			f.CostPrevious, f.CostCurrent = d("100"), d("160")
		}), []want{{insight.TypeCostSpike, insight.SeverityWarning, 60}}},
		{"cost +50% exactly is not a spike", healthy(func(f *RunnerFacts) {
			f.Priced, f.Currency = true, "EUR"
			f.CostPrevious, f.CostCurrent = d("100"), d("150")
		}), nil},
		{"cost previous zero", healthy(func(f *RunnerFacts) {
			f.Priced, f.Currency = true, "EUR"
			f.CostPrevious, f.CostCurrent = d("0"), d("160")
		}), nil},
		{"cost unpriced", healthy(func(f *RunnerFacts) {
			f.CostPrevious, f.CostCurrent = d("100"), d("160")
		}), nil},
		{"zombie plus high failure", healthy(func(f *RunnerFacts) {
			f.Runner.Online = false
			f.Runner.ContactedAt = ago(30)
			f.JobsInWindow, f.SuccessInWindow, f.FailedInWindow = 20, 10, 10
		}), []want{
			{insight.TypeZombie, insight.SeverityCritical, 30},
			{insight.TypeHighFailureRate, insight.SeverityWarning, 50},
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Detect(tc.f, th, now)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d findings %+v, want %d", len(got), got, len(tc.want))
			}
			for i, w := range tc.want {
				g := got[i]
				if g.Type != w.typ || g.Severity != w.sev {
					t.Errorf("finding %d = %s/%s, want %s/%s", i, g.Type, g.Severity, w.typ, w.sev)
				}
				v, ok := g.Details["value"].(float64)
				if !ok || v != w.value {
					t.Errorf("finding %d details.value = %#v, want %v", i, g.Details["value"], w.value)
				}
				if g.Description == "" {
					t.Errorf("finding %d has no description", i)
				}
			}
		})
	}

	t.Run("descriptions and details", func(t *testing.T) {
		idle := Detect(healthy(func(f *RunnerFacts) { f.LastJobAt = ago(31) }), th, now)
		if len(idle) != 1 || idle[0].Description != "No jobs for 31h" {
			t.Errorf("idle = %+v", idle)
		}
		fail := Detect(healthy(func(f *RunnerFacts) {
			f.JobsInWindow, f.SuccessInWindow, f.FailedInWindow = 50, 29, 21
		}), th, now)
		if len(fail) != 1 || fail[0].Description != "Failure rate 42.0% over last 7d (21/50)" {
			t.Errorf("failure = %+v", fail)
		}
		cost := Detect(healthy(func(f *RunnerFacts) {
			f.Priced, f.Currency = true, "EUR"
			f.CostPrevious, f.CostCurrent = d("100"), d("160")
		}), th, now)
		if len(cost) != 1 || cost[0].Details["currency"] != "EUR" ||
			cost[0].Details["current"] != "160.00" || cost[0].Details["previous"] != "100.00" {
			t.Errorf("cost details = %+v", cost)
		}
		thirds := Detect(healthy(func(f *RunnerFacts) {
			f.Priced, f.Currency = true, "USD"
			f.CostPrevious, f.CostCurrent = d("0.75"), d("1.3333333333333333")
		}), th, now)
		if len(thirds) != 1 || thirds[0].Description != "Cost up 77.8% (0.75 -> 1.33 USD)" ||
			thirds[0].Details["current"] != "1.33" || thirds[0].Details["previous"] != "0.75" {
			t.Errorf("unrounded cost = %+v", thirds)
		}
	})

	t.Run("order is stable", func(t *testing.T) {
		got := Detect(healthy(func(f *RunnerFacts) {
			f.Runner.Online = false
			f.Runner.ContactedAt = ago(30)
			f.JobsInWindow, f.SuccessInWindow, f.FailedInWindow = 20, 10, 10
			f.Priced, f.Currency = true, "EUR"
			f.CostPrevious, f.CostCurrent = d("10"), d("20")
		}), th, now)
		var types []insight.Type
		for _, g := range got {
			types = append(types, g.Type)
		}
		if !slices.Equal(types, []insight.Type{insight.TypeZombie, insight.TypeHighFailureRate, insight.TypeCostSpike}) {
			t.Errorf("types = %v", types)
		}
	})
}
