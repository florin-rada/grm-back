package auth_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-contrib/sessions/cookie"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/controllers/auth"
	"github.com/florin-rada/grm-back/internal/httpapi"
)

func kcRouter(cfg config.Keycloak) http.Handler {
	return httpapi.NewRouter(httpapi.Deps{
		Config:     &config.Config{},
		Sessions:   cookie.NewStore([]byte("test-secret")),
		Registrars: auth.KeycloakRegistrars(cfg, nil, nil),
	})
}

func TestKeycloakRoutesAbsentWhenDisabled(t *testing.T) {
	h := kcRouter(config.Keycloak{Enabled: false})
	for _, p := range []string{"/api/v1/auth/keycloak/login", "/api/v1/auth/keycloak/register"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, p, strings.NewReader(`{}`)))
		require.Equal(t, http.StatusNotFound, w.Code, p)
	}
}

func TestKeycloakRoutesPresentWhenEnabled(t *testing.T) {
	h := kcRouter(config.Keycloak{Enabled: true})
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/keycloak/login", strings.NewReader(`{}`))
	r.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(w, r)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
}
