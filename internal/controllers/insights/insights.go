// Package insights serves the insight routes (ADR-0011).
package insights

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/insight"
	svc "github.com/florin-rada/grm-back/internal/services/insights"
)

type service interface {
	List(ctx context.Context, actorID uint64, runnerIDs []uint64, f svc.ListFilter, p httpapi.Page) ([]insight.Insight, int64, error)
	Resolve(ctx context.Context, actorID, insightID uint64) (insight.Insight, error)
}

// Controller handles the insight routes.
type Controller struct{ svc service }

// New returns the controller.
func New(s service) *Controller { return &Controller{svc: s} }

// Register implements httpapi.RouteRegistrar; all routes need authentication.
func (r *Controller) Register(_, authed *gin.RouterGroup) {
	authed.GET("/insights", r.list)
	authed.GET("/runners/:id/insights", r.listForRunner)
	authed.PUT("/insights/:id/resolve", r.resolve)
}

func strList(c *gin.Context, key string) []string {
	var out []string
	for _, v := range c.QueryArray(key) {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

func parseFilter(c *gin.Context) svc.ListFilter {
	f := svc.ListFilter{Status: c.Query("status")}
	for _, s := range strList(c, "type") {
		f.Types = append(f.Types, insight.Type(s))
	}
	for _, s := range strList(c, "severity") {
		f.Severities = append(f.Severities, insight.Severity(s))
	}
	return f
}

func (r *Controller) respond(c *gin.Context, runnerIDs []uint64) {
	p, err := httpapi.ParsePage(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	items, total, err := r.svc.List(c.Request.Context(), httpapi.UserID(c), runnerIDs, parseFilter(c), p)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.List(c, items, total, p)
}

func (r *Controller) list(c *gin.Context) {
	var ids []uint64
	for _, s := range strList(c, "runner_id") {
		id, err := strconv.ParseUint(s, 10, 64)
		if err != nil || id == 0 {
			httpapi.Fail(c, apperr.Validation("runner_id must be positive integers"))
			return
		}
		ids = append(ids, id)
	}
	r.respond(c, ids)
}

func (r *Controller) listForRunner(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	r.respond(c, []uint64{id})
}

func (r *Controller) resolve(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	in, err := r.svc.Resolve(c.Request.Context(), httpapi.UserID(c), id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, in)
}
