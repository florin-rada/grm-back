// Package syncer synchronizes runners, jobs, pipelines and projects from
// GitLab (ADR-0014).
package syncer

import (
	"context"
	"fmt"
	"sort"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/pipeline"
	"github.com/florin-rada/grm-back/internal/models/project"
	"github.com/florin-rada/grm-back/internal/models/runner"
)

// chunkSize is the number of rows per INSERT and ids per IN list.
const chunkSize = 500

// RunnerToSync is a runner with sync_active = 1; SyncUserID may be nil.
type RunnerToSync struct{ runner.Runner }

// OpenJob is a stored job that is not finished yet.
type OpenJob struct {
	JobID           uint64
	GitlabJobID     int64
	GitlabProjectID int64
}

// PipelineWithProject is a pipeline and the GitLab id of its project.
type PipelineWithProject struct {
	pipeline.Pipeline
	GitlabProjectID int64
}

// JobWithRefs is a job and the GitLab ids of its project and pipeline. A zero
// id means the job has none.
type JobWithRefs struct {
	job.Job
	GitlabProjectID, GitlabPipelineID int64
}

// Batch is what one runner's sync run writes.
type Batch struct {
	Runner    runner.Runner // updated attributes + Tags + LastJobID + LastSyncedAt
	Projects  []project.Project
	Pipelines []PipelineWithProject
	Jobs      []JobWithRefs
}

// Repository persists synchronized data.
type Repository struct{ db *gorm.DB }

// NewRepository returns a Repository on the public database.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

// RunnersToSync returns the runners with sync_active = 1, ordered by id.
func (r *Repository) RunnersToSync(ctx context.Context) ([]RunnerToSync, error) {
	var rows []runner.Runner
	if err := r.db.WithContext(ctx).Where("sync_active = ?", true).Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]RunnerToSync, len(rows))
	for i, rn := range rows {
		out[i] = RunnerToSync{Runner: rn}
	}
	return out, nil
}

// OpenJobs returns up to limit of the runner's jobs whose status is open,
// oldest first, with the GitLab id of their project. Jobs without a project
// are left out, as they can't be fetched.
func (r *Repository) OpenJobs(ctx context.Context, runnerID uint64, limit int) ([]OpenJob, error) {
	if limit <= 0 { // GORM: Limit(0) returns nothing and a negative limit none
		return []OpenJob{}, nil
	}
	var out []OpenJob
	err := r.db.WithContext(ctx).Table("jobs j").
		Joins("JOIN projects p ON p.id = j.project_id").
		Select("j.id AS job_id, j.gitlab_job_id, p.gitlab_project_id").
		Where("j.runner_id = ? AND j.status IN ?", runnerID, job.OpenStatuses).
		Order("j.created_at ASC, j.id ASC").Limit(limit).Scan(&out).Error
	return out, err
}

// UnknownPipelineIDs returns the GitLab pipeline ids among gids that are not
// stored for the instance, without duplicates, in ascending order.
func (r *Repository) UnknownPipelineIDs(ctx context.Context, instanceURL string, gids []int64) ([]int64, error) {
	uniq := uniqueSorted(gids)
	known := make(map[int64]bool, len(uniq))
	for _, c := range chunks(uniq) {
		var found []int64
		if err := r.db.WithContext(ctx).Model(&pipeline.Pipeline{}).
			Where("instance_url = ? AND gitlab_pipeline_id IN ?", instanceURL, c).
			Pluck("gitlab_pipeline_id", &found).Error; err != nil {
			return nil, err
		}
		for _, g := range found {
			known[g] = true
		}
	}
	out := make([]int64, 0, len(uniq))
	for _, g := range uniq {
		if !known[g] {
			out = append(out, g)
		}
	}
	return out, nil
}

// SaveBatch writes the batch in one transaction, retried after deadlocks. It
// upserts projects, pipelines and jobs (never touching id or created_at of
// existing rows except where GitLab owns it), updates the runner's GitLab
// attributes, last_job_id and last_synced_at, and replaces its tags.
func (r *Repository) SaveBatch(ctx context.Context, b Batch) error {
	return database.WithTxRetry(ctx, r.db, func(tx *gorm.DB) error {
		return saveBatch(tx.WithContext(ctx), b)
	})
}

