// Package auth holds the login controllers (GitLab OAuth, and later Keycloak)
// and the session helpers they share. See ADR-0005.
package auth

import (
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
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

// startSession begins a logged-in session. It clears every key first so that
// a pre-login session cannot be fixated, then stores the user and provider.
func startSession(c *gin.Context, userID uint64, provider string) error {
	s := sessions.Default(c)
	s.Clear()
	s.Set(sessUserID, userID)
	s.Set(sessProvider, provider)
	return s.Save()
}

// clearSession ends the session. The error is ignored: there is nothing left
// to protect if the store cannot be written, and the cookie is expired anyway.
func clearSession(c *gin.Context) {
	s := sessions.Default(c)
	s.Clear()
	s.Options(sessions.Options{Path: "/", MaxAge: -1})
	_ = s.Save()
}
