// Package me serves the authenticated user's own data: profile, GitLab
// credential status and personal access token, plus logout (ADR-0005, ADR-0006).
package me

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	gl "gitlab.com/gitlab-org/api/client-go/v2"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/gitlabx"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/services/credentials"
)

type credStore interface {
	Get(ctx context.Context, userID uint64) (*credentials.Credentials, error)
	SetPAT(ctx context.Context, userID uint64, instanceURL, pat string) error
	ClearPAT(ctx context.Context, userID uint64) error
}

type clientBuilder interface {
	ForToken(instanceURL, token string, oauth bool) (*gl.Client, error)
}

// Controller handles /me, the PAT endpoints and logout.
type Controller struct {
	creds   credStore
	factory clientBuilder
	allowed map[string]bool
}

// New returns the controller. Allowed instance URLs are normalized once;
// an entry that cannot be normalized allows nothing.
func New(creds credStore, factory clientBuilder, allowedInstances []string) *Controller {
	allowed := make(map[string]bool, len(allowedInstances))
	for _, raw := range allowedInstances {
		if n, err := gitlabx.NormalizeInstanceURL(raw); err == nil {
			allowed[n] = true
		}
	}
	return &Controller{creds: creds, factory: factory, allowed: allowed}
}

// Register implements httpapi.RouteRegistrar. Logout is on the public group so
// a session that no longer passes RequireAuth can still be ended.
func (m *Controller) Register(public, authed *gin.RouterGroup) {
	public.POST("/auth/logout", m.logout)
	authed.GET("/me", m.get)
	authed.PUT("/me/gitlab/pat", m.setPAT)
	authed.DELETE("/me/gitlab/pat", m.clearPAT)
}

type gitlabStatus struct {
	HasOAuth       bool   `json:"has_oauth"`
	HasPAT         bool   `json:"has_pat"`
	InstanceURL    string `json:"instance_url"`
	PATInstanceURL string `json:"pat_instance_url"`
}

func (m *Controller) get(c *gin.Context) {
	u, _ := httpapi.CurrentUser(c)
	var st gitlabStatus
	cr, err := m.creds.Get(c.Request.Context(), httpapi.UserID(c))
	switch {
	case err == nil:
		st = gitlabStatus{
			HasOAuth:       cr.OAuthAccessToken != "" || cr.OAuthRefreshToken != "",
			HasPAT:         cr.PAT != "",
			InstanceURL:    cr.InstanceURL,
			PATInstanceURL: cr.PATInstanceURL,
		}
	case errors.Is(err, apperr.ErrNotFound):
	default:
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, gin.H{"user": u, "gitlab": st})
}

type patRequest struct {
	InstanceURL string `json:"instance_url" binding:"required"`
	Token       string `json:"token" binding:"required"`
}

func (m *Controller) setPAT(c *gin.Context) {
	var req patRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, err)
		return
	}
	instance, err := gitlabx.NormalizeInstanceURL(req.InstanceURL)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	if !m.allowed[instance] {
		httpapi.Fail(c, apperr.Validation("instance URL is not allowed"))
		return
	}
	ctx := c.Request.Context()
	cl, err := m.factory.ForToken(instance, req.Token, false)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	if _, _, err := cl.Users.CurrentUser(gl.WithContext(ctx)); err != nil {
		if gitlabx.IsAuthError(err) {
			httpapi.Fail(c, apperr.Validation("token rejected by GitLab"))
			return
		}
		httpapi.Fail(c, apperr.Wrap(apperr.ErrUpstream, "gitlab error", err))
		return
	}
	if err := m.creds.SetPAT(ctx, httpapi.UserID(c), instance, req.Token); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (m *Controller) clearPAT(c *gin.Context) {
	if err := m.creds.ClearPAT(c.Request.Context(), httpapi.UserID(c)); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (m *Controller) logout(c *gin.Context) {
	s := sessions.Default(c)
	s.Clear()
	s.Options(sessions.Options{Path: "/", MaxAge: -1})
	_ = s.Save()
	c.Status(http.StatusNoContent)
}
