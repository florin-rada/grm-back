package teams

import (
	"context"
	"errors"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/offer"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
)

// OfferLookup returns the offer that applies to a user (offers.Repository).
type OfferLookup interface {
	ForUser(ctx context.Context, userID uint64) (offer.Offer, error)
}

// AssignOptions tunes AssignRunnerWith.
type AssignOptions struct {
	// SkipRunnerAccessCheck skips the requirement that the actor is a member
	// of some team the runner is already assigned to, but only while the
	// runner has no team at all. Runner registration sets it: the actor has
	// just proved GitLab access to a runner nobody here owns yet. A runner
	// that already has a team still needs membership in one of them, or any
	// GitLab user who can read an instance runner could attach it and read
	// its jobs.
	SkipRunnerAccessCheck bool
}

// TeamRunnerView is a runner as assigned to one team.
type TeamRunnerView struct {
	Runner     runner.Runner `json:"runner"`
	IsShared   bool          `json:"is_shared"`
	AssignedAt time.Time     `json:"assigned_at"`
}

func lockRunner(tx *gorm.DB, runnerID uint64) (runner.Runner, error) {
	var r runner.Runner
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", runnerID).Take(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return r, notFound("runner not found")
	}
	return r, err
}

// runnerAssignments reads the runner's assignments with a locking read. The
// runner row must already be locked by tx.
func runnerAssignments(tx *gorm.DB, runnerID uint64) ([]team.RunnerAssignment, error) {
	var a []team.RunnerAssignment
	err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("runner_id = ?", runnerID).Find(&a).Error
	return a, err
}

// userInRunnerTeams reports whether the user is a member of any of the
// runner's teams other than exceptTeam (0 for none). Locking read.
func userInRunnerTeams(tx *gorm.DB, runnerID, userID, exceptTeam uint64) (bool, error) {
	// Pluck instead of Count: PostgreSQL rejects FOR SHARE with aggregates.
	var teamIDs []uint64
	err := tx.Table("team_runners tr").
		Joins("JOIN team_members tm ON tm.team_id = tr.team_id").
		Where("tr.runner_id = ? AND tm.user_id = ? AND tr.team_id <> ?", runnerID, userID, exceptTeam).
		Clauses(clause.Locking{Strength: "SHARE"}).Pluck("tr.team_id", &teamIDs).Error
	return len(teamIDs) > 0, err
}

// AssignRunner assigns the runner to the team as actor (a team admin who is
// also a member of a team the runner belongs to). With tx == nil it runs in
// its own transaction, retried on deadlock. With a caller tx it runs inside
// it and neither commits nor retries; the caller owns both.
//
// The checks use locking reads (FOR SHARE) on team_runners/team_members. A
// PostgreSQL row lock taken as FOR SHARE and later upgraded (FOR UPDATE or a
// DELETE of the same row by another transaction waiting on us) can deadlock
// with a concurrent assignment or removal (SQLSTATE 40P01). That is expected
// and harmless when the transaction is retried, so a caller passing its own tx
// MUST run that tx with database.WithTxRetry (and keep it free of outside side
// effects).
func (s *Service) AssignRunner(ctx context.Context, tx *gorm.DB, actorID, teamID, runnerID uint64, shared bool) error {
	return s.AssignRunnerWith(ctx, tx, actorID, teamID, runnerID, shared, AssignOptions{})
}

// AssignRunnerWith is AssignRunner with options (see AssignOptions).
func (s *Service) AssignRunnerWith(ctx context.Context, tx *gorm.DB, actorID, teamID, runnerID uint64, shared bool, opts AssignOptions) error {
	return s.repo.InTx(ctx, tx, func(tx *gorm.DB) error {
		// Lock order (phase 04): team row, then runner row.
		t, err := lockTeam(tx, actorID, teamID, team.RoleAdmin)
		if err != nil {
			return err
		}
		if _, err := lockRunner(tx, runnerID); err != nil {
			return err
		}
		existing, err := runnerAssignments(tx, runnerID)
		if err != nil {
			return err
		}
		if !opts.SkipRunnerAccessCheck || len(existing) > 0 {
			ok, err := userInRunnerTeams(tx, runnerID, actorID, 0)
			if err != nil {
				return err
			}
			if !ok {
				return notFound("runner not found")
			}
		}
		for _, a := range existing {
			if a.TeamID == teamID {
				return conflict("runner is already assigned to this team")
			}
		}
		for _, a := range existing {
			if !a.IsShared {
				return conflict("runner is exclusive to another team")
			}
		}
		if !shared && len(existing) > 0 {
			return conflict("runner is shared with other teams; cannot assign exclusively")
		}
		o, err := s.offers.ForUser(ctx, t.OwnerID)
		if err != nil {
			return err
		}
		// Pluck instead of Count: PostgreSQL rejects FOR SHARE with aggregates.
		var assigned []uint64
		if err := tx.Table("team_runners").Where("team_id = ?", teamID).
			Clauses(clause.Locking{Strength: "SHARE"}).Pluck("runner_id", &assigned).Error; err != nil {
			return err
		}
		if len(assigned) >= o.MaxRunners {
			return apperr.Wrap(apperr.ErrConflict, "team runner limit reached ("+strconv.Itoa(o.MaxRunners)+")", nil)
		}
		err = tx.Create(&team.RunnerAssignment{TeamID: teamID, RunnerID: runnerID, IsShared: shared, AssignedBy: actorID}).Error
		if database.IsUniqueViolation(err) {
			return conflict("runner is already assigned to this team")
		}
		return err
	})
}

