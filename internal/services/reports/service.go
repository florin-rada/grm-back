package reports

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"

	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/project"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
)

// Untagged is the by_tag key of runners that have no tags.
const Untagged = "(untagged)"

// RunnerReport is the report of one runner.
type RunnerReport struct {
	Runner runner.Runner `json:"runner"`
	Totals Stats         `json:"totals"`
	Series []SeriesPoint `json:"series"`
}

// TeamReport is the report of one team.
type TeamReport struct {
	Team     team.Team     `json:"team"`
	Totals   Stats         `json:"totals"`
	Series   []SeriesPoint `json:"series"`
	ByRunner []Breakdown   `json:"by_runner"`
}

// ProjectReport is the report of one project.
type ProjectReport struct {
	Project  project.Project `json:"project"`
	Totals   Stats           `json:"totals"`
	Series   []SeriesPoint   `json:"series"`
	ByRunner []Breakdown     `json:"by_runner"`
}

// TagsReport groups jobs by runner tag.
type TagsReport struct {
	ByTag []Breakdown `json:"by_tag"`
}

// SummaryReport is the overall report across the filter scope.
type SummaryReport struct {
	RunnerCount int              `json:"runner_count"`
	Totals      Stats            `json:"totals"`
	Series      []SeriesPoint    `json:"series"`
	ByStatus    map[string]int64 `json:"by_status"`
}

type store interface {
	Aggregate(ctx context.Context, q AggQuery) ([]AggRow, error)
	LoadRunnerMeta(ctx context.Context, ids []uint64) (map[uint64]RunnerMeta, error)
	GetTeam(ctx context.Context, id uint64) (team.Team, error)
}

type accessAPI interface {
	Require(ctx context.Context, userID, teamID uint64, min team.Role) error
	RequireRunner(ctx context.Context, userID, runnerID uint64, min team.Role) error
}

type scoper interface {
	ScopeRunners(ctx context.Context, userID uint64, f report.Filter) ([]uint64, error)
}

type projectGetter interface {
	Get(ctx context.Context, actorID, id uint64) (project.Project, error)
}

// Service builds the report endpoints' payloads.
type Service struct {
	repo     store
	access   accessAPI
	scope    scoper
	projects projectGetter
}

// NewService returns a Service.
func NewService(r store, a accessAPI, s scoper, p projectGetter) *Service {
	return &Service{repo: r, access: a, scope: s, projects: p}
}

// GetTeam returns the team row; ErrNotFound if it does not exist.
func (r *Repository) GetTeam(ctx context.Context, id uint64) (team.Team, error) {
	var t team.Team
	err := r.db.WithContext(ctx).First(&t, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return t, apperr.Wrap(apperr.ErrNotFound, "team not found", nil)
	}
	if err != nil {
		return t, fmt.Errorf("get team: %w", err)
	}
	return t, nil
}

func (s *Service) aggregate(ctx context.Context, ids []uint64, f report.Filter, groups ...GroupKey) ([]AggRow, error) {
	return s.repo.Aggregate(ctx, AggQuery{
		RunnerIDs: ids, From: f.From, To: f.To, ProjectIDs: f.ProjectIDs,
		Statuses: f.Statuses, Branches: f.Branches, Names: f.Names,
		GroupBy: groups, Bucket: f.Bucket,
	})
}

// Runner reports on one runner the actor is a team member of.
func (s *Service) Runner(ctx context.Context, actorID, runnerID uint64, f report.Filter) (RunnerReport, error) {
	if err := s.access.RequireRunner(ctx, actorID, runnerID, team.RoleMember); err != nil {
		return RunnerReport{}, err
	}
	meta, err := s.repo.LoadRunnerMeta(ctx, []uint64{runnerID})
	if err != nil {
		return RunnerReport{}, err
	}
	m, ok := meta[runnerID]
	if !ok {
		return RunnerReport{}, apperr.Wrap(apperr.ErrNotFound, "runner not found", nil)
	}
	f.RunnerIDs = []uint64{runnerID}
	ids, err := s.scope.ScopeRunners(ctx, actorID, f)
	if err != nil {
		return RunnerReport{}, err
	}
	rows, err := s.aggregate(ctx, ids, f, GroupBucket)
	if err != nil {
		return RunnerReport{}, err
	}
	return RunnerReport{
		Runner: m.Runner, Totals: FoldStats(rows),
		Series: FoldSeries(rows, f.From, f.To, f.Bucket),
	}, nil
}

