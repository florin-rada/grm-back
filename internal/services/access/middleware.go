package access

import (
	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/apperr"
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
			httpapi.Fail(c, err)
			c.Abort()
			return
		}
		userID := httpapi.UserID(c)
		role, err := s.Role(c.Request.Context(), userID, teamID)
		if err == nil && !role.AtLeast(min) {
			err = apperr.Wrap(apperr.ErrForbidden, "insufficient team role", nil)
		}
		if err != nil {
			httpapi.Fail(c, err)
			c.Abort()
			return
		}
		c.Set(TeamRoleKey, role)
		c.Next()
	}
}
