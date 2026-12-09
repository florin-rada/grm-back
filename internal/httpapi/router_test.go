package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type reg struct{ called *bool }

func (r reg) Register(public, authed *gin.RouterGroup) {
	authed.GET("/x", func(c *gin.Context) { *r.called = true; httpapi.OK(c, 200, "x") })
	public.GET("/pub", func(c *gin.Context) { httpapi.OK(c, 200, "pub") })
}

func testDeps(called *bool) httpapi.Deps {
	cfg := &config.Config{}
	cfg.HTTP.CORSOrigins = []string{"http://localhost:5173"}
	return httpapi.Deps{
		Config:     cfg,
		Sessions:   cookie.NewStore([]byte("0123456789abcdef0123456789abcdef")),
		Registrars: []httpapi.RouteRegistrar{reg{called}},
	}
}

func get(r http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestRouter_Health(t *testing.T) {
	var called bool
	w := get(httpapi.NewRouter(testDeps(&called)), "/api/v1/health")
	require.Equal(t, 200, w.Code)
	require.JSONEq(t, `{"data":{"status":"ok"}}`, w.Body.String())
}

func TestRouter_AuthedDeniedByDefault(t *testing.T) {
	var called bool
	r := httpapi.NewRouter(testDeps(&called))
	w := get(r, "/api/v1/x")
	require.Equal(t, 401, w.Code)
	require.False(t, called)
	require.Equal(t, 200, get(r, "/api/v1/pub").Code)
}

func TestRouter_AuthedWithAuth(t *testing.T) {
	var called bool
	d := testDeps(&called)
	d.Auth = func(c *gin.Context) { httpapi.SetCurrentUser(c, &user.User{ID: 9}); c.Next() }
	w := get(httpapi.NewRouter(d), "/api/v1/x")
	require.Equal(t, 200, w.Code)
	require.True(t, called)
}

func TestRouter_CORS(t *testing.T) {
	var called bool
	r := httpapi.NewRouter(testDeps(&called))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, "http://localhost:5173", w.Header().Get("Access-Control-Allow-Origin"))
}

func TestCurrentUser(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	_, ok := httpapi.CurrentUser(c)
	require.False(t, ok)
	require.Panics(t, func() { httpapi.UserID(c) })
	httpapi.SetCurrentUser(c, &user.User{ID: 4})
	require.Equal(t, uint64(4), httpapi.UserID(c))
}
