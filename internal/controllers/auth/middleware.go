package auth

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/auth/keycloak"
	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/user"
)

type userGetter interface {
	Get(ctx context.Context, id uint64) (*user.User, error)
}

// Middleware authenticates requests from the session (ADR-0005).
type Middleware struct {
	users      userGetter
	kc         keycloak.Client // nil when Keycloak is disabled
	revalidate time.Duration
	now        func() time.Time
}

// NewMiddleware returns the middleware. kc must be a true nil interface when
// Keycloak is disabled. A nil now means time.Now.
func NewMiddleware(users userGetter, kc keycloak.Client, cfg config.Session, now func() time.Time) *Middleware {
	if now == nil {
		now = time.Now
	}
	return &Middleware{users: users, kc: kc, revalidate: cfg.RevalidateInterval, now: now}
}

// unauthorized ends the session and answers 401.
func unauthorized(c *gin.Context) {
	clearSession(c)
	httpapi.Fail(c, apperr.ErrUnauthorized)
}

// RequireAuth returns the handler that loads the session user. Every failure
// clears the session and aborts with 401, except upstream/storage errors,
// which keep the session and are reported as such.
func (m *Middleware) RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		s := sessions.Default(c)
		uid, ok := asUint64(s.Get(sessUserID))
		if !ok || uid == 0 {
			unauthorized(c)
			return
		}
		provider, _ := s.Get(sessProvider).(string)
		switch provider {
		case "gitlab":
			// The session is the proof of login.
		case "keycloak":
			if !m.checkKeycloak(c, s) {
				return
			}
		default:
			unauthorized(c)
			return
		}

		u, err := m.users.Get(c.Request.Context(), uid)
		if err != nil {
			if errors.Is(err, apperr.ErrNotFound) {
				unauthorized(c)
				return
			}
			httpapi.Fail(c, err)
			return
		}
		httpapi.SetCurrentUser(c, u)
		c.Next()
	}
}

// checkKeycloak re-validates the Keycloak token at most once per interval and
// refreshes it when it is no longer active. It reports whether the request may
// continue; otherwise the response is already written.
func (m *Middleware) checkKeycloak(c *gin.Context, s sessions.Session) bool {
	if m.kc == nil {
		unauthorized(c)
		return false
	}
	now := m.now()
	if checked, ok := asInt64(s.Get(sessKCChecked)); ok {
		if age := now.Sub(time.Unix(checked, 0)); age >= 0 && age < m.revalidate {
			return true
		}
	}
	access, _ := s.Get(sessKCAccess).(string)
	refresh, _ := s.Get(sessKCRefresh).(string)
	ctx := c.Request.Context()

	if access != "" {
		active, err := m.kc.Introspect(ctx, access)
		if err != nil {
			httpapi.Fail(c, err)
			return false
		}
		if active {
			s.Set(sessKCChecked, now.Unix())
			return m.save(c, s)
		}
	}
	if refresh == "" {
		unauthorized(c)
		return false
	}
	tok, err := m.kc.Refresh(ctx, refresh)
	if err != nil {
		if errors.Is(err, apperr.ErrUnauthorized) {
			unauthorized(c)
		} else {
			httpapi.Fail(c, err)
		}
		return false
	}
	s.Set(sessKCAccess, tok.AccessToken)
	if tok.RefreshToken != "" {
		s.Set(sessKCRefresh, tok.RefreshToken)
	}
	s.Set(sessKCChecked, now.Unix())
	return m.save(c, s)
}

func (m *Middleware) save(c *gin.Context, s sessions.Session) bool {
	if err := s.Save(); err != nil {
		slog.Error("save session", "error", database.RedactError(err))
		httpapi.Fail(c, err)
		return false
	}
	return true
}

// asInt64 reads a session number whatever integer or float type the store
// decoded it to.
func asInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case uint64:
		return int64(n), true
	case float64:
		return int64(n), true
	}
	return 0, false
}

func asUint64(v any) (uint64, bool) {
	switch n := v.(type) {
	case uint64:
		return n, true
	case int64:
		return uint64(n), n >= 0
	case int:
		return uint64(n), n >= 0
	case float64:
		return uint64(n), n >= 0
	}
	return 0, false
}
