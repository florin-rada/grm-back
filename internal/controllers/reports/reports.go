// Package reports serves the report endpoints.
package reports

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/report"
	reportssvc "github.com/florin-rada/grm-back/internal/services/reports"
)

type service interface {
	Runner(ctx context.Context, actorID, runnerID uint64, f report.Filter) (reportssvc.RunnerReport, error)
	Team(ctx context.Context, actorID, teamID uint64, f report.Filter) (reportssvc.TeamReport, error)
	Project(ctx context.Context, actorID, projectID uint64, f report.Filter) (reportssvc.ProjectReport, error)
	Tags(ctx context.Context, actorID uint64, f report.Filter) (reportssvc.TagsReport, error)
	Summary(ctx context.Context, actorID uint64, f report.Filter) (reportssvc.SummaryReport, error)
}

// Controller handles /reports/*.
type Controller struct{ svc service }

// New returns the controller.
func New(s service) *Controller { return &Controller{svc: s} }

// Register implements httpapi.RouteRegistrar; all routes need authentication.
func (r *Controller) Register(_, authed *gin.RouterGroup) {
	authed.GET("/reports/runners/:id", r.runner)
	authed.GET("/reports/teams/:id", r.team)
	authed.GET("/reports/projects/:id", r.project)
	authed.GET("/reports/tags", r.tags)
	authed.GET("/reports/summary", r.summary)
}

// run parses the optional path id and the filter, calls fn and writes the result.
func run[T any](c *gin.Context, withID bool, fn func(ctx context.Context, actor, id uint64, f report.Filter) (T, error)) {
	var id uint64
	if withID {
		var err error
		if id, err = httpapi.ParseID(c, "id"); err != nil {
			httpapi.Fail(c, err)
			return
		}
	}
	f, err := httpapi.ParseFilter(c, time.Now().UTC())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	out, err := fn(c.Request.Context(), httpapi.UserID(c), id, f)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, out)
}

func (r *Controller) runner(c *gin.Context)  { run(c, true, r.svc.Runner) }
func (r *Controller) team(c *gin.Context)    { run(c, true, r.svc.Team) }
func (r *Controller) project(c *gin.Context) { run(c, true, r.svc.Project) }
func (r *Controller) tags(c *gin.Context) {
	run(c, false, func(ctx context.Context, a, _ uint64, f report.Filter) (reportssvc.TagsReport, error) {
		return r.svc.Tags(ctx, a, f)
	})
}
func (r *Controller) summary(c *gin.Context) {
	run(c, false, func(ctx context.Context, a, _ uint64, f report.Filter) (reportssvc.SummaryReport, error) {
		return r.svc.Summary(ctx, a, f)
	})
}
