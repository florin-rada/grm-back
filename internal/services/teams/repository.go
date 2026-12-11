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
	"github.com/florin-rada/grm-back/internal/models/user"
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
	if database.IsUniqueViolation(err) {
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
	t, _, err := lockTeamAs(tx, actorID, teamID, min)
	return t, err
}

// lockTeamAs is lockTeam that also returns the actor's locked role.
func lockTeamAs(tx *gorm.DB, actorID, teamID uint64, min team.Role) (team.Team, team.Role, error) {
	var t team.Team
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", teamID).Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return t, "", apperr.Wrap(apperr.ErrNotFound, "team not found", nil)
	}
	if err != nil {
		return t, "", err
	}
	var m team.Member
	err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("team_id = ? AND user_id = ?", teamID, actorID).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return t, "", apperr.Wrap(apperr.ErrNotFound, "team not found", nil)
	}
	if err != nil {
		return t, "", err
	}
	if !m.Role.AtLeast(min) {
		return t, "", apperr.Wrap(apperr.ErrForbidden, "insufficient team role", nil)
	}
	return t, m.Role, nil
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
	if database.IsUniqueViolation(err) {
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
			Clauses(clause.Locking{Strength: "SHARE"}).Pluck("runner_id", &stillAssigned).Error; err != nil { // no DISTINCT: not allowed with FOR SHARE; keep is a set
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

// MemberView is a team member joined with the user's profile.
type MemberView struct {
	UserID   uint64    `json:"user_id"`
	Email    string    `json:"email"`
	Username string    `json:"username"`
	FullName string    `json:"full_name"`
	Role     team.Role `json:"role"`
}

const memberSelect = "u.id AS user_id, u.email, u.username, u.full_name, tm.role AS role"

// ListMembers returns a page of members ordered by user id, and the total.
func (r *Repository) ListMembers(ctx context.Context, teamID uint64, limit, offset int) ([]MemberView, int64, error) {
	base := r.db.WithContext(ctx).Table("team_members tm").
		Joins("JOIN users u ON u.id = tm.user_id").Where("tm.team_id = ?", teamID).
		Session(&gorm.Session{})
	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	out := []MemberView{}
	err := base.Select(memberSelect).Order("tm.user_id").Limit(limit).Offset(offset).Scan(&out).Error
	return out, total, err
}

func notFound(msg string) error { return apperr.Wrap(apperr.ErrNotFound, msg, nil) }

// lockMember locks one membership row; ErrNotFound when it does not exist.
func lockMember(tx *gorm.DB, teamID, userID uint64) (team.Member, error) {
	var m team.Member
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("team_id = ? AND user_id = ?", teamID, userID).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return m, notFound("member not found")
	}
	return m, err
}

// AddMember adds the user with the given email under the team lock.
func (r *Repository) AddMember(ctx context.Context, actorID, teamID uint64, email string, role team.Role) (MemberView, error) {
	var out MemberView
	err := database.WithTx(ctx, r.db, func(tx *gorm.DB) error {
		t, err := lockTeam(tx, actorID, teamID, team.RoleAdmin)
		if err != nil {
			return err
		}
		if t.IsPersonal {
			return conflict("a personal team cannot have other members")
		}
		var u user.User
		// Emails are unique on lower(email) (migration 000001).
		err = tx.Where("lower(email) = lower(?)", email).Take(&u).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return notFound("user not found")
		}
		if err != nil {
			return err
		}
		// Pluck instead of Count: PostgreSQL rejects FOR UPDATE with aggregates.
		var existing []uint64
		if err := tx.Model(&team.Member{}).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("team_id = ? AND user_id = ?", teamID, u.ID).Pluck("user_id", &existing).Error; err != nil {
			return err
		}
		if len(existing) > 0 {
			return conflict("user is already a member")
		}
		if err := tx.Create(&team.Member{TeamID: teamID, UserID: u.ID, Role: role}).Error; err != nil {
			if database.IsUniqueViolation(err) {
				return conflict("user is already a member")
			}
			return err
		}
		out = MemberView{UserID: u.ID, Email: u.Email, Username: u.Username, FullName: u.FullName, Role: role}
		return nil
	})
	return out, err
}

