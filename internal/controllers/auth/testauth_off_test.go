//go:build !testauth

package auth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-contrib/sessions/cookie"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/controllers/auth"
	"github.com/florin-rada/grm-back/internal/httpapi"
)

// The tag is !testauth because with the tag the route exists on purpose.
func TestTestAuthRouteAbsentInDefaultBuild(t *testing.T) {
	r := httpapi.NewRouter(httpapi.Deps{
		Config:     &config.Config{},
		Sessions:   cookie.NewStore([]byte("test-secret")),
		Registrars: []httpapi.RouteRegistrar{auth.NewGitLabController(config.GitLab{}, nil, nil, nil, nil)},
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/_test/login/1", nil))
	require.Equal(t, http.StatusNotFound, w.Code)
}
