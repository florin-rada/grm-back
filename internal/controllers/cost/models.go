// Package cost serves the /cost_models routes (ADR-0010).
package cost

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/costmodel"
	svc "github.com/florin-rada/grm-back/internal/services/cost"
)

type service interface {
	Create(ctx context.Context, actorID uint64, in svc.CreateInput) (costmodel.CostModel, error)
	List(ctx context.Context, actorID uint64, teamID *uint64, typ *costmodel.Type, p httpapi.Page) ([]costmodel.CostModel, int64, error)
	Update(ctx context.Context, actorID, id uint64, rate decimal.Decimal, currency string) (costmodel.CostModel, error)
	Delete(ctx context.Context, actorID, id uint64) error
}

// ModelsController handles /cost_models.
type ModelsController struct{ svc service }

// NewModels returns the controller.
func NewModels(s service) *ModelsController { return &ModelsController{svc: s} }

// Register implements httpapi.RouteRegistrar; all routes need authentication.
// The service enforces admin rights and answers 404 to non-members.
func (r *ModelsController) Register(_, authed *gin.RouterGroup) {
	authed.POST("/cost_models", r.create)
	authed.GET("/cost_models", r.list)
	authed.PUT("/cost_models/:id", r.update)
	authed.DELETE("/cost_models/:id", r.delete)
}

// createRequest takes rate as a JSON number or string (decimal.Decimal accepts
// both); parseRate turns it into a decimal and rejects a missing rate.
type createRequest struct {
	Type     costmodel.Type  `json:"type"`
	TeamID   *uint64         `json:"team_id"`
	RunnerID *uint64         `json:"runner_id"`
	Tag      *string         `json:"tag"`
	Rate     json.RawMessage `json:"rate"`
	Currency string          `json:"currency"`
}

func (r *ModelsController) create(c *gin.Context) {
	var req createRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, err)
		return
	}
	rate, err := parseRate(req.Rate)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	m, err := r.svc.Create(c.Request.Context(), httpapi.UserID(c), svc.CreateInput{
		Type: req.Type, TeamID: req.TeamID, RunnerID: req.RunnerID, Tag: req.Tag,
		Rate: rate, Currency: req.Currency,
	})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusCreated, m)
}

func (r *ModelsController) list(c *gin.Context) {
	p, err := httpapi.ParsePage(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	var teamID *uint64
	if s := c.Query("team_id"); s != "" {
		id, err := strconv.ParseUint(s, 10, 64)
		if err != nil || id == 0 {
			httpapi.Fail(c, apperr.Validation("team_id must be a positive integer"))
			return
		}
		teamID = &id
	}
	var typ *costmodel.Type
	if s := c.Query("type"); s != "" {
		t := costmodel.Type(s)
		switch t {
		case costmodel.TypeGlobal, costmodel.TypePerTeam, costmodel.TypePerRunner, costmodel.TypePerTag:
		default:
			httpapi.Fail(c, apperr.Validation("type must be global, per_team, per_runner or per_tag"))
			return
		}
		typ = &t
	}
	items, total, err := r.svc.List(c.Request.Context(), httpapi.UserID(c), teamID, typ, p)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.List(c, items, total, p)
}

func (r *ModelsController) update(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	var raw map[string]json.RawMessage
	if err := c.ShouldBindJSON(&raw); err != nil {
		httpapi.Fail(c, err)
		return
	}
	for _, k := range []string{"type", "team_id", "runner_id", "tag"} {
		if _, ok := raw[k]; ok {
			httpapi.Fail(c, apperr.Validation("the scope of a cost model cannot change"))
			return
		}
	}
	rate, err := parseRate(raw["rate"])
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	var currency string
	if v, ok := raw["currency"]; ok {
		if err := json.Unmarshal(v, &currency); err != nil {
			httpapi.Fail(c, apperr.Validation("currency must be a string"))
			return
		}
	}
	m, err := r.svc.Update(c.Request.Context(), httpapi.UserID(c), id, rate, currency)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, m)
}

func (r *ModelsController) delete(c *gin.Context) {
	id, err := httpapi.ParseID(c, "id")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	if err := r.svc.Delete(c.Request.Context(), httpapi.UserID(c), id); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func parseRate(raw json.RawMessage) (decimal.Decimal, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return decimal.Decimal{}, apperr.Validation("rate is required")
	}
	var d decimal.Decimal
	if err := json.Unmarshal(raw, &d); err != nil {
		return decimal.Decimal{}, apperr.Validation("rate must be a decimal number")
	}
	return d, nil
}
