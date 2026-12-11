package reports

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/models/runner"
)

// Repository reads the data reports are built from.
type Repository struct{ db *gorm.DB }

// NewRepository returns a Repository on the public database.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

// GroupKey is a dimension an aggregate can be grouped by (status is always
// included).
type GroupKey int

const (
	GroupRunner GroupKey = iota
	GroupProject
	GroupBucket
)

// AggQuery describes one aggregate. The window is [From, To) on created_at.
type AggQuery struct {
	RunnerIDs  []uint64
	From, To   time.Time
	ProjectIDs []uint64
	Statuses   []string
	Branches   []string
	Names      []string
	GroupBy    []GroupKey
	Bucket     report.Bucket
}

// AggRow is one group of an aggregate. Unused group columns are zero.
type AggRow struct {
	RunnerID         uint64
	ProjectID        uint64
	BucketStart      time.Time
	Status           string
	JobCount         int64
	DurationSeconds  float64
	DurationJobCount int64 // COUNT(duration > 0)
}

// bucketExpr returns the start of the bucket containing created_at, as a
// timestamp without time zone holding the UTC wall-clock time. date_trunc('week')
// starts weeks on Monday, like report.Bucket.Truncate.
func bucketExpr(b report.Bucket) string {
	unit := "day"
	switch b {
	case report.BucketHour:
		unit = "hour"
	case report.BucketWeek:
		unit = "week"
	case report.BucketMonth:
		unit = "month"
	}
	return "date_trunc('" + unit + "', created_at AT TIME ZONE 'UTC')"
}

type aggScan struct {
	RunnerID         uint64
	ProjectID        sql.NullInt64
	BucketStart      sql.NullTime
	Status           string
	JobCount         int64
	DurationSeconds  float64
	DurationJobCount int64
}

// filterJobs applies the shared report filters: runner scope, the created_at
// window [from, to) and the optional project/status/branch/name lists.
func filterJobs(tx *gorm.DB, runnerIDs []uint64, from, to time.Time, projectIDs []uint64, statuses, branches, names []string) *gorm.DB {
	tx = tx.Where("runner_id IN ?", runnerIDs).
		Where("created_at >= ? AND created_at < ?", from.UTC(), to.UTC())
	if len(projectIDs) > 0 {
		tx = tx.Where("project_id IN ?", projectIDs)
	}
	if len(statuses) > 0 {
		tx = tx.Where("status IN ?", statuses)
	}
	if len(branches) > 0 {
		tx = tx.Where("branch IN ?", branches)
	}
	if len(names) > 0 {
		tx = tx.Where("name IN ?", names)
	}
	return tx
}

// FilterJobs applies the shared report job filter (runner scope, the
// created_at window [from, to) and the project, status, branch and name lists)
// to tx. Column names are unqualified, so tx must select from jobs alone.
// runnerIDs must not be empty.
func FilterJobs(tx *gorm.DB, runnerIDs []uint64, f report.Filter) *gorm.DB {
	return filterJobs(tx, runnerIDs, f.From, f.To, f.ProjectIDs, f.Statuses, f.Branches, f.Names)
}

