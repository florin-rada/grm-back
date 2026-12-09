// Package access implements the team-role authorization policy (ADR-0008).
package access

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/models/team"
)

// Repository reads membership data used by the policy.
type Repository struct{ db *gorm.DB }

// NewRepository returns a Repository on the public database.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

// TeamRole returns the user's role in the team; found is false for non-members.
func (r *Repository) TeamRole(ctx context.Context, userID, teamID uint64) (team.Role, bool, error) {
	var roles []string
	err := r.db.WithContext(ctx).Table("team_members").
		Where("team_id = ? AND user_id = ?", teamID, userID).
		Limit(1).Pluck("role", &roles).Error
	if err != nil {
		return "", false, err
	}
	if len(roles) == 0 {
		return "", false, nil
	}
	return team.Role(roles[0]), true, nil
}

// BestRunnerRole returns the highest role the user has over the teams the
// runner is assigned to; found is false when the user is in none of them.
func (r *Repository) BestRunnerRole(ctx context.Context, userID, runnerID uint64) (team.Role, bool, error) {
	var roles []string
	err := r.db.WithContext(ctx).Table("team_runners tr").
		Joins("JOIN team_members tm ON tm.team_id = tr.team_id").
		Where("tr.runner_id = ? AND tm.user_id = ?", runnerID, userID).
		Pluck("tm.role", &roles).Error
	if err != nil {
		return "", false, err
	}
	var best team.Role
	found := false
	for _, s := range roles {
		role := team.Role(s)
		if !found || role.AtLeast(best) {
			best, found = role, true
		}
	}
	return best, found, nil
}

// VisibleRunnerIDs returns the distinct ids of runners assigned to any of the
// user's teams, ascending.
func (r *Repository) VisibleRunnerIDs(ctx context.Context, userID uint64) ([]uint64, error) {
	var ids []uint64
	err := r.db.WithContext(ctx).Table("team_runners tr").
		Joins("JOIN team_members tm ON tm.team_id = tr.team_id").
		Where("tm.user_id = ?", userID).
		Distinct().Order("tr.runner_id ASC").
		Pluck("tr.runner_id", &ids).Error
	return ids, err
}

// IsAdmin reports whether the user is a system admin.
func (r *Repository) IsAdmin(ctx context.Context, userID uint64) (bool, error) {
	var v []bool
	err := r.db.WithContext(ctx).Table("users").Where("id = ?", userID).Limit(1).Pluck("is_admin", &v).Error
	if err != nil {
		return false, err
	}
	if len(v) == 0 {
		return false, errors.New("access: user not found")
	}
	return v[0], nil
}
