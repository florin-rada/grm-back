package cost

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/costmodel"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/services/reports"
)

// Group dimensions accepted by Breakdown.
const (
	GroupByRunner  = "runner"
	GroupByTeam    = "team"
	GroupByProject = "project"
	GroupByTag     = "tag"
	GroupByNone    = "none"
)

const (
	noProjectKey   = "(none)"
	noProjectLabel = "(no project)"
)

// RunnerRate is the model pricing a runner's jobs; Priced is false when no
// model applies.
type RunnerRate struct {
	Model  costmodel.CostModel
	Priced bool
}

// CostGroup is the cost of one group (runner, team, project or tag).
type CostGroup struct {
	Key             string  `json:"key"`
	ID              uint64  `json:"id,omitempty"`
	Label           string  `json:"label"`
	Costs           Moneys  `json:"costs"`
	JobCount        int64   `json:"job_count"`
	DurationSeconds float64 `json:"duration_seconds"`
	UnpricedJobs    int64   `json:"unpriced_jobs"`
}

// CostReport is the cost breakdown. Jobs of runners without an applicable
// model count in UnpricedJobs, not as zero cost.
type CostReport struct {
	Totals       Moneys      `json:"totals"`
	UnpricedJobs int64       `json:"unpriced_jobs"`
	Groups       []CostGroup `json:"groups"`
}

// TrendPoint is the cost in one time bucket; every currency seen in the range
// appears in every point.
type TrendPoint struct {
	BucketStart time.Time `json:"bucket_start"`
	Costs       Moneys    `json:"costs"`
}

// Calculator prices aggregated job durations (ADR-0010).
type Calculator struct {
	scoper *reports.Scoper
	repo   *reports.Repository
	models *ModelsRepository
}

// NewCalculator returns a Calculator.
func NewCalculator(s *reports.Scoper, r *reports.Repository, m *ModelsRepository) *Calculator {
	return &Calculator{scoper: s, repo: r, models: m}
}

// Rates resolves the model of every given runner. The map has an entry per
// runner that exists; Priced is false when no model applies.
func (c *Calculator) Rates(ctx context.Context, runnerIDs []uint64) (map[uint64]RunnerRate, map[uint64]reports.RunnerMeta, error) {
	metas, err := c.repo.LoadRunnerMeta(ctx, runnerIDs)
	if err != nil {
		return nil, nil, err
	}
	seen := map[uint64]struct{}{}
	var teamIDs []uint64
	for _, m := range metas {
		for _, id := range m.TeamIDs {
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				teamIDs = append(teamIDs, id)
			}
		}
	}
	sort.Slice(teamIDs, func(i, j int) bool { return teamIDs[i] < teamIDs[j] })
	models, err := c.models.ForRunners(ctx, teamIDs)
	if err != nil {
		return nil, nil, err
	}
	rates := make(map[uint64]RunnerRate, len(metas))
	for id, m := range metas {
		model, ok := Resolve(m, models)
		rates[id] = RunnerRate{Model: model, Priced: ok}
	}
	return rates, metas, nil
}

func (c *Calculator) aggregate(ctx context.Context, ids []uint64, f report.Filter, groups ...reports.GroupKey) ([]reports.AggRow, error) {
	return c.repo.Aggregate(ctx, reports.AggQuery{
		RunnerIDs: ids, From: f.From, To: f.To, ProjectIDs: f.ProjectIDs,
		Statuses: f.Statuses, Branches: f.Branches, Names: f.Names,
		GroupBy: groups, Bucket: f.Bucket,
	})
}

type groupAcc struct {
	g CostGroup
}

func (a *groupAcc) add(row reports.AggRow, rate RunnerRate, price decimal.Decimal) {
	a.g.JobCount += row.JobCount
	a.g.DurationSeconds += row.DurationSeconds
	if rate.Priced {
		a.g.Costs.Add(rate.Model.Currency, price)
	} else {
		a.g.UnpricedJobs += row.JobCount
	}
}

