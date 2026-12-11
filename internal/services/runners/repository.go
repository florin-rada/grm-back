// Package runners implements team-scoped runner registration, listing and
// updates (ADR-0007).
package runners

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/runner"
)

// TeamRef is a team a runner is assigned to.
type TeamRef struct {
	ID       uint64 `json:"id"`
	Name     string `json:"name"`
	IsShared bool   `json:"is_shared"`
}

// RunnerView is a runner with the teams it is assigned to.
type RunnerView struct {
	runner.Runner
	Teams []TeamRef `json:"teams"`
}

// ListFilter narrows List.
type ListFilter struct {
	TeamID uint64
	Tag    string
	Status string
	Online *bool
}

// Repository persists runners.
type Repository struct{ db *gorm.DB }

// NewRepository returns a Repository on the public database.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

func notFound(msg string) error { return apperr.Wrap(apperr.ErrNotFound, msg, nil) }

func loadTags(db *gorm.DB, ids []uint64) (map[uint64][]string, error) {
	out := make(map[uint64][]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var tags []runner.Tag
	if err := db.Where("runner_id IN ?", ids).Order("lower(tag), tag").Find(&tags).Error; err != nil {
		return nil, err
	}
	for _, t := range tags {
		out[t.RunnerID] = append(out[t.RunnerID], t.Tag)
	}
	return out, nil
}

// Get returns the runner with its tags; ErrNotFound if it doesn't exist.
func (r *Repository) Get(ctx context.Context, id uint64) (runner.Runner, error) {
	return getRunner(r.db.WithContext(ctx), "id = ?", id)
}

// FindByGitlabID returns the runner registered for the GitLab runner id.
func (r *Repository) FindByGitlabID(ctx context.Context, instanceURL string, gid int64) (runner.Runner, error) {
	return getRunner(r.db.WithContext(ctx), "instance_url = ? AND gitlab_runner_id = ?", instanceURL, gid)
}

func getRunner(db *gorm.DB, cond string, args ...any) (runner.Runner, error) {
	var rn runner.Runner
	if err := db.Where(cond, args...).Take(&rn).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return rn, notFound("runner not found")
		}
		return rn, err
	}
	tags, err := loadTags(db, []uint64{rn.ID})
	if err != nil {
		return rn, err
	}
	rn.Tags = tags[rn.ID]
	if rn.Tags == nil {
		rn.Tags = []string{}
	}
	return rn, nil
}

type teamRow struct {
	RunnerID uint64
	ID       uint64
	Name     string
	IsShared bool
}

// List returns a page of the runners among ids that match the filter, ordered
// by id, with the total. ids is the caller's visible set; an empty set yields
// nothing.
func (r *Repository) List(ctx context.Context, ids []uint64, f ListFilter, p httpapi.Page) ([]RunnerView, int64, error) {
	if len(ids) == 0 {
		return []RunnerView{}, 0, nil
	}
	db := r.db.WithContext(ctx)
	q := db.Model(&runner.Runner{}).Where("runners.id IN ?", ids)
	if f.TeamID != 0 {
		q = q.Where("runners.id IN (SELECT runner_id FROM team_runners WHERE team_id = ?)", f.TeamID)
	}
	if f.Tag != "" {
		q = q.Where("runners.id IN (SELECT runner_id FROM runner_tags WHERE tag = ?)", f.Tag)
	}
	if f.Status != "" {
		q = q.Where("runners.status = ?", f.Status)
	}
	if f.Online != nil {
		q = q.Where("runners.online = ?", *f.Online)
	}
	var total int64
	if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []runner.Runner
	if err := q.Order("runners.id").Limit(p.PerPage).Offset(p.Offset()).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]RunnerView, len(rows))
	rids := make([]uint64, len(rows))
	idx := make(map[uint64]int, len(rows))
	for i, rn := range rows {
		out[i] = RunnerView{Runner: rn, Teams: []TeamRef{}}
		out[i].Tags = []string{}
		rids[i], idx[rn.ID] = rn.ID, i
	}
	if len(rids) == 0 {
		return out, total, nil
	}
	tags, err := loadTags(db, rids)
	if err != nil {
		return nil, 0, err
	}
	for id, ts := range tags {
		out[idx[id]].Tags = ts
	}
	var trs []teamRow
	if err := db.Table("team_runners tr").Joins("JOIN teams t ON t.id = tr.team_id").
		Select("tr.runner_id, t.id, t.name, tr.is_shared").
		Where("tr.runner_id IN ?", rids).Order("t.id").Scan(&trs).Error; err != nil {
		return nil, 0, err
	}
	for _, tr := range trs {
		i := idx[tr.RunnerID]
		out[i].Teams = append(out[i].Teams, TeamRef{ID: tr.ID, Name: tr.Name, IsShared: tr.IsShared})
	}
	return out, total, nil
}

