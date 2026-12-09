package dashboard

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/services/cost"
	"github.com/florin-rada/grm-back/internal/services/reports"
)

// InsightCounter counts open insights per severity. Optional: nil omits
// open_insights from the overview.
type InsightCounter interface {
	OpenCountsBySeverity(ctx context.Context, runnerIDs []uint64) (map[string]int64, error)
}

// Overview is the dashboard summary.
type Overview struct {
	TotalRunners   int              `json:"total_runners"`
	ActiveRunners  int              `json:"active_runners"`
	RunningJobs    int64            `json:"running_jobs"`
	PendingJobs    int64            `json:"pending_jobs"`
	Failures24h    int64            `json:"failures_24h"`
	RecentFailures []job.Job        `json:"recent_failures"`
	CostToday      cost.Moneys      `json:"cost_today"`
	OpenInsights   map[string]int64 `json:"open_insights,omitempty"`
}

// Utilization is the busy share of one runner's capacity in a window.
type Utilization struct {
	RunnerID        uint64  `json:"runner_id"`
	Description     string  `json:"description"`
	MaxConcurrent   int64   `json:"max_concurrent"`
	BusySeconds     float64 `json:"busy_seconds"`
	CapacitySeconds float64 `json:"capacity_seconds"`
	UtilizationPct  float64 `json:"utilization_pct"`
}

// Service builds the dashboard read models.
type Service struct {
	scoper   *reports.Scoper
	reports  *reports.Repository
	repo     *Repository
	calc     *cost.Calculator
	insights InsightCounter

	failureMinJobs int
}

// NewService returns a Service. insights may be nil; failureMinJobs is the
// minimum finished jobs for the failure-rate lists.
func NewService(s *reports.Scoper, rr *reports.Repository, r *Repository, c *cost.Calculator, ic InsightCounter, failureMinJobs int) *Service {
	return &Service{scoper: s, reports: rr, repo: r, calc: c, insights: ic, failureMinJobs: failureMinJobs}
}

var severities = []string{"info", "warning", "critical"}

// Overview summarizes the runners in the filter's scope (team, runner and tag
// filters only; the time window is ignored).
func (s *Service) Overview(ctx context.Context, actorID uint64, f report.Filter, now time.Time) (Overview, error) {
	now = now.UTC()
	out := Overview{RecentFailures: []job.Job{}, CostToday: cost.Moneys{}}
	ids, err := s.scoper.ScopeRunners(ctx, actorID, f)
	if err != nil {
		return out, err
	}
	if s.insights != nil {
		out.OpenInsights = map[string]int64{}
		for _, sev := range severities {
			out.OpenInsights[sev] = 0
		}
	}
	if len(ids) == 0 {
		return out, nil
	}

	metas, err := s.reports.LoadRunnerMeta(ctx, ids)
	if err != nil {
		return out, err
	}
	out.TotalRunners = len(metas)
	for _, m := range metas {
		if m.Runner.Online && !m.Runner.Paused {
			out.ActiveRunners++
		}
	}
	if out.RunningJobs, err = s.repo.CountByStatus(ctx, ids, "running", time.Time{}); err != nil {
		return out, err
	}
	if out.PendingJobs, err = s.repo.CountByStatus(ctx, ids, "pending", time.Time{}); err != nil {
		return out, err
	}
	if out.Failures24h, err = s.repo.CountByStatus(ctx, ids, "failed", now.Add(-24*time.Hour)); err != nil {
		return out, err
	}
	if out.RecentFailures, err = s.repo.RecentFailures(ctx, ids, RecentFailuresLimit); err != nil {
		return out, err
	}

	// Cost: scope filters only, priced by the calculator over [00:00 UTC, now).
	cf := report.Filter{
		From: report.BucketDay.Truncate(now), To: now,
		TeamIDs: f.TeamIDs, RunnerIDs: f.RunnerIDs, Tags: f.Tags, Bucket: report.BucketDay,
	}
	if cf.From.Before(cf.To) {
		rep, err := s.calc.Breakdown(ctx, actorID, cf, cost.GroupByNone)
		if err != nil {
			return out, err
		}
		out.CostToday = rep.Totals
		if out.CostToday == nil {
			out.CostToday = cost.Moneys{}
		}
	}

	if s.insights != nil {
		counts, err := s.insights.OpenCountsBySeverity(ctx, ids)
		if err != nil {
			return out, err
		}
		for _, sev := range severities {
			out.OpenInsights[sev] = counts[sev]
		}
	}
	return out, nil
}

// UtilizationPct is the busy share of capacity: capacity is window x
// max(1, maxConcurrent), the result is capped at 100 and rounded to one
// decimal. It also returns the capacity.
func UtilizationPct(busySeconds, windowSeconds float64, maxConcurrent int64) (capacity, pct float64) {
	capacity = windowSeconds * float64(max(1, maxConcurrent))
	if capacity <= 0 {
		return capacity, 0
	}
	pct = math.Round(math.Min(100, busySeconds/capacity*100)*10) / 10
	return capacity, pct
}

// Utilization returns per-runner utilization over [f.From, f.To), busiest
// first (ties by runner id).
func (s *Service) Utilization(ctx context.Context, actorID uint64, f report.Filter) (float64, []Utilization, error) {
	window := f.To.Sub(f.From).Seconds()
	rows := []Utilization{}
	ids, err := s.scoper.ScopeRunners(ctx, actorID, f)
	if err != nil {
		return window, rows, err
	}
	if len(ids) == 0 {
		return window, rows, nil
	}
	metas, err := s.reports.LoadRunnerMeta(ctx, ids)
	if err != nil {
		return window, rows, err
	}
	agg, err := s.reports.Aggregate(ctx, reports.AggQuery{
		RunnerIDs: ids, From: f.From, To: f.To, ProjectIDs: f.ProjectIDs,
		Statuses: f.Statuses, Branches: f.Branches, Names: f.Names,
		GroupBy: []reports.GroupKey{reports.GroupRunner}, Bucket: f.Bucket,
	})
	if err != nil {
		return window, rows, err
	}
	busy := map[uint64]float64{}
	for _, a := range agg {
		busy[a.RunnerID] += a.DurationSeconds
	}
	for _, id := range ids {
		m, ok := metas[id]
		if !ok {
			continue
		}
		capacity, pct := UtilizationPct(busy[id], window, m.Runner.MaxConcurrent)
		rows = append(rows, Utilization{
			RunnerID: id, Description: m.Runner.Description, MaxConcurrent: m.Runner.MaxConcurrent,
			BusySeconds: busy[id], CapacitySeconds: capacity, UtilizationPct: pct,
		})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].UtilizationPct > rows[j].UtilizationPct })
	return window, rows, nil
}
