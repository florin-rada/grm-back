package auth

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/auth/keycloak"
	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/services/users"
)

// KeycloakController handles Keycloak password login and registration.
type KeycloakController struct {
	kc    keycloak.Client
	users *users.Service
}

// NewKeycloakController returns the controller.
func NewKeycloakController(kc keycloak.Client, usersSvc *users.Service) *KeycloakController {
	return &KeycloakController{kc: kc, users: usersSvc}
}

// Register implements httpapi.RouteRegistrar.
func (k *KeycloakController) Register(public, _ *gin.RouterGroup) {
	public.POST("/auth/keycloak/login", k.login)
	public.POST("/auth/keycloak/register", k.register)
}

type loginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

type registerRequest struct {
	Email     string `json:"email" binding:"required,email"`
	Password  string `json:"password" binding:"required"`
	FirstName string `json:"first_name" binding:"required"`
	LastName  string `json:"last_name" binding:"required"`
}

func (k *KeycloakController) login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	tok, err := k.kc.Login(ctx, req.Username, req.Password)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	info, err := k.kc.UserInfo(ctx, tok.AccessToken)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	usr, err := k.users.ResolveLogin(ctx, users.ExternalIdentity{
		Provider:      "keycloak",
		KeycloakSub:   info.Sub,
		Email:         info.Email,
		EmailVerified: info.EmailVerified,
		Username:      info.PreferredUsername,
		FullName:      info.Name,
	})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	if err := startSession(c, usr.ID, "keycloak"); err != nil {
		httpapi.Fail(c, err)
		return
	}
	s := sessions.Default(c)
	s.Set(sessKCAccess, tok.AccessToken)
	s.Set(sessKCRefresh, tok.RefreshToken)
	s.Set(sessKCChecked, time.Now().Unix())
	if err := s.Save(); err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusOK, usr)
}

func (k *KeycloakController) register(c *gin.Context) {
	var req registerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, err)
		return
	}
	if err := keycloak.ValidatePassword(req.Password); err != nil {
		httpapi.Fail(c, err)
		return
	}
	if _, err := k.kc.Register(c.Request.Context(), req.Email, req.Password, req.FirstName, req.LastName); err != nil {
		if !errors.Is(err, apperr.ErrConflict) {
			slog.Warn("keycloak register failed", "error", err)
		}
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, http.StatusCreated, gin.H{"status": "registered"})
}

// KeycloakRegistrars returns the Keycloak controller as a registrar list, or
// nil when Keycloak is disabled so its routes are absent (404).
func KeycloakRegistrars(cfg config.Keycloak, kc keycloak.Client, usersSvc *users.Service) []httpapi.RouteRegistrar {
	if !cfg.Enabled {
		return nil
	}
	return []httpapi.RouteRegistrar{NewKeycloakController(kc, usersSvc)}
}