// UpsertFromGitlab inserts the runner, or on a (instance_url,
// gitlab_runner_id) conflict updates its GitLab attributes only (never the
// sync user, registered_by or sync_active). It replaces runner_tags with
// rn.Tags and returns the stored row, locked by tx.
//
// Lock order (phase 04): team rows before runner rows. This upsert takes the
// runner row lock first (ON CONFLICT DO UPDATE locks the existing row), so for
// an existing runner it inverts that order against a concurrent AssignRunner
// and can deadlock (PostgreSQL SQLSTATE 40P01, detected and aborted by the
// server). For a new row the inversion is harmless (it is invisible until
// commit). The caller runs the tx with database.WithTxRetry, which re-runs it
// after a deadlock.
func (r *Repository) UpsertFromGitlab(ctx context.Context, tx *gorm.DB, rn runner.Runner) (runner.Runner, error) {
	tags := dedupe(rn.Tags)
	tx = tx.WithContext(ctx)
	rn.ID = 0
	err := tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "instance_url"}, {Name: "gitlab_runner_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"description", "active", "paused", "online", "status", "runner_type", "run_untagged",
			"gitlab_is_shared", "platform", "locked", "maximum_timeout", "contacted_at", "updated_at",
		}),
	}).Create(&rn).Error
	if err != nil {
		return rn, err
	}
	var stored runner.Runner
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("instance_url = ? AND gitlab_runner_id = ?", rn.InstanceURL, rn.GitlabRunnerID).Take(&stored).Error; err != nil {
		return rn, err
	}
	if err := replaceTags(tx, stored.ID, tags); err != nil {
		return rn, err
	}
	stored.Tags = tags
	return stored, nil
}

func dedupe(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, t := range in {
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func replaceTags(tx *gorm.DB, runnerID uint64, tags []string) error {
	if err := tx.Where("runner_id = ?", runnerID).Delete(&runner.Tag{}).Error; err != nil {
		return err
	}
	if len(tags) == 0 {
		return nil
	}
	rows := make([]runner.Tag, len(tags))
	for i, t := range tags {
		rows[i] = runner.Tag{RunnerID: runnerID, Tag: t}
	}
	return tx.Create(&rows).Error
}

// UpdateLocal saves the GitLab attributes and sync_active of rn and replaces
// its tags.
func (r *Repository) UpdateLocal(ctx context.Context, rn runner.Runner) error {
	return database.WithTx(ctx, r.db, func(tx *gorm.DB) error {
		res := tx.Model(&runner.Runner{}).Where("id = ?", rn.ID).Updates(map[string]any{
			"description": rn.Description, "active": rn.Active, "paused": rn.Paused, "online": rn.Online,
			"status": rn.Status, "runner_type": rn.RunnerType, "run_untagged": rn.RunUntagged,
			"gitlab_is_shared": rn.GitlabIsShared, "platform": rn.Platform, "locked": rn.Locked,
			"maximum_timeout": rn.MaximumTimeout, "contacted_at": rn.ContactedAt, "sync_active": rn.SyncActive,
		})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return notFound("runner not found")
		}
		return replaceTags(tx, rn.ID, dedupe(rn.Tags))
	})
}

// SetSyncUser sets (or with nil clears) the runner's sync user.
func (r *Repository) SetSyncUser(ctx context.Context, runnerID uint64, userID *uint64) error {
	res := r.db.WithContext(ctx).Model(&runner.Runner{}).Where("id = ?", runnerID).Update("sync_user_id", userID)
	if res.Error != nil {
		return res.Error
	}
	return nil
}

// RegisteredIDs maps GitLab runner ids to local runner ids for those already
// registered on the instance.
func (r *Repository) RegisteredIDs(ctx context.Context, instanceURL string, gids []int64) (map[int64]uint64, error) {
	out := map[int64]uint64{}
	if len(gids) == 0 {
		return out, nil
	}
	var rows []runner.Runner
	if err := r.db.WithContext(ctx).Select("id", "gitlab_runner_id").
		Where("instance_url = ? AND gitlab_runner_id IN ?", instanceURL, gids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, rn := range rows {
		out[rn.GitlabRunnerID] = rn.ID
	}
	return out, nil
}

// PersonalTeamID returns the id of the user's personal team.
func (r *Repository) PersonalTeamID(ctx context.Context, userID uint64) (uint64, error) {
	var ids []uint64
	err := r.db.WithContext(ctx).Table("teams").Where("owner_id = ? AND is_personal = ?", userID, true).
		Limit(1).Pluck("id", &ids).Error
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, notFound("personal team not found")
	}
	return ids[0], nil
}

// UserInRunnerTeams reports whether the user is a member of a team the runner
// is assigned to.
func (r *Repository) UserInRunnerTeams(ctx context.Context, runnerID, userID uint64) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Table("team_runners tr").
		Joins("JOIN team_members tm ON tm.team_id = tr.team_id").
		Where("tr.runner_id = ? AND tm.user_id = ?", runnerID, userID).Count(&n).Error
	return n > 0, err
}

// MemberTeamIDs returns the ids of the teams the user belongs to.
func (r *Repository) MemberTeamIDs(ctx context.Context, userID uint64) ([]uint64, error) {
	var ids []uint64
	err := r.db.WithContext(ctx).Table("team_members").Where("user_id = ?", userID).Pluck("team_id", &ids).Error
	return ids, err
}

// InTx runs fn in a transaction retried on deadlock; fn must have no side
// effects outside the transaction.
func (r *Repository) InTx(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return database.WithTxRetry(ctx, r.db, fn)
}
