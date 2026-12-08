// Package pipelines serves pipeline read routes.
package pipelines

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/pipeline"
	pipelinessvc "github.com/florin-rada/grm-back/internal/services/pipelines"
)

type service interface {
	ListForRunner(ctx context.Context, actorID, runnerID uint64, status, ref string, from, to *time.Time, p httpapi.Page) ([]pipeline.Pipeline, int64, error)
	Get(ctx context.Context, actorID, pipelineID uint64) (pipelinessvc.PipelineDetail, error)
}

// Controller handles /runners/:id/pipelines and /pipelines/:id.
type Controller struct{ svc service }

// New returns the controller.
func New(s service) *Controller { return &Controller{svc: s} }

// Register implements httpapi.RouteRegistrar; all routes need authentication.
func (r *Controller) Register(_, authed *gin.RouterGroup) {
	authed.GET("/runners/:id/pipelines", r.list)
	authed.GET("/pipelines/:id", r.get)
}

// ParseWindow reads the optional RFC 3339 from and to query parameters.
func ParseWindow(c *gin.Context) (from, to *time.Time, err error) {
	for _, t := range []struct {
		key string
		dst **time.Time
	}{{"from", &from}, {"to", &to}} {
		s := c.Query(t.key)
		if s == "" {
			continue
		}
		v, perr := time.Parse(time.RFC3339, s)
		if perr != nil {
			return nil, nil, apperr.Validation(t.key + " must be an RFC 3339 timestamp")
		}
		v = v.UTC()
		*t.dst = &v
	}
	if from != nil && to != nil && !from.Before(*to) {
		return nil, nil, apperr.Validation("from must be before to")
	}
	return from, to, nil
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
	from, to, err := ParseWindow(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	items, total, err := r.svc.ListForRunner(c.Request.Context(), httpapi.UserID(c), id, c.Query("status"), c.Query("ref"), from, to, p)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.List(c, items, total, p)
}

func (r *Controller) get(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	d, err := r.svc.Get(c.Request.Context(), httpapi.UserID(c), id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, d)
}