func saveBatch(tx *gorm.DB, b Batch) error {
	inst := b.Runner.InstanceURL

	projects := dedupeLast(b.Projects, func(p project.Project) int64 { return p.GitlabProjectID })
	for i := range projects {
		projects[i].ID, projects[i].InstanceURL = 0, inst
	}
	// PostgreSQL needs an explicit conflict target for DO UPDATE; each target is the
	// table's natural unique key, see migration 000001.
	if err := insertChunks(tx, projects, clause.OnConflict{
		Columns:   cols("instance_url", "gitlab_project_id"),
		DoUpdates: clause.AssignmentColumns([]string{"name", "path_with_namespace", "web_url"}),
	}); err != nil {
		return err
	}
	projectIDs, err := idMap(tx, "projects", "gitlab_project_id", inst, gidsOf(projects, func(p project.Project) int64 { return p.GitlabProjectID }))
	if err != nil {
		return err
	}

	pipes := dedupeLast(b.Pipelines, func(p PipelineWithProject) int64 { return p.GitlabPipelineID })
	pipeRows := make([]pipeline.Pipeline, len(pipes))
	for i, p := range pipes {
		row := p.Pipeline
		row.ID, row.InstanceURL = 0, inst
		row.ProjectID = lookup(projectIDs, p.GitlabProjectID)
		pipeRows[i] = row
	}
	if err := insertChunks(tx, pipeRows, clause.OnConflict{
		Columns: cols("instance_url", "gitlab_pipeline_id"),
		// A pipeline embedded in a job has no iid, web_url or timestamps;
		// those must not wipe the full details stored earlier.
		DoUpdates: append(clause.AssignmentColumns([]string{"ref", "status"}),
			append(keepIfNull("pipelines", "project_id", "created_at", "updated_at"),
				keepIfEmpty("pipelines", "iid", "0"), keepIfEmpty("pipelines", "web_url", "''"))...),
	}); err != nil {
		return err
	}
	pipelineIDs, err := idMap(tx, "pipelines", "gitlab_pipeline_id", inst, gidsOf(pipeRows, func(p pipeline.Pipeline) int64 { return p.GitlabPipelineID }))
	if err != nil {
		return err
	}

	jobs := dedupeLast(b.Jobs, func(j JobWithRefs) int64 { return j.GitlabJobID })
	jobRows := make([]job.Job, len(jobs))
	for i, j := range jobs {
		row := j.Job
		row.ID, row.RunnerID = 0, b.Runner.ID
		row.ProjectID = lookup(projectIDs, j.GitlabProjectID)
		row.PipelineID = lookup(pipelineIDs, j.GitlabPipelineID)
		jobRows[i] = row
	}
	if err := insertChunks(tx, jobRows, clause.OnConflict{
		Columns: cols("runner_id", "gitlab_job_id"),
		DoUpdates: append(clause.AssignmentColumns([]string{"name", "stage", "status", "branch", "web_url",
			"created_at", "started_at", "finished_at", "duration", "queued_duration"}),
			keepIfNull("jobs", "project_id", "pipeline_id")...),
	}); err != nil {
		return err
	}

	rn := b.Runner
	upd := map[string]any{
		"description": rn.Description, "active": rn.Active, "paused": rn.Paused, "online": rn.Online,
		"status": rn.Status, "runner_type": rn.RunnerType, "run_untagged": rn.RunUntagged,
		"gitlab_is_shared": rn.GitlabIsShared, "platform": rn.Platform, "locked": rn.Locked,
		"maximum_timeout": rn.MaximumTimeout, "contacted_at": rn.ContactedAt, "max_concurrent": rn.MaxConcurrent,
		"last_synced_at": rn.LastSyncedAt,
	}
	if rn.LastJobID != nil {
		upd["last_job_id"] = *rn.LastJobID
	}
	if rn.LastSyncedAt == nil {
		upd["last_synced_at"] = time.Now().UTC().Truncate(time.Millisecond)
	}
	if err := tx.Model(&runner.Runner{}).Where("id = ?", rn.ID).Updates(upd).Error; err != nil {
		return err
	}
	return replaceTags(tx, rn.ID, rn.Tags)
}

