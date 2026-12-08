// Package projects serves project read routes.
package projects

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/project"
)

type service interface {
	List(ctx context.Context, actorID uint64, q string, p httpapi.Page) ([]project.Project, int64, error)
	Get(ctx context.Context, actorID, id uint64) (project.Project, error)
}

// Controller handles /projects and /projects/:id.
type Controller struct{ svc service }

// New returns the controller.
func New(s service) *Controller { return &Controller{svc: s} }

// Register implements httpapi.RouteRegistrar; all routes need authentication.
func (r *Controller) Register(_, authed *gin.RouterGroup) {
	authed.GET("/projects", r.list)
	authed.GET("/projects/:id", r.get)
}

func (r *Controller) list(c *gin.Context) {
	p, err := httpapi.ParsePage(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	items, total, err := r.svc.List(c.Request.Context(), httpapi.UserID(c), c.Query("q"), p)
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
	pr, err := r.svc.Get(c.Request.Context(), httpapi.UserID(c), id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, gin.H{"project": pr})
}
