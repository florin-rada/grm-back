// Package runners serves the /runners routes (ADR-0007).
package runners

import (
	"context"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	svc "github.com/florin-rada/grm-back/internal/services/runners"
)

type service interface {
	Register(ctx context.Context, actorID uint64, gitlabRunnerID int64, teamID *uint64, shared bool) (svc.RunnerView, error)
	List(ctx context.Context, actorID uint64, f svc.ListFilter, p httpapi.Page) ([]svc.RunnerView, int64, error)
	Get(ctx context.Context, actorID, runnerID uint64) (svc.RunnerView, error)
	Update(ctx context.Context, actorID, runnerID uint64, in svc.UpdateInput) (svc.RunnerView, error)
	SetSyncUser(ctx context.Context, actorID, runnerID, userID uint64) error
	ListFromGitlab(ctx context.Context, actorID uint64) ([]svc.GitlabRunnerView, error)
}

// Controller handles /runners.
type Controller struct{ svc service }

// New returns the controller.
func New(s service) *Controller { return &Controller{svc: s} }

// Register implements httpapi.RouteRegistrar; all routes need authentication.
// The services enforce team roles and answer 404 to non-members.
func (r *Controller) Register(_, authed *gin.RouterGroup) {
	authed.POST("/runners", r.register)
	authed.GET("/runners", r.list)
	// A static segment, registered before /runners/:id.
	authed.GET("/runners/from_gitlab", r.fromGitlab)
	authed.GET("/runners/:id", r.get)
	authed.PUT("/runners/:id", r.update)
	authed.PUT("/runners/:id/sync_user", r.setSyncUser)
}

type registerRequest struct {
	GitlabRunnerID int64   `json:"gitlab_runner_id"`
	TeamID         *uint64 `json:"team_id"`
	IsShared       bool    `json:"is_shared"`
}

func (r *Controller) register(c *gin.Context) {
	var req registerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, err)
		return
	}
	v, err := r.svc.Register(c.Request.Context(), httpapi.UserID(c), req.GitlabRunnerID, req.TeamID, req.IsShared)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusCreated, v)
}

func parseFilter(c *gin.Context) (svc.ListFilter, error) {
	f := svc.ListFilter{Tag: c.Query("tag"), Status: c.Query("status")}
	if s := c.Query("team_id"); s != "" {
		id, err := strconv.ParseUint(s, 10, 64)
		if err != nil || id == 0 {
			return f, apperr.Validation("team_id must be a positive integer")
		}
		f.TeamID = id
	}
	if s := c.Query("online"); s != "" {
		b, err := strconv.ParseBool(s)
		if err != nil {
			return f, apperr.Validation("online must be true or false")
		}
		f.Online = &b
	}
	return f, nil
}

func (r *Controller) list(c *gin.Context) {
	p, err := httpapi.ParsePage(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	f, err := parseFilter(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	items, total, err := r.svc.List(c.Request.Context(), httpapi.UserID(c), f, p)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.List(c, items, total, p)
}

func (r *Controller) fromGitlab(c *gin.Context) {
	items, err := r.svc.ListFromGitlab(c.Request.Context(), httpapi.UserID(c))
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, items)
}

func (r *Controller) get(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	v, err := r.svc.Get(c.Request.Context(), httpapi.UserID(c), id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, v)
}

func (r *Controller) update(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	var in svc.UpdateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		httpapi.Fail(c, err)
		return
	}
	v, err := r.svc.Update(c.Request.Context(), httpapi.UserID(c), id, in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, v)
}

func (r *Controller) setSyncUser(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	var req struct {
		UserID uint64 `json:"user_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, err)
		return
	}
	if req.UserID == 0 {
		httpapi.Fail(c, apperr.Validation("user_id is required"))
		return
	}
	if err := r.svc.SetSyncUser(c.Request.Context(), httpapi.UserID(c), id, req.UserID); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
