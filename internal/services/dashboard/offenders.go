package dashboard

import (
	"context"
	"fmt"
	"math"
	"sort"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/services/cost"
	"github.com/florin-rada/grm-back/internal/services/reports"
)

// Top offenders limit bounds.
const (
	DefaultOffendersLimit = 5
	MaxOffendersLimit     = 50
)

// Offender is a runner or project ranked by cost or failure rate.
type Offender struct {
	ID          uint64      `json:"id"`
	Label       string      `json:"label"`
	Cost        *cost.Money `json:"cost,omitempty"`
	FailureRate *float64    `json:"failure_rate,omitempty"`
	JobCount    int64       `json:"job_count"`
}

// OffendersByCost holds the most expensive entities per currency.
type OffendersByCost struct {
	Runners  map[string][]Offender     `json:"runners"`
	Projects map[string][]Offender     `json:"projects"`
	Jobs     map[string][]cost.JobCost `json:"jobs"`
}

// OffendersByFailureRate holds the entities with the highest failure rate.
type OffendersByFailureRate struct {
	Runners  []Offender `json:"runners"`
	Projects []Offender `json:"projects"`
}

// TopOffenders is the top_offenders read model.
type TopOffenders struct {
	ByCost        OffendersByCost        `json:"by_cost"`
	ByFailureRate OffendersByFailureRate `json:"by_failure_rate"`
}

func emptyOffenders() TopOffenders {
	return TopOffenders{
		ByCost: OffendersByCost{
			Runners: map[string][]Offender{}, Projects: map[string][]Offender{},
			Jobs: map[string][]cost.JobCost{},
		},
		ByFailureRate: OffendersByFailureRate{Runners: []Offender{}, Projects: []Offender{}},
	}
}

// FailureStat counts the finished jobs of one entity.
type FailureStat struct {
	ID      uint64
	Label   string
	Failed  int64
	Success int64
}

// Finished is the number of finished (failed or successful) jobs.
func (s FailureStat) Finished() int64 { return s.Failed + s.Success }

// FailureRate is failed / finished as a fraction in 0..1 rounded to four
// decimals: the same definition and scale as the reports engine's
// failure_rate (reports.Stats), so the field means one thing in the API.
func FailureRate(failed, success int64) float64 {
	den := failed + success
	if den <= 0 {
		return 0
	}
	return math.Round(float64(failed)/float64(den)*1e4) / 1e4
}

