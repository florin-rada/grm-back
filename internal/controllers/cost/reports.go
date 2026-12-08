package cost

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/report"
	svc "github.com/florin-rada/grm-back/internal/services/cost"
)

type calculator interface {
	Breakdown(ctx context.Context, actorID uint64, f report.Filter, groupBy string) (svc.CostReport, error)
	Trends(ctx context.Context, actorID uint64, f report.Filter) ([]svc.TrendPoint, error)
}

// ReportsController handles /reports/cost*.
type ReportsController struct{ calc calculator }

// NewReports returns the controller.
func NewReports(c calculator) *ReportsController { return &ReportsController{calc: c} }

// Register implements httpapi.RouteRegistrar; all routes need authentication.
func (r *ReportsController) Register(_, authed *gin.RouterGroup) {
	authed.GET("/reports/cost", r.breakdown)
	authed.GET("/reports/cost/trends", r.trends)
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
