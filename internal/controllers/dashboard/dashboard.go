// Package dashboard serves the dashboard routes.
package dashboard

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/report"
	svc "github.com/florin-rada/grm-back/internal/services/dashboard"
)

type service interface {
	Overview(ctx context.Context, actorID uint64, f report.Filter, now time.Time) (svc.Overview, error)
	Utilization(ctx context.Context, actorID uint64, f report.Filter) (float64, []svc.Utilization, error)
	TopOffenders(ctx context.Context, actorID uint64, f report.Filter, limit int) (svc.TopOffenders, error)
}

// Controller handles /dashboard/*.
type Controller struct{ svc service }

// New returns the controller.
func New(s service) *Controller { return &Controller{svc: s} }

// Register implements httpapi.RouteRegistrar; all routes need authentication.
func (r *Controller) Register(_, authed *gin.RouterGroup) {
	authed.GET("/dashboard/overview", r.overview)
	authed.GET("/dashboard/runner_utilization", r.utilization)
	authed.GET("/dashboard/top_offenders", r.topOffenders)
}

func (r *Controller) overview(c *gin.Context) {
	now := time.Now().UTC()
	f, err := httpapi.ParseFilter(c, now)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	out, err := r.svc.Overview(c.Request.Context(), httpapi.UserID(c), f, now)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, out)
}

func (r *Controller) utilization(c *gin.Context) {
	f, err := httpapi.ParseFilter(c, time.Now().UTC())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	window, rows, err := r.svc.Utilization(c.Request.Context(), httpapi.UserID(c), f)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, gin.H{"window_seconds": window, "runners": rows})
}

// parseLimit reads ?limit (default 5, 1..50).
func parseLimit(c *gin.Context) (int, error) {
	s := c.Query("limit")
	if s == "" {
		return svc.DefaultOffendersLimit, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > svc.MaxOffendersLimit {
		return 0, apperr.Validation("limit must be an integer between 1 and 50")
	}
	return n, nil
}

func (r *Controller) topOffenders(c *gin.Context) {
	f, err := httpapi.ParseFilter(c, time.Now().UTC())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	limit, err := parseLimit(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	out, err := r.svc.TopOffenders(c.Request.Context(), httpapi.UserID(c), f, limit)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, out)
}
