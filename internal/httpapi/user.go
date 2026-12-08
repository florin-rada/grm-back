package httpapi

import (
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/gin-gonic/gin"
)

const currentUserKey = "httpapi.current_user"

// SetCurrentUser stores the authenticated user on the request context.
func SetCurrentUser(c *gin.Context, u *user.User) { c.Set(currentUserKey, u) }

// CurrentUser returns the authenticated user, if any.
func CurrentUser(c *gin.Context) (*user.User, bool) {
	v, ok := c.Get(currentUserKey)
	if !ok {
		return nil, false
	}
	u, ok := v.(*user.User)
	return u, ok && u != nil
}

// UserID returns the authenticated user's id. It panics when no user is set,
// which means the route is not behind the auth middleware.
func UserID(c *gin.Context) uint64 {
	u, ok := CurrentUser(c)
	if !ok {
		panic("httpapi: UserID called on a route without an authenticated user")
	}
	return u.ID
}
