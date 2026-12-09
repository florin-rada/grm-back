// Package export serves the /export routes.
package export

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/services/cost"
	svc "github.com/florin-rada/grm-back/internal/services/export"
)

type service interface {
	CountJobs(ctx context.Context, actorID uint64, f report.Filter) (int64, []uint64, error)
	StreamJobs(ctx context.Context, scope []uint64, f report.Filter, each func(svc.JobRow) error) error
	CheckCap(n int64) error
}

type calculator interface {
	Breakdown(ctx context.Context, actorID uint64, f report.Filter, groupBy string) (cost.CostReport, error)
}

const flushEvery = 500

// Controller handles /export/*.
type Controller struct {
	svc  service
	calc calculator
}

// New returns the controller.
func New(s service, c calculator) *Controller { return &Controller{svc: s, calc: c} }

// Register implements httpapi.RouteRegistrar; all routes need authentication.
func (r *Controller) Register(_, authed *gin.RouterGroup) {
	authed.GET("/export/jobs.csv", r.jobsCSV)
	authed.GET("/export/jobs.json", r.jobsJSON)
	authed.GET("/export/cost_report.csv", r.costCSV)
}

func filename(prefix, ext string, f report.Filter) string {
	return `attachment; filename="` + prefix + "-" + f.From.UTC().Format("20060102") + "-" + f.To.UTC().Format("20060102") + "." + ext + `"`
}

// prepare parses the filter and runs the count and cap check; nothing is
// written to the response before it succeeds.
func (r *Controller) prepare(c *gin.Context) (report.Filter, []uint64, bool) {
	f, err := httpapi.ParseFilter(c, time.Now().UTC())
	if err != nil {
		httpapi.Fail(c, err)
		return f, nil, false
	}
	n, scope, err := r.svc.CountJobs(c.Request.Context(), httpapi.UserID(c), f)
	if err == nil {
		err = r.svc.CheckCap(n)
	}
	if err != nil {
		httpapi.Fail(c, err)
		return f, nil, false
	}
	return f, scope, true
}

// abort ends a response that already started: the status line is gone, so an
// error body is impossible. Log, then drop the connection so the client sees
// a truncated download rather than a complete-looking one.
func abort(c *gin.Context, err error) {
	c.Abort()
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		slog.Info("export stopped: request context ended", "path", c.Request.URL.Path)
	} else {
		slog.Error("export aborted mid-stream", "error", err, "path", c.Request.URL.Path)
	}
	if !dropConn(c.Writer) {
		slog.Warn("export: connection cannot be dropped; client may see a truncated file as complete",
			"path", c.Request.URL.Path)
	}
}

// dropConn hijacks and closes the connection so a truncated body is never
// terminated cleanly. gin 1.8.1's Hijack panics (unchecked type assertion) on
// writers that cannot be hijacked, such as HTTP/2 or test recorders; that
// panic is contained here and reported as false.
func dropConn(w http.ResponseWriter) (dropped bool) {
	defer func() {
		if recover() != nil {
			dropped = false
		}
	}()
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (r *Controller) jobsCSV(c *gin.Context) {
	f, scope, ok := r.prepare(c)
	if !ok {
		return
	}
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", filename("jobs", "csv", f))
	c.Status(http.StatusOK)
	w := csv.NewWriter(c.Writer)
	if err := w.Write(svc.JobCSVHeader); err != nil {
		abort(c, err)
		return
	}
	count := 0
	err := r.svc.StreamJobs(c.Request.Context(), scope, f, func(j svc.JobRow) error {
		err := w.Write([]string{
			strconv.FormatUint(j.ID, 10),
			strconv.FormatInt(j.GitlabJobID, 10),
			strconv.FormatUint(j.RunnerID, 10),
			svc.SafeCell(j.RunnerDescription),
			svc.SafeCell(j.ProjectPath),
			pipelineCell(j.GitlabPipelineID),
			svc.SafeCell(j.Name),
			svc.SafeCell(j.Stage),
			svc.SafeCell(j.Status),
			svc.SafeCell(j.Branch),
			j.CreatedAt.UTC().Format(time.RFC3339),
			svc.FormatTime(j.StartedAt),
			svc.FormatTime(j.FinishedAt),
			strconv.FormatFloat(j.Duration, 'f', -1, 64),
			strconv.FormatFloat(j.QueuedDuration, 'f', -1, 64),
			svc.SafeCell(j.WebURL),
		})
		if err != nil {
			return err
		}
		if count++; count%flushEvery == 0 {
			w.Flush()
			if err := w.Error(); err != nil {
				return err
			}
			c.Writer.Flush()
		}
		return nil
	})
	if err == nil {
		w.Flush()
		err = w.Error()
	}
	if err != nil {
		abort(c, err)
		return
	}
	c.Writer.Flush()
}

func pipelineCell(id *int64) string {
	if id == nil {
		return ""
	}
	return strconv.FormatInt(*id, 10)
}

func (r *Controller) jobsJSON(c *gin.Context) {
	f, scope, ok := r.prepare(c)
	if !ok {
		return
	}
	c.Header("Content-Type", "application/json")
	c.Header("Content-Disposition", filename("jobs", "json", f))
	c.Status(http.StatusOK)
	if _, err := c.Writer.WriteString("["); err != nil {
		abort(c, err)
		return
	}
	count := 0
	err := r.svc.StreamJobs(c.Request.Context(), scope, f, func(j svc.JobRow) error {
		b, err := json.Marshal(j)
		if err != nil {
			return err
		}
		if count > 0 {
			if _, err := c.Writer.WriteString(","); err != nil {
				return err
			}
		}
		if _, err := c.Writer.Write(b); err != nil {
			return err
		}
		if count++; count%flushEvery == 0 {
			c.Writer.Flush()
		}
		return nil
	})
	if err == nil {
		_, err = c.Writer.WriteString("]")
	}
	if err != nil {
		abort(c, err)
		return
	}
	c.Writer.Flush()
}

func (r *Controller) costCSV(c *gin.Context) {
	f, err := httpapi.ParseFilter(c, time.Now().UTC())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	groupBy := c.DefaultQuery("group_by", cost.GroupByRunner)
	rep, err := r.calc.Breakdown(c.Request.Context(), httpapi.UserID(c), f, groupBy)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", filename("cost-report", "csv", f))
	c.Status(http.StatusOK)
	w := csv.NewWriter(c.Writer)
	if err := svc.WriteCostCSV(w, rep); err != nil {
		abort(c, err)
		return
	}
	w.Flush()
	if err := w.Error(); err != nil {
		abort(c, err)
		return
	}
	c.Writer.Flush()
}
