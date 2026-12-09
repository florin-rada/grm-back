// Package tracking exposes the public landing page tracking endpoint.
package tracking

import (
	"context"
	"net/http"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/tracking"
)

// Store records tracking events.
type Store interface {
	AddEvent(ctx context.Context, uuid string, action tracking.EventType, target, referrer string) error
}

type Controller struct{ store Store }

func New(store Store) *Controller { return &Controller{store: store} }

// Register implements httpapi.RouteRegistrar.
func (tc *Controller) Register(public, _ *gin.RouterGroup) {
	public.POST("/tracking", tc.addEvent)
}

type eventBody struct {
	Action   string `json:"action" binding:"required,oneof=visit call_to_action leave register"`
	Target   string `json:"target" binding:"max=1000"`
	Referrer string `json:"referrer" binding:"max=1000"`
}

func (tc *Controller) addEvent(c *gin.Context) {
	var body eventBody
	if err := c.ShouldBindJSON(&body); err != nil {
		httpapi.Fail(c, err)
		return
	}
	sess := sessions.Default(c)
	id, _ := sess.Get("UUID").(string)
	if id == "" {
		id = uuid.NewString()
		sess.Set("UUID", id)
		if err := sess.Save(); err != nil {
			httpapi.Fail(c, err)
			return
		}
	}
	if err := tc.store.AddEvent(c.Request.Context(), id, tracking.EventType(body.Action), body.Target, body.Referrer); err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusNoContent, nil)
}

var _ httpapi.RouteRegistrar = (*Controller)(nil)
