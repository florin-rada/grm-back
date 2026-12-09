//go:build testauth

package auth

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
)

// registerTestRoutes adds POST /_test/login/:uid, which starts a gitlab
// session for any user id. It exists only in builds with the testauth tag.
func registerTestRoutes(public *gin.RouterGroup) {
	public.POST("/_test/login/:uid", func(c *gin.Context) {
		uid, err := strconv.ParseUint(c.Param("uid"), 10, 64)
		if err != nil {
			httpapi.Fail(c, apperr.Validation("invalid user id"))
			return
		}
		if err := startSession(c, uid, "gitlab"); err != nil {
			httpapi.Fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}
