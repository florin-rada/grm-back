// Package teams implements team CRUD with role checks (ADR-0008).
package teams

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/services/users"
)

// TeamSummary is a team with the caller's role and counts.
type TeamSummary struct {
	Team        team.Team `json:"team"`
	Role        team.Role `json:"role"`
	MemberCount int64     `json:"member_count"`
	RunnerCount int64     `json:"runner_count"`
}

// Repository persists teams on the public database.
type Repository struct{ db *gorm.DB }

// NewRepository returns a Repository.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

func conflict(msg string) error { return apperr.Wrap(apperr.ErrConflict, msg, nil) }

// Create inserts the team and its owner membership in one transaction.
func (r *Repository) Create(ctx context.Context, actorID uint64, name, description string) (team.Team, error) {
	t := team.Team{Name: name, Description: description, OwnerID: actorID}
	err := database.WithTx(ctx, r.db, func(tx *gorm.DB) error {
		if err := tx.Create(&t).Error; err != nil {
			return err
		}
		return tx.Create(&team.Member{TeamID: t.ID, UserID: actorID, Role: team.RoleOwner}).Error
	})
	if users.IsDuplicateKey(err) {
		return team.Team{}, conflict("a team with this name already exists")
	}
	if err != nil {
		return team.Team{}, err
	}
	return t, r.db.WithContext(ctx).First(&t, t.ID).Error
}

const summarySelect = `t.*, tm.role AS role,
 (SELECT COUNT(*) FROM team_members m WHERE m.team_id = t.id) AS member_count,
 (SELECT COUNT(*) FROM team_runners tr WHERE tr.team_id = t.id) AS runner_count`

type summaryRow struct {
	team.Team
	Role        team.Role
	MemberCount int64
	RunnerCount int64
}

func (s summaryRow) summary() TeamSummary {
	return TeamSummary{Team: s.Team, Role: s.Role, MemberCount: s.MemberCount, RunnerCount: s.RunnerCount}
}

// ListForUser returns the user's teams, newest id first, and the total.
func (r *Repository) ListForUser(ctx context.Context, userID uint64, limit, offset int) ([]TeamSummary, int64, error) {
	var total int64
	base := r.db.WithContext(ctx).Table("teams t").
		Joins("JOIN team_members tm ON tm.team_id = t.id AND tm.user_id = ?", userID).
		Session(&gorm.Session{}) // safe to reuse for Count and Scan
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []summaryRow
	err := base.Select(summarySelect).Order("t.id DESC").Limit(limit).Offset(offset).Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	out := make([]TeamSummary, len(rows))
	for i, row := range rows {
		out[i] = row.summary()
	}
	return out, total, nil
}

// Get returns the team as seen by the user; ErrNotFound for non-members.
func (r *Repository) Get(ctx context.Context, userID, teamID uint64) (TeamSummary, error) {
	var rows []summaryRow
	err := r.db.WithContext(ctx).Table("teams t").
		Joins("JOIN team_members tm ON tm.team_id = t.id AND tm.user_id = ?", userID).
		Select(summarySelect).Where("t.id = ?", teamID).Scan(&rows).Error
	if err != nil {
		return TeamSummary{}, err
	}
	if len(rows) == 0 {
		return TeamSummary{}, apperr.Wrap(apperr.ErrNotFound, "team not found", nil)
	}
	return rows[0].summary(), nil
}

// lockTeam locks the team row and the actor's membership row and verifies the
// actor holds at least min. Non-members get ErrNotFound.
func lockTeam(tx *gorm.DB, actorID, teamID uint64, min team.Role) (team.Team, error) {
	var t team.Team
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", teamID).Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return t, apperr.Wrap(apperr.ErrNotFound, "team not found", nil)
	}
	if err != nil {
		return t, err
	}
	var m team.Member
	err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("team_id = ? AND user_id = ?", teamID, actorID).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return t, apperr.Wrap(apperr.ErrNotFound, "team not found", nil)
	}
	if err != nil {
		return t, err
	}
	if !m.Role.AtLeast(min) {
		return t, apperr.Wrap(apperr.ErrForbidden, "insufficient team role", nil)
	}
	return t, nil
}

// Update renames the team under lock; personal teams are refused.
func (r *Repository) Update(ctx context.Context, actorID, teamID uint64, name, description string) (team.Team, error) {
	var out team.Team
	err := database.WithTx(ctx, r.db, func(tx *gorm.DB) error {
		t, err := lockTeam(tx, actorID, teamID, team.RoleAdmin)
		if err != nil {
			return err
		}
		if t.IsPersonal {
			return conflict("a personal team cannot be changed")
		}
		if err := tx.Model(&team.Team{}).Where("id = ?", teamID).
			Updates(map[string]any{"name": name, "description": description}).Error; err != nil {
			return err
		}
		return tx.First(&out, teamID).Error
	})
	if users.IsDuplicateKey(err) {
		return team.Team{}, conflict("a team with this name already exists")
	}
	return out, err
}

// Delete removes the team under lock, then the runners it leaves without a team.
func (r *Repository) Delete(ctx context.Context, actorID, teamID uint64) error {
	return database.WithTx(ctx, r.db, func(tx *gorm.DB) error {
		t, err := lockTeam(tx, actorID, teamID, team.RoleOwner)
		if err != nil {
			return err
		}
		if t.IsPersonal {
			return conflict("a personal team cannot be deleted")
		}
		// The team row is locked, and every writer of this team's assignments
		// locks it first, so this list is stable.
		var runnerIDs []uint64
		if err := tx.Table("team_runners").Where("team_id = ?", teamID).Order("runner_id").Pluck("runner_id", &runnerIDs).Error; err != nil {
			return err
		}
		// Lock order (all of phase 04): team rows, then runner rows by
		// ascending id. Assigning a runner elsewhere locks the runner row too,
		// so it cannot slip in between the orphan check and the delete.
		if len(runnerIDs) > 0 {
			var locked []uint64
			if err := tx.Table("runners").Where("id IN ?", runnerIDs).Order("id").
				Clauses(clause.Locking{Strength: "UPDATE"}).Pluck("id", &locked).Error; err != nil {
				return err
			}
		}
		if err := tx.Delete(&team.Team{}, teamID).Error; err != nil { // cascades members and assignments
			return err
		}
		if len(runnerIDs) == 0 {
			return nil
		}
		// Locking read: sees the latest committed assignments, not the
		// transaction's snapshot.
		var stillAssigned []uint64
		if err := tx.Table("team_runners").Where("runner_id IN ?", runnerIDs).
			Clauses(clause.Locking{Strength: "SHARE"}).Distinct().Pluck("runner_id", &stillAssigned).Error; err != nil {
			return err
		}
		keep := make(map[uint64]bool, len(stillAssigned))
		for _, id := range stillAssigned {
			keep[id] = true
		}
		var orphans []uint64
		for _, id := range runnerIDs {
			if !keep[id] {
				orphans = append(orphans, id)
			}
		}
		if len(orphans) == 0 {
			return nil
		}
		return tx.Exec("DELETE FROM runners WHERE id IN ?", orphans).Error
	})
}