// SetRunnerSharing changes whether the runner is shared (admin). Making it
// exclusive requires that no other team holds it.
func (s *Service) SetRunnerSharing(ctx context.Context, actorID, teamID, runnerID uint64, shared bool) error {
	return s.repo.InTx(ctx, nil, func(tx *gorm.DB) error {
		if _, err := lockTeam(tx, actorID, teamID, team.RoleAdmin); err != nil {
			return err
		}
		if _, err := lockRunner(tx, runnerID); err != nil {
			return err
		}
		existing, err := runnerAssignments(tx, runnerID)
		if err != nil {
			return err
		}
		found := false
		for _, a := range existing {
			if a.TeamID == teamID {
				found = true
			}
		}
		if !found {
			return notFound("runner is not assigned to this team")
		}
		if !shared && len(existing) > 1 {
			return conflict("runner is shared with other teams; cannot make it exclusive")
		}
		return tx.Model(&team.RunnerAssignment{}).Where("team_id = ? AND runner_id = ?", teamID, runnerID).
			Update("is_shared", shared).Error
	})
}

// UnassignRunner removes the runner from the team (admin). When no team is
// left the runner itself is deleted, with its jobs and tags (cascade).
func (s *Service) UnassignRunner(ctx context.Context, actorID, teamID, runnerID uint64) (bool, error) {
	deleted := false
	err := s.repo.InTx(ctx, nil, func(tx *gorm.DB) error {
		deleted = false
		if _, err := lockTeam(tx, actorID, teamID, team.RoleAdmin); err != nil {
			return err
		}
		r, err := lockRunner(tx, runnerID)
		if err != nil {
			return err
		}
		res := tx.Where("team_id = ? AND runner_id = ?", teamID, runnerID).Delete(&team.RunnerAssignment{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return notFound("runner is not assigned to this team")
		}
		remaining, err := runnerAssignments(tx, runnerID)
		if err != nil {
			return err
		}
		if len(remaining) == 0 {
			deleted = true
			return tx.Exec("DELETE FROM runners WHERE id = ?", runnerID).Error
		}
		if r.SyncUserID == nil {
			return nil
		}
		still, err := userInRunnerTeams(tx, runnerID, *r.SyncUserID, 0)
		if err != nil || still {
			return err
		}
		return tx.Exec("UPDATE runners SET sync_user_id = NULL WHERE id = ?", runnerID).Error
	})
	if err != nil {
		return false, err
	}
	return deleted, nil
}

// ListTeamRunners lists the team's runners to any member.
func (s *Service) ListTeamRunners(ctx context.Context, actorID, teamID uint64, p httpapi.Page) ([]TeamRunnerView, int64, error) {
	if err := s.access.Require(ctx, actorID, teamID, team.RoleMember); err != nil {
		return nil, 0, err
	}
	return s.repo.ListRunners(ctx, teamID, p.PerPage, p.Offset())
}

type runnerRow struct {
	runner.Runner
	IsShared   bool
	AssignedAt time.Time
}

// ListRunners returns a page of the team's runners ordered by runner id, with
// their tags, and the total.
func (r *Repository) ListRunners(ctx context.Context, teamID uint64, limit, offset int) ([]TeamRunnerView, int64, error) {
	base := r.db.WithContext(ctx).Table("team_runners tr").
		Joins("JOIN runners ON runners.id = tr.runner_id").Where("tr.team_id = ?", teamID).
		Session(&gorm.Session{})
	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []runnerRow
	if err := base.Select("runners.*, tr.is_shared, tr.assigned_at").
		Order("runners.id").Limit(limit).Offset(offset).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]TeamRunnerView, len(rows))
	ids := make([]uint64, len(rows))
	idx := make(map[uint64]int, len(rows))
	for i, row := range rows {
		row.Tags = []string{}
		out[i] = TeamRunnerView{Runner: row.Runner, IsShared: row.IsShared, AssignedAt: row.AssignedAt}
		ids[i], idx[row.ID] = row.ID, i
	}
	if len(ids) == 0 {
		return out, total, nil
	}
	var tags []runner.Tag
	if err := r.db.WithContext(ctx).Where("runner_id IN ?", ids).Order("lower(tag), tag").Find(&tags).Error; err != nil {
		return nil, 0, err
	}
	for _, tg := range tags {
		i := idx[tg.RunnerID]
		out[i].Runner.Tags = append(out[i].Runner.Tags, tg.Tag)
	}
	return out, total, nil
}
