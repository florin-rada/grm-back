// Package teams serves the team CRUD routes (ADR-0008).
package teams

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/apperr"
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
	ListMembers(ctx context.Context, actorID, teamID uint64, p httpapi.Page) ([]svc.MemberView, int64, error)
	AddMember(ctx context.Context, actorID, teamID uint64, email string, role team.Role) (svc.MemberView, error)
	ChangeRole(ctx context.Context, actorID, teamID, userID uint64, role team.Role) error
	RemoveMember(ctx context.Context, actorID, teamID, userID uint64) error
	AssignRunner(ctx context.Context, tx *gorm.DB, actorID, teamID, runnerID uint64, shared bool) error
	SetRunnerSharing(ctx context.Context, actorID, teamID, runnerID uint64, shared bool) error
	UnassignRunner(ctx context.Context, actorID, teamID, runnerID uint64) (bool, error)
	ListTeamRunners(ctx context.Context, actorID, teamID uint64, p httpapi.Page) ([]svc.TeamRunnerView, int64, error)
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
	authed.GET("/teams/:id/members", access.RequireTeamRole(t.access, team.RoleMember, "id"), t.listMembers)
	authed.POST("/teams/:id/members", access.RequireTeamRole(t.access, team.RoleAdmin, "id"), t.addMember)
	authed.PUT("/teams/:id/members/:user_id", access.RequireTeamRole(t.access, team.RoleAdmin, "id"), t.changeRole)
	// Members may remove themselves, so the service decides the role rule.
	authed.DELETE("/teams/:id/members/:user_id", access.RequireTeamRole(t.access, team.RoleMember, "id"), t.removeMember)
	authed.GET("/teams/:id/runners", access.RequireTeamRole(t.access, team.RoleMember, "id"), t.listRunners)
	// The service also requires membership of one of the runner's teams.
	authed.POST("/teams/:id/runners/:runner_id", access.RequireTeamRole(t.access, team.RoleAdmin, "id"), t.assignRunner)
	authed.PUT("/teams/:id/runners/:runner_id", access.RequireTeamRole(t.access, team.RoleAdmin, "id"), t.setSharing)
	authed.DELETE("/teams/:id/runners/:runner_id", access.RequireTeamRole(t.access, team.RoleAdmin, "id"), t.unassignRunner)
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

func (t *Controller) listMembers(c *gin.Context) {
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
	items, total, err := t.svc.ListMembers(c.Request.Context(), httpapi.UserID(c), id, p)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.List(c, items, total, p)
}

type addMemberRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

func (t *Controller) addMember(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	var req addMemberRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, err)
		return
	}
	role, err := team.ParseRole(req.Role)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	mv, err := t.svc.AddMember(c.Request.Context(), httpapi.UserID(c), id, req.Email, role)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusCreated, mv)
}

type roleRequest struct {
	Role string `json:"role"`
}

func (t *Controller) changeRole(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	userID, err := httpapi.ParseID(c, "user_id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	var req roleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, err)
		return
	}
	role, err := team.ParseRole(req.Role)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	if err := t.svc.ChangeRole(c.Request.Context(), httpapi.UserID(c), id, userID, role); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (t *Controller) removeMember(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	userID, err := httpapi.ParseID(c, "user_id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	if err := t.svc.RemoveMember(c.Request.Context(), httpapi.UserID(c), id, userID); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (t *Controller) listRunners(c *gin.Context) {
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
	items, total, err := t.svc.ListTeamRunners(c.Request.Context(), httpapi.UserID(c), id, p)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.List(c, items, total, p)
}

type sharingRequest struct {
	IsShared *bool `json:"is_shared"`
}

// teamRunnerIDs parses :id and :runner_id and the required is_shared body field.
func teamRunnerIDs(c *gin.Context, withBody bool) (teamID, runnerID uint64, shared bool, err error) {
	if teamID, err = httpapi.ParseID(c, "id"); err != nil {
		return
	}
	if runnerID, err = httpapi.ParseID(c, "runner_id"); err != nil {
		return
	}
	if !withBody {
		return
	}
	var req sharingRequest
	if err = c.ShouldBindJSON(&req); err != nil {
		return
	}
	if req.IsShared == nil {
		err = apperr.Validation("is_shared is required")
		return
	}
	shared = *req.IsShared
	return
}

func (t *Controller) assignRunner(c *gin.Context) {
	id, runnerID, shared, err := teamRunnerIDs(c, true)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	if err := t.svc.AssignRunner(c.Request.Context(), nil, httpapi.UserID(c), id, runnerID, shared); err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusCreated, gin.H{"team_id": id, "runner_id": runnerID, "is_shared": shared})
}

func (t *Controller) setSharing(c *gin.Context) {
	id, runnerID, shared, err := teamRunnerIDs(c, true)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	if err := t.svc.SetRunnerSharing(c.Request.Context(), httpapi.UserID(c), id, runnerID, shared); err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, gin.H{"team_id": id, "runner_id": runnerID, "is_shared": shared})
}

func (t *Controller) unassignRunner(c *gin.Context) {
	id, runnerID, _, err := teamRunnerIDs(c, false)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	deleted, err := t.svc.UnassignRunner(c.Request.Context(), httpapi.UserID(c), id, runnerID)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, gin.H{"runner_deleted": deleted})
}
