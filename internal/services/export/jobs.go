package export

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/services/reports"
)

// DefaultMaxRows is the largest export served.
const DefaultMaxRows = 100000

// JobRow is one exported job.
type JobRow struct {
	ID                uint64     `json:"id"`
	GitlabJobID       int64      `json:"gitlab_job_id"`
	RunnerID          uint64     `json:"runner_id"`
	RunnerDescription string     `json:"runner_description"`
	ProjectPath       string     `json:"project"`
	GitlabPipelineID  *int64     `json:"gitlab_pipeline_id"`
	Name              string     `json:"name"`
	Stage             string     `json:"stage"`
	Status            string     `json:"status"`
	Branch            string     `json:"branch"`
	CreatedAt         time.Time  `json:"created_at"`
	StartedAt         *time.Time `json:"started_at"`
	FinishedAt        *time.Time `json:"finished_at"`
	Duration          float64    `json:"duration_seconds"`
	QueuedDuration    float64    `json:"queued_duration_seconds"`
	WebURL            string     `json:"web_url"`
}

// JobCSVHeader is the header row of the jobs CSV, in JobRow field order.
var JobCSVHeader = []string{"id", "gitlab_job_id", "runner_id", "runner_description", "project", "gitlab_pipeline_id", "name", "stage", "status", "branch", "created_at", "started_at", "finished_at", "duration_seconds", "queued_duration_seconds", "web_url"}

// Scoper resolves the runners a user may report on.
type Scoper interface {
	ScopeRunners(ctx context.Context, userID uint64, f report.Filter) ([]uint64, error)
}

// Service exports jobs.
type Service struct {
	scoper Scoper
	db     *gorm.DB
	// MaxRows is the largest export served (default DefaultMaxRows).
	MaxRows int64
}

// NewService returns a Service with the default row cap.
func NewService(s Scoper, db *gorm.DB) *Service {
	return &Service{scoper: s, db: db, MaxRows: DefaultMaxRows}
}

var _ Scoper = (*reports.Scoper)(nil)

// CheckCap returns a validation error when n rows exceed the cap.
func (s *Service) CheckCap(n int64) error {
	if n > s.MaxRows {
		return apperr.Validation(fmt.Sprintf("export exceeds %d rows; narrow the filter", s.MaxRows))
	}
	return nil
}

// CountJobs returns the number of jobs matching f and the runner scope used.
// An empty scope gives 0 without touching the database.
func (s *Service) CountJobs(ctx context.Context, actorID uint64, f report.Filter) (int64, []uint64, error) {
	scope, err := s.scoper.ScopeRunners(ctx, actorID, f)
	if err != nil {
		return 0, nil, err
	}
	if len(scope) == 0 {
		return 0, nil, nil
	}
	var n int64
	tx := reports.FilterJobs(s.db.WithContext(ctx).Model(&job.Job{}), scope, f)
	if err := tx.Count(&n).Error; err != nil {
		return 0, nil, fmt.Errorf("count export jobs: %w", err)
	}
	return n, scope, nil
}

// StreamJobs calls each for every job matching f in the scope, ordered by
// created_at, id. It stops on the first error from each and when ctx ends
// (returning ctx's error); the result set is always closed.
func (s *Service) StreamJobs(ctx context.Context, scope []uint64, f report.Filter, each func(JobRow) error) error {
	if len(scope) == 0 {
		return nil
	}
	tx := reports.FilterJobs(s.db.WithContext(ctx).Table("jobs").Select(
		"jobs.id, jobs.gitlab_job_id, jobs.runner_id, "+
			"COALESCE((SELECT r.description FROM runners r WHERE r.id = jobs.runner_id), '') AS runner_description, "+
			"COALESCE((SELECT p.path_with_namespace FROM projects p WHERE p.id = jobs.project_id), '') AS project_path, "+
			"(SELECT pl.gitlab_pipeline_id FROM pipelines pl WHERE pl.id = jobs.pipeline_id) AS gitlab_pipeline_id, "+
			"jobs.name, jobs.stage, jobs.status, jobs.branch, jobs.created_at, jobs.started_at, jobs.finished_at, "+
			"jobs.duration, jobs.queued_duration, jobs.web_url"),
		scope, f).Order("jobs.created_at, jobs.id").
		// Rows inserted after CountJobs must not push the export past the cap.
		Limit(int(s.MaxRows))
	rows, err := tx.Rows()
	if err != nil {
		return fmt.Errorf("stream jobs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var (
			r                 JobRow
			pipeID            sql.NullInt64
			created           time.Time
			started, finished sql.NullTime
		)
		if err := rows.Scan(&r.ID, &r.GitlabJobID, &r.RunnerID, &r.RunnerDescription, &r.ProjectPath, &pipeID,
			&r.Name, &r.Stage, &r.Status, &r.Branch, &created, &started, &finished,
			&r.Duration, &r.QueuedDuration, &r.WebURL); err != nil {
			return fmt.Errorf("scan job: %w", err)
		}
		r.CreatedAt = created.UTC()
		if pipeID.Valid {
			v := pipeID.Int64
			r.GitlabPipelineID = &v
		}
		if started.Valid {
			v := started.Time.UTC()
			r.StartedAt = &v
		}
		if finished.Valid {
			v := finished.Time.UTC()
			r.FinishedAt = &v
		}
		if err := each(r); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("stream jobs: %w", err)
	}
	return nil
}

// FormatTime renders t as RFC 3339 UTC; nil is an empty cell.
func FormatTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
