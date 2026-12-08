package cost

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/report"
	svc "github.com/florin-rada/grm-back/internal/services/cost"
)

type calculator interface {
	Breakdown(ctx context.Context, actorID uint64, f report.Filter, groupBy string) (svc.CostReport, error)
	Trends(ctx context.Context, actorID uint64, f report.Filter) ([]svc.TrendPoint, error)
	TopJobs(ctx context.Context, actorID uint64, f report.Filter, limit int) (map[string][]svc.JobCost, error)
	TopRunners(ctx context.Context, actorID uint64, f report.Filter, limit int) (map[string][]svc.RunnerCost, error)
	Anomalies(ctx context.Context, actorID uint64, f report.Filter) ([]svc.Anomaly, error)
}

// ReportsController handles /reports/cost*.
type ReportsController struct{ calc calculator }

// NewReports returns the controller.
func NewReports(c calculator) *ReportsController { return &ReportsController{calc: c} }

// Register implements httpapi.RouteRegistrar; all routes need authentication.
func (r *ReportsController) Register(_, authed *gin.RouterGroup) {
	authed.GET("/reports/cost", r.breakdown)
	authed.GET("/reports/cost/trends", r.trends)
	authed.GET("/reports/cost/top_jobs", r.topJobs)
	authed.GET("/reports/cost/top_runners", r.topRunners)
	authed.GET("/reports/cost/anomalies", r.anomalies)
}

// anomalies serves GET /reports/cost/anomalies: days of [from, to) whose daily
// cost, per currency, exceeds the mean of the preceding baseline days by more
// than the configured threshold. Always day buckets; unpriced runners are
// excluded.
func (r *ReportsController) anomalies(c *gin.Context) {
	f, err := httpapi.ParseFilter(c, time.Now().UTC())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	out, err := r.calc.Anomalies(c.Request.Context(), httpapi.UserID(c), f)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, out)
}

// breakdown serves GET /reports/cost?group_by=runner|team|project|tag|none
// (default runner). A shared runner's jobs count fully for every team it
// belongs to (no proration), and jobs of runners with no applicable cost model
// are counted as unpriced_jobs, not as zero.
func (r *ReportsController) breakdown(c *gin.Context) {
	f, err := httpapi.ParseFilter(c, time.Now().UTC())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	groupBy := c.DefaultQuery("group_by", svc.GroupByRunner)
	out, err := r.calc.Breakdown(c.Request.Context(), httpapi.UserID(c), f, groupBy)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, out)
}

func (r *ReportsController) trends(c *gin.Context) {
	f, err := httpapi.ParseFilter(c, time.Now().UTC())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	out, err := r.calc.Trends(c.Request.Context(), httpapi.UserID(c), f)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, out)
}

// parseLimit reads ?limit (default 10, 1..100).
func parseLimit(c *gin.Context) (int, error) {
	s := c.Query("limit")
	if s == "" {
		return svc.DefaultTopLimit, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > svc.MaxTopLimit {
		return 0, apperr.Validation("limit must be an integer between 1 and 100")
	}
	return n, nil
}

// topJobs serves GET /reports/cost/top_jobs: the most expensive jobs per
// currency; jobs of runners without a cost model are excluded.
func (r *ReportsController) topJobs(c *gin.Context) {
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
	out, err := r.calc.TopJobs(c.Request.Context(), httpapi.UserID(c), f, limit)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, out)
}

// topRunners serves GET /reports/cost/top_runners: the most expensive runners
// per currency; runners without a cost model are excluded.
func (r *ReportsController) topRunners(c *gin.Context) {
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
	out, err := r.calc.TopRunners(c.Request.Context(), httpapi.UserID(c), f, limit)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, out)
}
