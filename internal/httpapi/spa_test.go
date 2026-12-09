package httpapi_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func spaRouter(t *testing.T, withIndex bool) http.Handler {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "static")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "assets"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "secret.txt"), []byte("SECRET"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("DOTENV"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("APPJS"), 0o644))
	if withIndex {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("INDEX"), 0o644))
	}
	called := false
	d := testDeps(&called)
	d.Config.HTTP.StaticDir = dir
	return httpapi.NewRouter(d)
}

func TestSPA_Fallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := spaRouter(t, true)
	cases := []struct {
		method, path string
		status       int
		body         string
	}{
		{"GET", "/assets/app.js", 200, "APPJS"},
		{"GET", "/teams/42", 200, "INDEX"},
		{"GET", "/api/v1/nope", 404, `"not_found"`},
		{"GET", "/api", 404, `"not_found"`},
		{"POST", "/teams", 404, `"not_found"`},
		{"GET", "/../secret.txt", 404, `"not_found"`},
		{"GET", "/%2e%2e/secret.txt", 404, `"not_found"`},
		{"GET", "/.env", 200, "INDEX"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/", nil)
			req.URL.Path = strings.ReplaceAll(tc.path, "%2e", ".")
			req.URL.RawPath = tc.path
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code)
			require.Contains(t, w.Body.String(), tc.body)
			require.NotContains(t, w.Body.String(), "SECRET")
			require.NotContains(t, w.Body.String(), "DOTENV")
		})
	}
}

func TestSPA_MissingIndex_JSON404(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := spaRouter(t, false)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/somewhere", nil))
	require.Equal(t, 404, w.Code)
	require.Contains(t, w.Body.String(), `"not_found"`)
}

func TestFail_WrappedEOF_IsInternal(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, err := range []error{fmt.Errorf("db: %w", io.ErrUnexpectedEOF), fmt.Errorf("net: %w", io.EOF)} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/", nil)
		httpapi.Fail(c, err)
		require.Equal(t, 500, w.Code)
		require.NotContains(t, w.Body.String(), "db:")
	}
}

func TestFail_EmptyBody_Is422(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/", strings.NewReader(""))
	c.Request.Header.Set("Content-Type", "application/json")
	var v struct {
		Name string `json:"name"`
	}
	httpapi.Fail(c, c.ShouldBindJSON(&v))
	require.Equal(t, 422, w.Code)
	require.Contains(t, w.Body.String(), "request body is empty or truncated")
}

func TestNewRouter_EmptyCORSOrigins_NoPanic(t *testing.T) {
	called := false
	d := testDeps(&called)
	d.Config.HTTP.CORSOrigins = nil
	require.NotPanics(t, func() { httpapi.NewRouter(d) })
}