// ChangeRole changes a member's role, or transfers ownership when role is owner.
func (r *Repository) ChangeRole(ctx context.Context, actorID, teamID, userID uint64, role team.Role) error {
	return database.WithTx(ctx, r.db, func(tx *gorm.DB) error {
		t, actorRole, err := lockTeamAs(tx, actorID, teamID, team.RoleAdmin)
		if err != nil {
			return err
		}
		if t.IsPersonal {
			return conflict("a personal team cannot have other members")
		}
		target, err := lockMember(tx, teamID, userID)
		if err != nil {
			return err
		}
		if role == team.RoleOwner {
			if actorRole != team.RoleOwner {
				return apperr.Wrap(apperr.ErrForbidden, "only the owner can transfer ownership", nil)
			}
			if target.Role == team.RoleOwner {
				return conflict("user is already the owner")
			}
			// The actor is the owner. Demote before promoting so at most one
			// owner row exists at any point.
			if err := tx.Model(&team.Member{}).Where("team_id = ? AND user_id = ?", teamID, actorID).
				Update("role", team.RoleAdmin).Error; err != nil {
				return err
			}
			if err := tx.Model(&team.Member{}).Where("team_id = ? AND user_id = ?", teamID, userID).
				Update("role", team.RoleOwner).Error; err != nil {
				return err
			}
			return tx.Model(&team.Team{}).Where("id = ?", teamID).Update("owner_id", userID).Error
		}
		if target.Role == team.RoleOwner {
			return conflict("the owner's role changes only by transferring ownership")
		}
		// Changing another admin's role needs the owner; otherwise an admin
		// could demote a fellow admin and then remove them. Admins may still
		// step down themselves and promote members.
		if target.Role == team.RoleAdmin && userID != actorID && actorRole != team.RoleOwner {
			return apperr.Wrap(apperr.ErrForbidden, "only the owner can change another admin's role", nil)
		}
		return tx.Model(&team.Member{}).Where("team_id = ? AND user_id = ?", teamID, userID).
			Update("role", role).Error
	})
}

// RemoveMember deletes a membership and clears the sync user of runners that
// no longer have a team the user belongs to.
func (r *Repository) RemoveMember(ctx context.Context, actorID, teamID, userID uint64) error {
	// Removing the same user from two teams that share a runner at the same
	// time can deadlock in clearSyncUser (runner row vs. the other team's
	// member row). PostgreSQL aborts one with SQLSTATE 40P01; retrying
	// re-reads committed state.
	return database.WithTxRetry(ctx, r.db, func(tx *gorm.DB) error {
		t, actorRole, err := lockTeamAs(tx, actorID, teamID, team.RoleMember)
		if err != nil {
			return err
		}
		if t.IsPersonal {
			return conflict("a personal team cannot have other members")
		}
		target, err := lockMember(tx, teamID, userID)
		if err != nil {
			return err
		}
		if target.Role == team.RoleOwner {
			return conflict("the owner cannot be removed")
		}
		if userID != actorID {
			if !actorRole.AtLeast(team.RoleAdmin) {
				return apperr.Wrap(apperr.ErrForbidden, "insufficient team role", nil)
			}
			if target.Role == team.RoleAdmin && actorRole != team.RoleOwner {
				return apperr.Wrap(apperr.ErrForbidden, "only the owner can remove an admin", nil)
			}
		}
		if err := tx.Where("team_id = ? AND user_id = ?", teamID, userID).Delete(&team.Member{}).Error; err != nil {
			return err
		}
		return clearSyncUser(tx, teamID, userID)
	})
}

// clearSyncUser nulls sync_user_id on this team's runners that name userID,
// unless the user still belongs to another team holding the runner. The team
// row is already locked; runner rows are locked in ascending id order.
func clearSyncUser(tx *gorm.DB, teamID, userID uint64) error {
	var runnerIDs []uint64
	if err := tx.Table("team_runners").Where("team_id = ?", teamID).
		Clauses(clause.Locking{Strength: "SHARE"}).Order("runner_id").Pluck("runner_id", &runnerIDs).Error; err != nil {
		return err
	}
	if len(runnerIDs) == 0 {
		return nil
	}
	var candidates []uint64
	if err := tx.Table("runners").Where("id IN ? AND sync_user_id = ?", runnerIDs, userID).Order("id").
		Clauses(clause.Locking{Strength: "UPDATE"}).Pluck("id", &candidates).Error; err != nil {
		return err
	}
	if len(candidates) == 0 {
		return nil
	}
	var kept []uint64
	if err := tx.Table("team_runners tr").
		Joins("JOIN team_members tm ON tm.team_id = tr.team_id").
		Where("tr.runner_id IN ? AND tr.team_id <> ? AND tm.user_id = ?", candidates, teamID, userID).
		Clauses(clause.Locking{Strength: "SHARE"}).Pluck("tr.runner_id", &kept).Error; err != nil { // no DISTINCT: not allowed with FOR SHARE; keep is a set
		return err
	}
	keep := make(map[uint64]bool, len(kept))
	for _, id := range kept {
		keep[id] = true
	}
	var toClear []uint64
	for _, id := range candidates {
		if !keep[id] {
			toClear = append(toClear, id)
		}
	}
	if len(toClear) == 0 {
		return nil
	}
	return tx.Exec("UPDATE runners SET sync_user_id = NULL WHERE id IN ?", toClear).Error
}

// InTx implements store.InTx.
func (r *Repository) InTx(ctx context.Context, tx *gorm.DB, fn func(tx *gorm.DB) error) error {
	if tx != nil {
		return fn(tx)
	}
	return database.WithTxRetry(ctx, r.db, fn)
}
