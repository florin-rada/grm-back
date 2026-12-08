package access

import (
	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/team"
)

// TeamRoleKey is the gin context key holding the caller's team.Role.
const TeamRoleKey = "team_role"

// TeamRoleFrom returns the role set by RequireTeamRole (empty if unset).
func TeamRoleFrom(c *gin.Context) team.Role {
	r, _ := c.Get(TeamRoleKey)
	role, _ := r.(team.Role)
	return role
}

// RequireTeamRole reads the team id from the path param, requires at least
// min, and stores the caller's role under TeamRoleKey.
func RequireTeamRole(s *Service, min team.Role, param string) gin.HandlerFunc {
	return func(c *gin.Context) {
		teamID, err := httpapi.ParseID(c, param)
		if err != nil {
			httpapi.Fail(c, err) // aborts
			return
		}
		role, err := s.RequireRole(c.Request.Context(), httpapi.UserID(c), teamID, min)
		if err != nil {
			httpapi.Fail(c, err) // aborts
			return
		}
		c.Set(TeamRoleKey, role)
		c.Next()
	}
}