// cols builds a conflict target.
func cols(names ...string) []clause.Column {
	out := make([]clause.Column, len(names))
	for i, n := range names {
		out[i] = clause.Column{Name: n}
	}
	return out
}

// keepIfNull assigns col from the inserted row (EXCLUDED), keeping the stored
// value when the inserted one is NULL. The stored column is qualified with the
// table name: inside ON CONFLICT DO UPDATE a bare name is ambiguous between
// the target row and EXCLUDED.
func keepIfNull(table string, columns ...string) []clause.Assignment {
	out := make([]clause.Assignment, len(columns))
	for i, c := range columns {
		out[i] = clause.Assignment{
			Column: clause.Column{Name: c},
			Value:  gorm.Expr(fmt.Sprintf(`COALESCE(EXCLUDED."%[2]s", "%[1]s"."%[2]s")`, table, c)),
		}
	}
	return out
}

// keepIfEmpty assigns col from the inserted row, keeping the stored value when
// the inserted one equals empty (an SQL literal such as 0 or the empty string).
func keepIfEmpty(table, col, empty string) clause.Assignment {
	return clause.Assignment{
		Column: clause.Column{Name: col},
		Value:  gorm.Expr(fmt.Sprintf(`COALESCE(NULLIF(EXCLUDED."%[2]s", %[3]s), "%[1]s"."%[2]s")`, table, col, empty)),
	}
}

func replaceTags(tx *gorm.DB, runnerID uint64, tags []string) error {
	if err := tx.Where("runner_id = ?", runnerID).Delete(&runner.Tag{}).Error; err != nil {
		return err
	}
	seen := make(map[string]bool, len(tags))
	var rows []runner.Tag
	for _, t := range tags {
		if t != "" && !seen[t] {
			seen[t] = true
			rows = append(rows, runner.Tag{RunnerID: runnerID, Tag: t})
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return tx.Create(&rows).Error
}

func insertChunks[T any](tx *gorm.DB, rows []T, oc clause.OnConflict) error {
	if len(rows) == 0 {
		return nil
	}
	return tx.Clauses(oc).CreateInBatches(rows, chunkSize).Error
}

// idMap returns gitlab id -> row id of the instance's rows among gids.
func idMap(tx *gorm.DB, table, gidCol, inst string, gids []int64) (map[int64]uint64, error) {
	out := make(map[int64]uint64, len(gids))
	type row struct {
		ID  uint64
		Gid int64
	}
	for _, c := range chunks(gids) {
		var rows []row
		if err := tx.Table(table).Select("id, "+gidCol+" AS gid").
			Where("instance_url = ? AND "+gidCol+" IN ?", inst, c).Scan(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[r.Gid] = r.ID
		}
	}
	return out, nil
}

// lookup returns a pointer to the id for gid, or nil when gid is 0 or unknown.
func lookup(m map[int64]uint64, gid int64) *uint64 {
	if gid == 0 {
		return nil
	}
	id, ok := m[gid]
	if !ok {
		return nil
	}
	return &id
}

// dedupeLast keeps the last item per key and sorts the result by key, so that
// concurrent transactions take their row locks in the same order.
func dedupeLast[T any](in []T, key func(T) int64) []T {
	last := make(map[int64]T, len(in))
	for _, v := range in {
		last[key(v)] = v
	}
	out := make([]T, 0, len(last))
	for _, v := range last {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return key(out[i]) < key(out[j]) })
	return out
}

func gidsOf[T any](in []T, key func(T) int64) []int64 {
	out := make([]int64, len(in))
	for i, v := range in {
		out[i] = key(v)
	}
	return out
}

func uniqueSorted(in []int64) []int64 {
	seen := make(map[int64]bool, len(in))
	out := make([]int64, 0, len(in))
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func chunks(in []int64) [][]int64 {
	var out [][]int64
	for len(in) > chunkSize {
		out = append(out, in[:chunkSize])
		in = in[chunkSize:]
	}
	if len(in) > 0 {
		out = append(out, in)
	}
	return out
}
