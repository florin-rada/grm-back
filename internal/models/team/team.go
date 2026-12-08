// Package team holds the team, membership and runner assignment models.
package team

import (
	"time"

	"github.com/florin-rada/grm-back/internal/apperr"
)

// Role is a member's role in a team.
type Role string

const (
	RoleMember Role = "member"
	RoleAdmin  Role = "admin"
	RoleOwner  Role = "owner"
)

func (r Role) rank() int {
	switch r {
	case RoleMember:
		return 1
	case RoleAdmin:
		return 2
	case RoleOwner:
		return 3
	}
	return 0
}

// AtLeast reports whether r is at least as privileged as min.
func (r Role) AtLeast(min Role) bool {
	return r.rank() > 0 && r.rank() >= min.rank()
}

// ParseRole converts s to a Role or returns a validation error.
func ParseRole(s string) (Role, error) {
	switch r := Role(s); r {
	case RoleMember, RoleAdmin, RoleOwner:
		return r, nil
	}
	return "", apperr.Validation("unknown role: " + s)
}

// Team is a row of the teams table.
type Team struct {
	ID          uint64    `gorm:"primaryKey" json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	OwnerID     uint64    `json:"owner_id"`
	IsPersonal  bool      `json:"is_personal"`
	CreatedAt   time.Time `gorm:"precision:3" json:"created_at"`
	UpdatedAt   time.Time `gorm:"precision:3" json:"updated_at"`
}

func (Team) TableName() string { return "teams" }

// Member is a row of the team_members table.
type Member struct {
	TeamID    uint64 `gorm:"primaryKey;autoIncrement:false"`
	UserID    uint64 `gorm:"primaryKey;autoIncrement:false"`
	Role      Role
	CreatedAt time.Time `gorm:"precision:3"`
}

func (Member) TableName() string { return "team_members" }

// RunnerAssignment is a row of the team_runners table.
type RunnerAssignment struct {
	TeamID     uint64 `gorm:"primaryKey;autoIncrement:false"`
	RunnerID   uint64 `gorm:"primaryKey;autoIncrement:false"`
	IsShared   bool
	AssignedBy uint64
	AssignedAt time.Time `gorm:"autoCreateTime;precision:3"` // set on insert when zero (NOT NULL column)
}

func (RunnerAssignment) TableName() string { return "team_runners" }