// Breakdown prices the jobs in scope and groups them by groupBy (runner, team,
// project, tag or none). Team groups only include teams the actor belongs to.
func (c *Calculator) Breakdown(ctx context.Context, actorID uint64, f report.Filter, groupBy string) (CostReport, error) {
	switch groupBy {
	case GroupByRunner, GroupByTeam, GroupByProject, GroupByTag, GroupByNone:
	default:
		return CostReport{}, apperr.Validation("group_by must be runner, team, project, tag or none")
	}
	out := CostReport{Totals: Moneys{}, Groups: []CostGroup{}}
	ids, err := c.scoper.ScopeRunners(ctx, actorID, f)
	if err != nil {
		return out, err
	}
	if len(ids) == 0 {
		return out, nil
	}
	rates, metas, err := c.Rates(ctx, ids)
	if err != nil {
		return out, err
	}
	keys := []reports.GroupKey{reports.GroupRunner}
	if groupBy == GroupByProject {
		keys = append(keys, reports.GroupProject)
	}
	rows, err := c.aggregate(ctx, ids, f, keys...)
	if err != nil {
		return out, err
	}

	var actorTeams map[uint64]struct{}
	if groupBy == GroupByTeam {
		tids, err := c.models.UserTeamIDs(ctx, actorID)
		if err != nil {
			return out, err
		}
		actorTeams = map[uint64]struct{}{}
		for _, id := range tids {
			actorTeams[id] = struct{}{}
		}
	}

	accs := map[string]*groupAcc{}
	touch := func(key string, id uint64) *groupAcc {
		a := accs[key]
		if a == nil {
			a = &groupAcc{g: CostGroup{Key: key, ID: id, Costs: Moneys{}}}
			accs[key] = a
		}
		return a
	}
	for _, row := range rows {
		rate := rates[row.RunnerID] // zero value: unpriced
		var price decimal.Decimal
		if rate.Priced {
			price = costOfDec(decimal.NewFromFloat(row.DurationSeconds), rate.Model.Rate)
			out.Totals.Add(rate.Model.Currency, price)
		} else {
			out.UnpricedJobs += row.JobCount
		}
		meta := metas[row.RunnerID]
		switch groupBy {
		case GroupByRunner:
			a := touch(fmt.Sprint(row.RunnerID), row.RunnerID)
			a.g.Label = runnerLabel(meta)
			a.add(row, rate, price)
		case GroupByTeam:
			for _, tid := range meta.TeamIDs {
				if _, ok := actorTeams[tid]; ok {
					touch(fmt.Sprint(tid), tid).add(row, rate, price)
				}
			}
		case GroupByProject:
			if row.ProjectID == 0 {
				a := touch(noProjectKey, 0)
				a.g.Label = noProjectLabel
				a.add(row, rate, price)
			} else {
				touch(fmt.Sprint(row.ProjectID), row.ProjectID).add(row, rate, price)
			}
		case GroupByTag:
			tags := slices.Compact(slices.Sorted(slices.Values(meta.Tags)))
			if len(tags) == 0 {
				tags = []string{reports.Untagged}
			}
			for _, tag := range tags {
				a := touch(tag, 0)
				a.g.Label = tag
				a.add(row, rate, price)
			}
		}
	}
	if err := c.label(ctx, groupBy, accs); err != nil {
		return out, err
	}
	for _, a := range accs {
		out.Groups = append(out.Groups, a.g)
	}
	sort.Slice(out.Groups, func(i, j int) bool {
		ai, aj := firstAmount(out.Groups[i].Costs), firstAmount(out.Groups[j].Costs)
		if cmp := ai.Cmp(aj); cmp != 0 {
			return cmp > 0
		}
		return out.Groups[i].Key < out.Groups[j].Key
	})
	return out, nil
}

// firstAmount is the amount of the group's first currency (zero when unpriced).
func firstAmount(m Moneys) decimal.Decimal {
	if len(m) == 0 {
		return decimal.Zero
	}
	return m[0].Amount
}

func runnerLabel(m reports.RunnerMeta) string {
	if m.Runner.Description != "" {
		return m.Runner.Description
	}
	return fmt.Sprintf("runner #%d", m.Runner.GitlabRunnerID)
}

// label fills the labels of team and project groups from the database.
func (c *Calculator) label(ctx context.Context, groupBy string, accs map[string]*groupAcc) error {
	var ids []uint64
	for _, a := range accs {
		if a.g.ID != 0 {
			ids = append(ids, a.g.ID)
		}
	}
	var names map[uint64]string
	var err error
	switch groupBy {
	case GroupByTeam:
		names, err = c.models.TeamNames(ctx, ids)
	case GroupByProject:
		names, err = c.models.ProjectLabels(ctx, ids)
	default:
		return nil
	}
	if err != nil {
		return err
	}
	for _, a := range accs {
		if a.g.ID != 0 {
			a.g.Label = names[a.g.ID]
		}
	}
	return nil
}

// Trends returns the cost per time bucket over [Truncate(from), to), dense,
// with every currency seen in the range in every point.
func (c *Calculator) Trends(ctx context.Context, actorID uint64, f report.Filter) ([]TrendPoint, error) {
	ids, err := c.scoper.ScopeRunners(ctx, actorID, f)
	if err != nil {
		return nil, err
	}
	var rows []reports.AggRow
	rates := map[uint64]RunnerRate{}
	if len(ids) > 0 {
		if rates, _, err = c.Rates(ctx, ids); err != nil {
			return nil, err
		}
		if rows, err = c.aggregate(ctx, ids, f, reports.GroupRunner, reports.GroupBucket); err != nil {
			return nil, err
		}
	}
	byBucket := map[time.Time]*Moneys{}
	currencies := map[string]struct{}{}
	for _, row := range rows {
		rate := rates[row.RunnerID]
		if !rate.Priced {
			continue
		}
		currencies[rate.Model.Currency] = struct{}{}
		k := row.BucketStart.UTC()
		m := byBucket[k]
		if m == nil {
			m = &Moneys{}
			byBucket[k] = m
		}
		m.Add(rate.Model.Currency, costOfDec(decimal.NewFromFloat(row.DurationSeconds), rate.Model.Rate))
	}
	pts := []TrendPoint{}
	for t := f.Bucket.Truncate(f.From); t.Before(f.To); t = reports.NextBucket(f.Bucket, t) {
		costs := Moneys{}
		for cur := range currencies {
			costs.Add(cur, decimal.Zero)
		}
		if m := byBucket[t]; m != nil {
			for _, mo := range *m {
				costs.Add(mo.Currency, mo.Amount)
			}
		}
		pts = append(pts, TrendPoint{BucketStart: t, Costs: costs})
	}
	return pts, nil
}
