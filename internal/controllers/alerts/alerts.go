// Package alerts serves the /alert_rules routes (ADR-0011).
package alerts

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/alert"
	svc "github.com/florin-rada/grm-back/internal/services/alerts"
)

type service interface {
	Create(ctx context.Context, actorID uint64, in svc.RuleInput) (alert.Rule, error)
	List(ctx context.Context, actorID uint64, p httpapi.Page) ([]alert.Rule, int64, error)
	Update(ctx context.Context, actorID, id uint64, in svc.RuleInput) (alert.Rule, error)
	Delete(ctx context.Context, actorID, id uint64) error
}

// Controller handles /alert_rules.
type Controller struct{ svc service }

// New returns the controller.
func New(s service) *Controller { return &Controller{svc: s} }

// Register implements httpapi.RouteRegistrar; all routes need authentication.
func (r *Controller) Register(_, authed *gin.RouterGroup) {
	authed.POST("/alert_rules", r.create)
	authed.GET("/alert_rules", r.list)
	authed.PUT("/alert_rules/:id", r.update)
	authed.DELETE("/alert_rules/:id", r.delete)
}

func isNull(raw json.RawMessage) bool { return string(raw) == "null" }

// parseThreshold reads a JSON number or string; null or absent is nil.
func parseThreshold(raw json.RawMessage) (*decimal.Decimal, error) {
	if len(raw) == 0 || isNull(raw) {
		return nil, nil
	}
	var d decimal.Decimal
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, apperr.Validation("threshold must be a decimal number")
	}
	return &d, nil
}

func parseTeamID(raw json.RawMessage) (*uint64, error) {
	if len(raw) == 0 || isNull(raw) {
		return nil, nil
	}
	var id uint64
	if err := json.Unmarshal(raw, &id); err != nil || id == 0 {
		return nil, apperr.Validation("team_id must be a positive integer")
	}
	return &id, nil
}

func parseEnabled(raw json.RawMessage) (*bool, error) {
	if len(raw) == 0 || isNull(raw) {
		return nil, nil
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, apperr.Validation("enabled must be a boolean")
	}
	return &b, nil
}

// parseBody decodes the common fields of a create or update body.
func parseBody(raw map[string]json.RawMessage) (svc.RuleInput, error) {
	var in svc.RuleInput
	var err error
	_, in.TeamIDSet = raw["team_id"]
	_, in.ThresholdSet = raw["threshold"]
	if in.TeamID, err = parseTeamID(raw["team_id"]); err != nil {
		return in, err
	}
	if in.Threshold, err = parseThreshold(raw["threshold"]); err != nil {
		return in, err
	}
	in.Enabled, err = parseEnabled(raw["enabled"])
	return in, err
}

func (r *Controller) create(c *gin.Context) {
	var raw map[string]json.RawMessage
	if err := c.ShouldBindJSON(&raw); err != nil {
		httpapi.Fail(c, err)
		return
	}
	in, err := parseBody(raw)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	var typ string
	if v, ok := raw["type"]; ok {
		if err := json.Unmarshal(v, &typ); err != nil {
			httpapi.Fail(c, apperr.Validation("type must be a string"))
			return
		}
	}
	in.Type = alert.RuleType(typ)
	rule, err := r.svc.Create(c.Request.Context(), httpapi.UserID(c), in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusCreated, rule)
}

func (r *Controller) list(c *gin.Context) {
	p, err := httpapi.ParsePage(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	items, total, err := r.svc.List(c.Request.Context(), httpapi.UserID(c), p)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.List(c, items, total, p)
}

func (r *Controller) update(c *gin.Context) {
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
	if _, ok := raw["type"]; ok {
		httpapi.Fail(c, apperr.Validation("the type of an alert rule cannot change"))
		return
	}
	in, err := parseBody(raw)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	rule, err := r.svc.Update(c.Request.Context(), httpapi.UserID(c), id, in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, rule)
}

func (r *Controller) delete(c *gin.Context) {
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
