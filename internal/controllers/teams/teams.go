// Package teams serves the team CRUD routes (ADR-0008).
package teams

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/services/access"
	svc "github.com/florin-rada/grm-back/internal/services/teams"
)

type service interface {
	Create(ctx context.Context, actorID uint64, name, description string) (team.Team, error)
	ListForUser(ctx context.Context, userID uint64, p httpapi.Page) ([]svc.TeamSummary, int64, error)
	Get(ctx context.Context, actorID, teamID uint64) (svc.TeamSummary, error)
	Update(ctx context.Context, actorID, teamID uint64, name, description string) (team.Team, error)
	Delete(ctx context.Context, actorID, teamID uint64) error
}

// Controller handles /teams.
type Controller struct {
	svc    service
	access *access.Service
}

// New returns the controller.
func New(s service, acc *access.Service) *Controller { return &Controller{svc: s, access: acc} }

// Register implements httpapi.RouteRegistrar; all routes need authentication.
func (t *Controller) Register(_, authed *gin.RouterGroup) {
	authed.POST("/teams", t.create)
	authed.GET("/teams", t.list)
	authed.GET("/teams/:id", access.RequireTeamRole(t.access, team.RoleMember, "id"), t.get)
	authed.PUT("/teams/:id", access.RequireTeamRole(t.access, team.RoleAdmin, "id"), t.update)
	authed.DELETE("/teams/:id", access.RequireTeamRole(t.access, team.RoleOwner, "id"), t.remove)
}

type teamRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (t *Controller) create(c *gin.Context) {
	var req teamRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, err)
		return
	}
	tm, err := t.svc.Create(c.Request.Context(), httpapi.UserID(c), req.Name, req.Description)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusCreated, svc.TeamSummary{Team: tm, Role: team.RoleOwner, MemberCount: 1})
}

func (t *Controller) list(c *gin.Context) {
	p, err := httpapi.ParsePage(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	items, total, err := t.svc.ListForUser(c.Request.Context(), httpapi.UserID(c), p)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.List(c, items, total, p)
}

func (t *Controller) get(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	s, err := t.svc.Get(c.Request.Context(), httpapi.UserID(c), id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, gin.H{"team": s.Team, "role": s.Role})
}

func (t *Controller) update(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	var req teamRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, err)
		return
	}
	tm, err := t.svc.Update(c.Request.Context(), httpapi.UserID(c), id, req.Name, req.Description)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, gin.H{"team": tm, "role": access.TeamRoleFrom(c)})
}

func (t *Controller) remove(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	if err := t.svc.Delete(c.Request.Context(), httpapi.UserID(c), id); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