// RankFailures keeps the entities with at least minJobs finished jobs and
// returns the first limit by failure rate desc, job count desc, id asc.
func RankFailures(stats []FailureStat, minJobs, limit int) []Offender {
	out := []Offender{}
	for _, s := range stats {
		if s.Finished() < int64(minJobs) || s.Finished() == 0 {
			continue
		}
		rate := FailureRate(s.Failed, s.Success)
		out = append(out, Offender{ID: s.ID, Label: s.Label, FailureRate: &rate, JobCount: s.Finished()})
	}
	sort.Slice(out, func(i, j int) bool {
		if *out[i].FailureRate != *out[j].FailureRate {
			return *out[i].FailureRate > *out[j].FailureRate
		}
		if out[i].JobCount != out[j].JobCount {
			return out[i].JobCount > out[j].JobCount
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// TopByCurrency returns, per currency, the limit most expensive groups: amount
// desc, then id asc. Groups without a cost in a currency are skipped, as is
// the id-less "(no project)" group.
func TopByCurrency(groups []cost.CostGroup, limit int) map[string][]Offender {
	out := map[string][]Offender{}
	for _, g := range groups {
		if g.ID == 0 {
			continue
		}
		for _, m := range g.Costs {
			m := m
			out[m.Currency] = append(out[m.Currency], Offender{ID: g.ID, Label: g.Label, Cost: &m, JobCount: g.JobCount})
		}
	}
	for cur, list := range out {
		sort.Slice(list, func(i, j int) bool {
			if c := list[i].Cost.Amount.Cmp(list[j].Cost.Amount); c != 0 {
				return c > 0
			}
			return list[i].ID < list[j].ID
		})
		if len(list) > limit {
			list = list[:limit]
		}
		out[cur] = list
	}
	return out
}

// RunnersByCurrency maps calculator runner costs to offenders.
func RunnersByCurrency(in map[string][]cost.RunnerCost) map[string][]Offender {
	out := map[string][]Offender{}
	for cur, list := range in {
		offs := make([]Offender, 0, len(list))
		for _, rc := range list {
			c := rc.Cost
			offs = append(offs, Offender{ID: rc.RunnerID, Label: rc.Description, Cost: &c, JobCount: rc.JobCount})
		}
		out[cur] = offs
	}
	return out
}

// TopOffenders ranks runners, projects and jobs by cost and runners and
// projects by failure rate over the filter's window. limit is 1..50.
func (s *Service) TopOffenders(ctx context.Context, actorID uint64, f report.Filter, limit int) (TopOffenders, error) {
	out := emptyOffenders()
	if limit < 1 || limit > MaxOffendersLimit {
		return out, apperr.Validation("limit must be between 1 and 50")
	}
	ids, err := s.scoper.ScopeRunners(ctx, actorID, f)
	if err != nil {
		return out, err
	}
	if len(ids) == 0 {
		return out, nil
	}

	runners, err := s.calc.TopRunners(ctx, actorID, f, limit)
	if err != nil {
		return out, err
	}
	out.ByCost.Runners = RunnersByCurrency(runners)
	rep, err := s.calc.Breakdown(ctx, actorID, f, cost.GroupByProject)
	if err != nil {
		return out, err
	}
	out.ByCost.Projects = TopByCurrency(rep.Groups, limit)
	jobs, err := s.calc.TopJobs(ctx, actorID, f, limit)
	if err != nil {
		return out, err
	}
	if jobs != nil {
		out.ByCost.Jobs = jobs
	}

	rows, err := s.reports.Aggregate(ctx, reports.AggQuery{
		RunnerIDs: ids, From: f.From, To: f.To, ProjectIDs: f.ProjectIDs,
		Statuses: f.Statuses, Branches: f.Branches, Names: f.Names,
		GroupBy: []reports.GroupKey{reports.GroupRunner, reports.GroupProject}, Bucket: f.Bucket,
	})
	if err != nil {
		return out, err
	}
	byRunner, byProject := map[uint64]*FailureStat{}, map[uint64]*FailureStat{}
	count := func(m map[uint64]*FailureStat, id uint64, r reports.AggRow) {
		st := m[id]
		if st == nil {
			st = &FailureStat{ID: id}
			m[id] = st
		}
		switch r.Status {
		case "failed":
			st.Failed += r.JobCount
		case "success":
			st.Success += r.JobCount
		}
	}
	for _, r := range rows {
		count(byRunner, r.RunnerID, r)
		if r.ProjectID != 0 {
			count(byProject, r.ProjectID, r)
		}
	}
	metas, err := s.reports.LoadRunnerMeta(ctx, ids)
	if err != nil {
		return out, err
	}
	projectLabels := map[uint64]string{}
	for _, g := range rep.Groups {
		projectLabels[g.ID] = g.Label
	}
	runnerStats := make([]FailureStat, 0, len(byRunner))
	for id, st := range byRunner {
		st.Label = metas[id].Runner.Description
		if st.Label == "" {
			st.Label = fmt.Sprintf("runner #%d", metas[id].Runner.GitlabRunnerID)
		}
		runnerStats = append(runnerStats, *st)
	}
	projectStats := make([]FailureStat, 0, len(byProject))
	for id, st := range byProject {
		st.Label = projectLabels[id]
		projectStats = append(projectStats, *st)
	}
	out.ByFailureRate.Runners = RankFailures(runnerStats, s.failureMinJobs, limit)
	out.ByFailureRate.Projects = RankFailures(projectStats, s.failureMinJobs, limit)
	return out, nil
}
