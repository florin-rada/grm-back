package insights

import (
	"context"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/services/cost"
	"github.com/florin-rada/grm-back/internal/services/reports"
)

// loadChunk bounds the size of IN lists in the facts queries.
const loadChunk = 1000

// RateSource resolves the cost model of runners; *cost.Calculator implements it.
type RateSource interface {
	Rates(ctx context.Context, runnerIDs []uint64) (map[uint64]cost.RunnerRate, map[uint64]reports.RunnerMeta, error)
}

// FactsLoader loads the detector inputs for every runner.
type FactsLoader struct {
	db      *gorm.DB
	reports *reports.Repository
	rates   RateSource
}

// NewFactsLoader returns a FactsLoader on the public database.
func NewFactsLoader(db *gorm.DB, r *reports.Repository, rates RateSource) *FactsLoader {
	return &FactsLoader{db: db, reports: r, rates: rates}
}

// Load returns the facts of every runner (not only sync-active ones). The
// current window is [now-Window, now) and the previous one the Window before.
func (l *FactsLoader) Load(ctx context.Context, now time.Time, th config.Insights) ([]RunnerFacts, error) {
	now = now.UTC()
	var runners []runner.Runner
	if err := l.db.WithContext(ctx).Order("id").Find(&runners).Error; err != nil {
		return nil, fmt.Errorf("load runners: %w", err)
	}
	if len(runners) == 0 {
		return nil, nil
	}
	ids := make([]uint64, len(runners))
	for i, r := range runners {
		ids[i] = r.ID
	}
	rates, _, err := l.rates.Rates(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load rates: %w", err)
	}

	curFrom, prevFrom := now.Add(-th.Window), now.Add(-2*th.Window)
	var cur, prev []reports.AggRow
	lastJob := map[uint64]time.Time{}
	for start := 0; start < len(ids); start += loadChunk {
		chunk := ids[start:min(start+loadChunk, len(ids))]
		c, err := l.reports.Aggregate(ctx, reports.AggQuery{
			RunnerIDs: chunk, From: curFrom, To: now, GroupBy: []reports.GroupKey{reports.GroupRunner}})
		if err != nil {
			return nil, err
		}
		p, err := l.reports.Aggregate(ctx, reports.AggQuery{
			RunnerIDs: chunk, From: prevFrom, To: curFrom, GroupBy: []reports.GroupKey{reports.GroupRunner}})
		if err != nil {
			return nil, err
		}
		cur, prev = append(cur, c...), append(prev, p...)

		var last []struct {
			RunnerID uint64
			LastAt   time.Time
		}
		if err := l.db.WithContext(ctx).Table("jobs").
			Select("runner_id, MAX(created_at) AS last_at").
			Where("runner_id IN ?", chunk).Group("runner_id").Scan(&last).Error; err != nil {
			return nil, fmt.Errorf("last job per runner: %w", err)
		}
		for _, x := range last {
			lastJob[x.RunnerID] = x.LastAt.UTC()
		}
	}

	byID := make(map[uint64]*RunnerFacts, len(runners))
	out := make([]RunnerFacts, len(runners))
	for i, r := range runners {
		rate := rates[r.ID]
		out[i] = RunnerFacts{
			Runner: r, Priced: rate.Priced, CostCurrent: decimal.Zero, CostPrevious: decimal.Zero,
		}
		if rate.Priced {
			out[i].Currency = rate.Model.Currency
		}
		if at, ok := lastJob[r.ID]; ok {
			at := at
			out[i].LastJobAt = &at
		}
		byID[r.ID] = &out[i]
	}
	for _, row := range cur {
		f := byID[row.RunnerID]
		if f == nil {
			continue
		}
		f.JobsInWindow += row.JobCount
		switch row.Status {
		case "success":
			f.SuccessInWindow += row.JobCount
		case "failed":
			f.FailedInWindow += row.JobCount
		}
		if f.Priced {
			f.CostCurrent = f.CostCurrent.Add(cost.CostOf(row.DurationSeconds, rates[row.RunnerID].Model.Rate))
		}
	}
	for _, row := range prev {
		f := byID[row.RunnerID]
		if f == nil || !f.Priced {
			continue
		}
		f.CostPrevious = f.CostPrevious.Add(cost.CostOf(row.DurationSeconds, rates[row.RunnerID].Model.Rate))
	}
	return out, nil
}
