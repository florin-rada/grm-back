package cost

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/models/costmodel"
	"github.com/florin-rada/grm-back/internal/models/job"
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
	cfg    config.Cost
}

// NewCalculator returns a Calculator; cfg supplies the anomaly settings.
func NewCalculator(s *reports.Scoper, r *reports.Repository, m *ModelsRepository, cfg config.Cost) *Calculator {
	return &Calculator{scoper: s, repo: r, models: m, cfg: cfg}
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

// bucketCosts prices the jobs of the given runners per bucket of f (f.From,
// f.To and f.Bucket are used as given). It also returns the currencies seen.
// Runners without a model are skipped.
func (c *Calculator) bucketCosts(ctx context.Context, ids []uint64, f report.Filter) (map[time.Time]*Moneys, map[string]struct{}, error) {
	byBucket := map[time.Time]*Moneys{}
	currencies := map[string]struct{}{}
	if len(ids) == 0 {
		return byBucket, currencies, nil
	}
	rates, _, err := c.Rates(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	rows, err := c.aggregate(ctx, ids, f, reports.GroupRunner, reports.GroupBucket)
	if err != nil {
		return nil, nil, err
	}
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
	return byBucket, currencies, nil
}

// Anomalies reports the days of [from, to) whose cost, per currency, is
// anomalously above the mean of the preceding baseline days (ADR-0010). The
// baseline reaches back before from; days without jobs count as zero.
func (c *Calculator) Anomalies(ctx context.Context, actorID uint64, f report.Filter) ([]Anomaly, error) {
	out := []Anomaly{}
	ids, err := c.scoper.ScopeRunners(ctx, actorID, f) // authorization uses the user's filter
	if err != nil || len(ids) == 0 {
		return out, err
	}
	n := c.cfg.AnomalyBaselineDays
	qf := f
	qf.Bucket = report.BucketDay
	from := report.BucketDay.Truncate(f.From)
	qf.From = from.AddDate(0, 0, -n) // the widened window skips Filter.Validate on purpose
	byDay, currencies, err := c.bucketCosts(ctx, ids, qf)
	if err != nil {
		return nil, err
	}
	curs := make([]string, 0, len(currencies))
	for cur := range currencies {
		curs = append(curs, cur)
	}
	for _, cur := range curs {
		var series []DailyCost
		for t := qf.From; t.Before(f.To); t = t.AddDate(0, 0, 1) {
			amt := decimal.Zero
			if m := byDay[t]; m != nil {
				for _, mo := range *m {
					if mo.Currency == cur {
						amt = mo.Amount
					}
				}
			}
			series = append(series, DailyCost{Day: t, Amount: amt})
		}
		out = append(out, DetectAnomalies(series, cur, from, n, c.cfg.AnomalyThresholdPct, c.cfg.MinBaseline())...)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Day.Equal(out[j].Day) {
			return out[i].Day.Before(out[j].Day)
		}
		return out[i].Currency < out[j].Currency
	})
	return out, nil
}

// Trends returns the cost per time bucket over [Truncate(from), to), dense,
// with every currency seen in the range in every point.
func (c *Calculator) Trends(ctx context.Context, actorID uint64, f report.Filter) ([]TrendPoint, error) {
	ids, err := c.scoper.ScopeRunners(ctx, actorID, f)
	if err != nil {
		return nil, err
	}
	byBucket, currencies, err := c.bucketCosts(ctx, ids, f)
	if err != nil {
		return nil, err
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

// Bounds of the top lists' limit.
const (
	DefaultTopLimit = 10
	MaxTopLimit     = 100
)

// JobCost is a job with its cost.
type JobCost struct {
	Job  job.Job `json:"job"`
	Cost Money   `json:"cost"`
}

// RunnerCost is a runner with its cost in the window.
type RunnerCost struct {
	RunnerID    uint64 `json:"runner_id"`
	Description string `json:"description"`
	Cost        Money  `json:"cost"`
	JobCount    int64  `json:"job_count"`
}

func checkTopLimit(limit int) error {
	if limit < 1 || limit > MaxTopLimit {
		return apperr.Validation("limit must be between 1 and 100")
	}
	return nil
}

// TopJobs returns, per currency, the limit most expensive jobs in scope.
// Jobs of runners without an applicable model are excluded.
func (c *Calculator) TopJobs(ctx context.Context, actorID uint64, f report.Filter, limit int) (map[string][]JobCost, error) {
	if err := checkTopLimit(limit); err != nil {
		return nil, err
	}
	out := map[string][]JobCost{}
	ids, err := c.scoper.ScopeRunners(ctx, actorID, f)
	if err != nil || len(ids) == 0 {
		return out, err
	}
	rates, _, err := c.Rates(ctx, ids)
	if err != nil {
		return nil, err
	}
	byCurrency := map[string]map[uint64]decimal.Decimal{}
	for id, r := range rates {
		if !r.Priced {
			continue
		}
		m := byCurrency[r.Model.Currency]
		if m == nil {
			m = map[uint64]decimal.Decimal{}
			byCurrency[r.Model.Currency] = m
		}
		m[id] = r.Model.Rate
	}
	for cur, m := range byCurrency {
		jobs, err := c.repo.TopJobsWeighted(ctx, m, f, limit)
		if err != nil {
			return nil, err
		}
		if len(jobs) == 0 {
			continue
		}
		list := make([]JobCost, 0, len(jobs))
		for _, j := range jobs {
			list = append(list, JobCost{Job: j, Cost: Money{Currency: cur, Amount: CostOf(j.Duration, m[j.RunnerID])}})
		}
		out[cur] = list
	}
	return out, nil
}

// TopRunners returns, per currency, the limit most expensive runners in scope.
func (c *Calculator) TopRunners(ctx context.Context, actorID uint64, f report.Filter, limit int) (map[string][]RunnerCost, error) {
	if err := checkTopLimit(limit); err != nil {
		return nil, err
	}
	out := map[string][]RunnerCost{}
	ids, err := c.scoper.ScopeRunners(ctx, actorID, f)
	if err != nil || len(ids) == 0 {
		return out, err
	}
	rates, metas, err := c.Rates(ctx, ids)
	if err != nil {
		return nil, err
	}
	rows, err := c.aggregate(ctx, ids, f, reports.GroupRunner)
	if err != nil {
		return nil, err
	}
	perRunner := map[uint64]*RunnerCost{}
	secs := map[uint64]float64{}
	for _, row := range rows {
		rate := rates[row.RunnerID]
		if !rate.Priced {
			continue
		}
		rc := perRunner[row.RunnerID]
		if rc == nil {
			rc = &RunnerCost{
				RunnerID:    row.RunnerID,
				Description: runnerLabel(metas[row.RunnerID]),
				Cost:        Money{Currency: rate.Model.Currency},
			}
			perRunner[row.RunnerID] = rc
		}
		rc.JobCount += row.JobCount
		secs[row.RunnerID] += row.DurationSeconds
	}
	for id, rc := range perRunner {
		rc.Cost.Amount = CostOf(secs[id], rates[id].Model.Rate)
		out[rc.Cost.Currency] = append(out[rc.Cost.Currency], *rc)
	}
	for cur, list := range out {
		sort.Slice(list, func(i, j int) bool {
			if cmp := list[i].Cost.Amount.Cmp(list[j].Cost.Amount); cmp != 0 {
				return cmp > 0
			}
			return list[i].RunnerID < list[j].RunnerID
		})
		if len(list) > limit {
			list = list[:limit]
		}
		out[cur] = list
	}
	return out, nil
}
