package httpapi_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func init() { gin.SetMode(gin.TestMode) }

func run(t *testing.T, h gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	r := gin.New()
	r.GET("/", h)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	return w
}

func TestFail_AppErr(t *testing.T) {
	w := run(t, func(c *gin.Context) {
		httpapi.Fail(c, apperr.Wrap(apperr.ErrNotFound, "team not found", nil))
	})
	require.Equal(t, 404, w.Code)
	require.JSONEq(t, `{"error":{"code":"not_found","message":"team not found"}}`, w.Body.String())
}

func TestFail_Unknown_NoLeak(t *testing.T) {
	w := run(t, func(c *gin.Context) { httpapi.Fail(c, errors.New("dial tcp 10.0.0.5: secret")) })
	require.Equal(t, 500, w.Code)
	require.NotContains(t, w.Body.String(), "10.0.0.5")
	require.JSONEq(t, `{"error":{"code":"internal","message":"internal error"}}`, w.Body.String())
}

func TestFail_GormNotFound(t *testing.T) {
	w := run(t, func(c *gin.Context) { httpapi.Fail(c, gorm.ErrRecordNotFound) })
	require.Equal(t, 404, w.Code)
	require.Contains(t, w.Body.String(), `"not_found"`)
}

func TestFail_BindingError(t *testing.T) {
	w := run(t, func(c *gin.Context) {
		var v struct {
			N int `json:"n" binding:"required"`
		}
		httpapi.Fail(c, c.ShouldBindJSON(&v))
	})
	require.Equal(t, 422, w.Code)
	require.Contains(t, w.Body.String(), `"validation_failed"`)
}

func TestOK(t *testing.T) {
	w := run(t, func(c *gin.Context) { httpapi.OK(c, 201, gin.H{"a": 1}) })
	require.Equal(t, 201, w.Code)
	require.JSONEq(t, `{"data":{"a":1}}`, w.Body.String())
}

func TestList_EmptyIsArray(t *testing.T) {
	w := run(t, func(c *gin.Context) { httpapi.List(c, []int(nil), 0, httpapi.Page{Page: 1, PerPage: 25}) })
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"data":[]`)
	require.JSONEq(t, `{"data":[],"meta":{"page":1,"per_page":25,"total":0}}`, w.Body.String())
}
