// Package auth holds the login controllers (GitLab OAuth, and later Keycloak)
// and the session helpers they share. See ADR-0005.
package auth

import (
	"log/slog"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"

	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/httpapi"
)

// Session keys, in one place.
const (
	sessUserID        = "uid"
	sessProvider      = "provider"
	sessKCAccess      = "kc_at"
	sessKCRefresh     = "kc_rt"
	sessKCChecked     = "kc_checked"
	sessOAuthState    = "oauth_state"
	sessOAuthVerifier = "oauth_verifier"
)

// startSession begins a logged-in session under a new session id, with every
// pre-login key cleared, then stores the user and provider.
func startSession(c *gin.Context, userID uint64, provider string) error {
	return startSessionWith(c, userID, provider, nil)
}

// startSessionWith is startSession plus provider-specific keys, written in the
// same single save so a session never exists half-initialised.
func startSessionWith(c *gin.Context, userID uint64, provider string, extra map[string]any) error {
	// A new id on login: a pre-login session id (which an attacker may have
	// planted) must not become the logged-in session.
	if err := httpapi.RotateSessionID(c); err != nil {
		return err
	}
	s := sessions.Default(c)
	s.Clear()
	s.Set(sessUserID, userID)
	s.Set(sessProvider, provider)
	for k, v := range extra {
		s.Set(k, v)
	}
	return s.Save()
}

// clearSession ends the session. The error is ignored: there is nothing left
// to protect if the store cannot be written, and the cookie is expired anyway.
func clearSession(c *gin.Context) { ClearSession(c) }

// ClearSession empties the session and expires its cookie. A failed save is
// logged: the server-side session would otherwise stay valid while the client
// believes it logged out.
func ClearSession(c *gin.Context) {
	s := sessions.Default(c)
	s.Clear()
	s.Options(sessions.Options{Path: "/", MaxAge: -1})
	if err := s.Save(); err != nil {
		slog.Error("clear session: save failed", "error", database.RedactError(err))
	}
}