// TopJobsWeighted returns the jobs of the runners in rates ordered by
// duration x rate descending (ties: id descending), at most limit. rates maps
// runner id to its per-minute rate; the caller calls it once per currency.
// Empty rates give nil without a query.
func (r *Repository) TopJobsWeighted(ctx context.Context, rates map[uint64]decimal.Decimal, f report.Filter, limit int) ([]job.Job, error) {
	if len(rates) == 0 {
		return nil, nil
	}
	ids := make([]uint64, 0, len(rates))
	for id := range rates {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var sb strings.Builder
	// The explicit casts matter: PostgreSQL types a bare parameter in a CASE
	// from the other branches (the integer 0 of ELSE), and a decimal string
	// cannot be bound as an integer.
	sb.WriteString("duration * CASE runner_id")
	vars := make([]any, 0, 2*len(ids))
	for _, id := range ids {
		sb.WriteString(" WHEN ?::bigint THEN ?::numeric")
		vars = append(vars, id, rates[id].String())
	}
	// Through Clauses, as one expression: Order() ignores a clause.OrderBy
	// value in older GORM, and a second Order() would replace an Expression
	// OrderBy. Either way the CASE would be silently dropped.
	sb.WriteString(" ELSE 0 END DESC, id DESC")
	tx := filterJobs(r.db.WithContext(ctx).Model(&job.Job{}), ids, f.From, f.To,
		f.ProjectIDs, f.Statuses, f.Branches, f.Names).
		Clauses(clause.OrderBy{Expression: clause.Expr{SQL: sb.String(), Vars: vars}}).
		Limit(limit)
	var jobs []job.Job
	if err := tx.Find(&jobs).Error; err != nil {
		return nil, fmt.Errorf("top jobs: %w", err)
	}
	return jobs, nil
}

// Aggregate runs the grouped query. An empty RunnerIDs scope returns nil
// without touching the database.
func (r *Repository) Aggregate(ctx context.Context, q AggQuery) ([]AggRow, error) {
	if len(q.RunnerIDs) == 0 {
		return nil, nil
	}
	cols := []string{}
	groups := []string{}
	var byRunner, byProject, byBucket bool
	for _, g := range q.GroupBy {
		switch g {
		case GroupRunner:
			byRunner = true
		case GroupProject:
			byProject = true
		case GroupBucket:
			byBucket = true
		}
	}
	if byRunner {
		cols = append(cols, "runner_id")
		groups = append(groups, "runner_id")
	}
	if byProject {
		cols = append(cols, "project_id")
		groups = append(groups, "project_id")
	}
	if byBucket {
		cols = append(cols, bucketExpr(q.Bucket)+" AS bucket_start")
		groups = append(groups, "bucket_start")
	}
	cols = append(cols, "status", "COUNT(*) AS job_count",
		"COALESCE(SUM(duration), 0) AS duration_seconds",
		"COUNT(*) FILTER (WHERE duration > 0) AS duration_job_count")
	groups = append(groups, "status")

	tx := filterJobs(r.db.WithContext(ctx).Table("jobs").Select(strings.Join(cols, ", ")),
		q.RunnerIDs, q.From, q.To, q.ProjectIDs, q.Statuses, q.Branches, q.Names)
	var scans []aggScan
	if err := tx.Group(strings.Join(groups, ", ")).Scan(&scans).Error; err != nil {
		return nil, fmt.Errorf("aggregate jobs: %w", err)
	}
	rows := make([]AggRow, 0, len(scans))
	for _, s := range scans {
		row := AggRow{
			RunnerID: s.RunnerID, Status: s.Status, JobCount: s.JobCount,
			DurationSeconds: s.DurationSeconds, DurationJobCount: s.DurationJobCount,
		}
		if s.ProjectID.Valid {
			row.ProjectID = uint64(s.ProjectID.Int64)
		}
		if s.BucketStart.Valid {
			row.BucketStart = s.BucketStart.Time.UTC()
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// RunnerMeta is a runner with its team ids and tags.
type RunnerMeta struct {
	Runner  runner.Runner
	TeamIDs []uint64
	Tags    []string
}

// LoadRunnerMeta loads the runners with their team ids and tags (both sorted).
// Ids that don't exist are absent from the result.
func (r *Repository) LoadRunnerMeta(ctx context.Context, ids []uint64) (map[uint64]RunnerMeta, error) {
	out := map[uint64]RunnerMeta{}
	if len(ids) == 0 {
		return out, nil
	}
	db := r.db.WithContext(ctx)
	var runners []runner.Runner
	if err := db.Where("id IN ?", ids).Find(&runners).Error; err != nil {
		return nil, fmt.Errorf("load runners: %w", err)
	}
	for _, rn := range runners {
		out[rn.ID] = RunnerMeta{Runner: rn, TeamIDs: []uint64{}, Tags: []string{}}
	}
	var tags []runner.Tag
	if err := db.Where("runner_id IN ?", ids).Order("lower(tag) ASC, tag ASC").Find(&tags).Error; err != nil {
		return nil, fmt.Errorf("load runner tags: %w", err)
	}
	for _, t := range tags {
		if m, ok := out[t.RunnerID]; ok {
			m.Tags = append(m.Tags, t.Tag)
			out[t.RunnerID] = m
		}
	}
	var links []struct{ TeamID, RunnerID uint64 }
	if err := db.Table("team_runners").Select("team_id, runner_id").
		Where("runner_id IN ?", ids).Order("team_id ASC").Scan(&links).Error; err != nil {
		return nil, fmt.Errorf("load runner teams: %w", err)
	}
	for _, l := range links {
		if m, ok := out[l.RunnerID]; ok {
			m.TeamIDs = append(m.TeamIDs, l.TeamID)
			out[l.RunnerID] = m
		}
	}
	for id, m := range out {
		m.Runner.Tags = m.Tags
		out[id] = m
	}
	return out, nil
}

// RunnersWithAnyTag returns the subset of ids having at least one of tags,
// ascending. Empty ids or tags give nil without a query.
func (r *Repository) RunnersWithAnyTag(ctx context.Context, ids []uint64, tags []string) ([]uint64, error) {
	if len(ids) == 0 || len(tags) == 0 {
		return nil, nil
	}
	var out []uint64
	err := r.db.WithContext(ctx).Table("runner_tags").
		Where("runner_id IN ? AND tag IN ?", ids, tags).
		Distinct().Order("runner_id ASC").Pluck("runner_id", &out).Error
	if err != nil {
		return nil, fmt.Errorf("runners by tag: %w", err)
	}
	return out, nil
}

// TeamRunnerIDs returns the distinct runner ids assigned to any of the teams,
// ascending. Empty input gives nil without a query.
func (r *Repository) TeamRunnerIDs(ctx context.Context, teamIDs []uint64) ([]uint64, error) {
	if len(teamIDs) == 0 {
		return nil, nil
	}
	var out []uint64
	err := r.db.WithContext(ctx).Table("team_runners").
		Where("team_id IN ?", teamIDs).
		Distinct().Order("runner_id ASC").Pluck("runner_id", &out).Error
	if err != nil {
		return nil, fmt.Errorf("team runners: %w", err)
	}
	return out, nil
}