// Team reports on one team the actor is a member of.
func (s *Service) Team(ctx context.Context, actorID, teamID uint64, f report.Filter) (TeamReport, error) {
	if err := s.access.Require(ctx, actorID, teamID, team.RoleMember); err != nil {
		return TeamReport{}, err
	}
	t, err := s.repo.GetTeam(ctx, teamID)
	if err != nil {
		return TeamReport{}, err
	}
	f.TeamIDs = []uint64{teamID}
	ids, err := s.scope.ScopeRunners(ctx, actorID, f)
	if err != nil {
		return TeamReport{}, err
	}
	rows, err := s.aggregate(ctx, ids, f, GroupRunner, GroupBucket)
	if err != nil {
		return TeamReport{}, err
	}
	by, err := s.byRunner(ctx, rows)
	if err != nil {
		return TeamReport{}, err
	}
	return TeamReport{
		Team: t, Totals: FoldStats(rows),
		Series: FoldSeries(rows, f.From, f.To, f.Bucket), ByRunner: by,
	}, nil
}

// Project reports on one project with a job on a runner the actor can see.
func (s *Service) Project(ctx context.Context, actorID, projectID uint64, f report.Filter) (ProjectReport, error) {
	p, err := s.projects.Get(ctx, actorID, projectID)
	if err != nil {
		return ProjectReport{}, err
	}
	f.ProjectIDs = []uint64{projectID}
	ids, err := s.scope.ScopeRunners(ctx, actorID, f)
	if err != nil {
		return ProjectReport{}, err
	}
	rows, err := s.aggregate(ctx, ids, f, GroupRunner, GroupBucket)
	if err != nil {
		return ProjectReport{}, err
	}
	by, err := s.byRunner(ctx, rows)
	if err != nil {
		return ProjectReport{}, err
	}
	return ProjectReport{
		Project: p, Totals: FoldStats(rows),
		Series: FoldSeries(rows, f.From, f.To, f.Bucket), ByRunner: by,
	}, nil
}

func runnerKey(id uint64) string { return strconv.FormatUint(id, 10) }

func (s *Service) byRunner(ctx context.Context, rows []AggRow) ([]Breakdown, error) {
	stats := FoldBy(rows, func(r AggRow) []string { return []string{runnerKey(r.RunnerID)} })
	ids := make([]uint64, 0, len(stats))
	for k := range stats {
		id, _ := strconv.ParseUint(k, 10, 64)
		ids = append(ids, id)
	}
	meta, err := s.repo.LoadRunnerMeta(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Breakdown, 0, len(ids))
	for _, id := range ids {
		label := meta[id].Runner.Description
		if label == "" {
			label = fmt.Sprintf("runner #%d", meta[id].Runner.GitlabRunnerID)
		}
		out = append(out, Breakdown{Key: runnerKey(id), ID: id, Label: label, Stats: stats[runnerKey(id)]})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Stats.JobCount != out[j].Stats.JobCount {
			return out[i].Stats.JobCount > out[j].Stats.JobCount
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Tags groups the jobs in scope by runner tag; a job counts under each tag
// of its runner.
func (s *Service) Tags(ctx context.Context, actorID uint64, f report.Filter) (TagsReport, error) {
	ids, err := s.scope.ScopeRunners(ctx, actorID, f)
	if err != nil {
		return TagsReport{}, err
	}
	rows, err := s.aggregate(ctx, ids, f, GroupRunner)
	if err != nil {
		return TagsReport{}, err
	}
	meta, err := s.repo.LoadRunnerMeta(ctx, ids)
	if err != nil {
		return TagsReport{}, err
	}
	stats := FoldBy(rows, func(r AggRow) []string {
		if tags := meta[r.RunnerID].Tags; len(tags) > 0 {
			return tags
		}
		return []string{Untagged}
	})
	out := make([]Breakdown, 0, len(stats))
	for k, st := range stats {
		out = append(out, Breakdown{Key: k, Label: k, Stats: st})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Stats.JobCount != out[j].Stats.JobCount {
			return out[i].Stats.JobCount > out[j].Stats.JobCount
		}
		return out[i].Key < out[j].Key
	})
	return TagsReport{ByTag: out}, nil
}

// Summary reports overall totals across the filter scope.
func (s *Service) Summary(ctx context.Context, actorID uint64, f report.Filter) (SummaryReport, error) {
	ids, err := s.scope.ScopeRunners(ctx, actorID, f)
	if err != nil {
		return SummaryReport{}, err
	}
	rows, err := s.aggregate(ctx, ids, f, GroupBucket)
	if err != nil {
		return SummaryReport{}, err
	}
	totals := FoldStats(rows)
	return SummaryReport{
		RunnerCount: len(ids), Totals: totals,
		Series:   FoldSeries(rows, f.From, f.To, f.Bucket),
		ByStatus: totals.StatusCounts,
	}, nil
}
