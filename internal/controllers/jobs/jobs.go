// Package jobs serves job search routes (runner jobs and statistics).
package jobs

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/report"
)

const (
	defaultLatest = 25
	maxLatest     = 100
)

type service interface {
	ListRunnerJobs(ctx context.Context, actorID, runnerID uint64, a job.SearchArgs, p httpapi.Page) ([]job.Job, int64, error)
	LatestRunnerJobs(ctx context.Context, actorID, runnerID uint64, limit int) ([]job.Job, error)
	SearchStatistics(ctx context.Context, actorID uint64, f report.Filter, p httpapi.Page) ([]job.Job, int64, error)
}

// Controller handles /runners/:id/jobs and /statistics.
type Controller struct{ svc service }

// New returns the controller.
func New(s service) *Controller { return &Controller{svc: s} }

// Register implements httpapi.RouteRegistrar; all routes need authentication.
func (r *Controller) Register(_, authed *gin.RouterGroup) {
	// Static segment "latest" is registered before any /jobs/:x route.
	authed.GET("/runners/:id/jobs/latest", r.latest)
	authed.GET("/runners/:id/jobs", r.list)
	authed.GET("/statistics", r.statistics)
}

// ParseSearchArgs reads the job search query parameters.
func ParseSearchArgs(c *gin.Context) (job.SearchArgs, error) {
	a := job.SearchArgs{Name: c.Query("name"), Stage: c.Query("stage"), Branch: c.Query("branch"), Order: "desc"}
	for _, v := range c.QueryArray("status") {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				a.Statuses = append(a.Statuses, part)
			}
		}
	}
	var err error
	if a.PipelineID, err = posInt(c, "pipeline_id"); err != nil {
		return a, err
	}
	if a.ProjectID, err = posInt(c, "project_id"); err != nil {
		return a, err
	}
	for _, t := range []struct {
		key string
		dst **time.Time
	}{
		{"created_from", &a.CreatedFrom}, {"created_to", &a.CreatedTo},
		{"started_from", &a.StartedFrom}, {"started_to", &a.StartedTo},
		{"finished_from", &a.FinishedFrom}, {"finished_to", &a.FinishedTo},
	} {
		s := c.Query(t.key)
		if s == "" {
			continue
		}
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return a, apperr.Validation(t.key + " must be an RFC 3339 timestamp")
		}
		v = v.UTC()
		*t.dst = &v
	}
	switch o := c.Query("order"); o {
	case "":
	case "asc", "desc":
		a.Order = o
	default:
		return a, apperr.Validation("order must be asc or desc")
	}
	for _, r := range []struct {
		name     string
		from, to *time.Time
	}{{"created", a.CreatedFrom, a.CreatedTo}, {"started", a.StartedFrom, a.StartedTo}, {"finished", a.FinishedFrom, a.FinishedTo}} {
		if r.from != nil && r.to != nil && !r.from.Before(*r.to) {
			return a, apperr.Validation(r.name + "_from must be before " + r.name + "_to")
		}
	}
	return a, nil
}

func posInt(c *gin.Context, key string) (uint64, error) {
	s := c.Query(key)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil || n == 0 {
		return 0, apperr.Validation(key + " must be a positive integer")
	}
	return n, nil
}

func (r *Controller) list(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	p, err := httpapi.ParsePage(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	a, err := ParseSearchArgs(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	items, total, err := r.svc.ListRunnerJobs(c.Request.Context(), httpapi.UserID(c), id, a, p)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.List(c, items, total, p)
}

func (r *Controller) latest(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	limit := defaultLatest
	if s := c.Query("limit"); s != "" {
		limit, err = strconv.Atoi(s)
		if err != nil || limit < 1 || limit > maxLatest {
			httpapi.Fail(c, apperr.Validation("limit must be between 1 and 100"))
			return
		}
	}
	items, err := r.svc.LatestRunnerJobs(c.Request.Context(), httpapi.UserID(c), id, limit)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	if items == nil {
		items = []job.Job{}
	}
	httpapi.OK(c, http.StatusOK, items)
}

func (r *Controller) statistics(c *gin.Context) {
	p, err := httpapi.ParsePage(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	f, err := httpapi.ParseFilter(c, time.Now().UTC())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	items, total, err := r.svc.SearchStatistics(c.Request.Context(), httpapi.UserID(c), f, p)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.List(c, items, total, p)
}
