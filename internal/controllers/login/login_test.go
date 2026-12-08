package login

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Nerzal/gocloak/v12"
	"github.com/florin-rada/grm-back/internal/models/keycloak"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// keycloakStubs holds per-test replacements for the Keycloak seams. stubKeycloak
// installs them and restores the originals via t.Cleanup; a nil stub fails the test if called.
type keycloakStubs struct {
	validate func(string) error
	refresh  func(string) (*gocloak.JWT, error)
	userInfo func(string) (*gocloak.UserInfo, error)
}

func stubKeycloak(t *testing.T, s keycloakStubs) {
	t.Helper()
	origValidate, origRefresh, origUserInfo := validateToken, refreshToken, getUserInfo
	t.Cleanup(func() {
		validateToken, refreshToken, getUserInfo = origValidate, origRefresh, origUserInfo
	})
	validateToken = func(tok string) error {
		if s.validate == nil {
			t.Errorf("unexpected call to validateToken(%q)", tok)
			return errors.New("unexpected call")
		}
		return s.validate(tok)
	}
	refreshToken = func(tok string) (*gocloak.JWT, error) {
		if s.refresh == nil {
			t.Errorf("unexpected call to refreshToken(%q)", tok)
			return nil, errors.New("unexpected call")
		}
		return s.refresh(tok)
	}
	getUserInfo = func(tok string) (*gocloak.UserInfo, error) {
		if s.userInfo == nil {
			t.Errorf("unexpected call to getUserInfo(%q)", tok)
			return nil, errors.New("unexpected call")
		}
		return s.userInfo(tok)
	}
}

// newLoginRouter serves GET /p through CheckLoginMidleware. The session values
// in seed are written by a pre-handler before the middleware runs. handlerRan
// records whether the protected handler was reached.
func newLoginRouter(seed map[string]any, handlerRan *bool) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(sessions.Sessions("s", cookie.NewStore([]byte("k"))))
	seedMW := func(c *gin.Context) {
		sess := sessions.Default(c)
		for k, v := range seed {
			sess.Set(k, v)
		}
		sess.Save()
		c.Next()
	}
	r.GET("/p", seedMW, CheckLoginMidleware(), func(c *gin.Context) {
		*handlerRan = true
		c.Status(http.StatusOK)
	})
	return r
}

func TestCheckLoginMiddleware_NoSession_AbortsWith401(t *testing.T) {
	stubKeycloak(t, keycloakStubs{})
	handlerRan := false
	r := newLoginRouter(nil, &handlerRan)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/p", nil))

	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.False(t, handlerRan)
}

func TestCheckLoginMiddleware_InvalidToken_Aborts(t *testing.T) {
	stubKeycloak(t, keycloakStubs{
		validate: func(string) error { return errors.New("bad") },
	})
	handlerRan := false
	r := newLoginRouter(map[string]any{"access_token": "x"}, &handlerRan)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/p", nil))

	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.False(t, handlerRan)
}

func TestCheckLoginMiddleware_ExpiredAndRefreshFails_Aborts(t *testing.T) {
	refreshCalled := false
	stubKeycloak(t, keycloakStubs{
		validate: func(string) error { return keycloak.ErrExpiredToken },
		refresh: func(tok string) (*gocloak.JWT, error) {
			refreshCalled = true
			require.Equal(t, "r", tok)
			return nil, errors.New("refresh failed")
		},
	})
	handlerRan := false
	r := newLoginRouter(map[string]any{"access_token": "x", "refresh_token": "r"}, &handlerRan)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/p", nil))

	require.True(t, refreshCalled)
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.False(t, handlerRan)
}
