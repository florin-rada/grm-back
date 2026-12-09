package httpapi

import (
	"log/slog"
	"time"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/gin-gonic/gin"
)

// DenyAll rejects every request with 401. It is the default authenticator so
// that a router built without one never exposes authed routes.
func DenyAll(c *gin.Context) { Fail(c, apperr.ErrUnauthorized) }

// requestLog logs one line per request.
func requestLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		slog.Info("request",
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", c.Writer.Status(),
			"duration", time.Since(start),
		)
	}
}

var errNotFoundRoute = apperr.Wrap(apperr.ErrNotFound, "route not found", nil)
