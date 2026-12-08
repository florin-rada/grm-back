//go:build integration

package httpapi_test

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

// The store must work on the table from private migration 000002 without
// creating anything itself.
func TestSessionStore_PersistsInMigratedTable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testutil.NewDB(t)
	quit := make(chan struct{})
	t.Cleanup(func() { close(quit) })
	store := httpapi.NewSessionStore(db.Private, config.Session{
		Secret: "0123456789abcdef0123456789abcdef", MaxAge: time.Hour,
	}, quit)

	r := gin.New()
	r.Use(sessions.Sessions(httpapi.SessionName, store))
	r.GET("/", func(c *gin.Context) {
		s := sessions.Default(c)
		s.Set("k", "v")
		require.NoError(t, s.Save())
		c.Status(204)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	require.Equal(t, 204, w.Code)
	require.Contains(t, w.Header().Get("Set-Cookie"), httpapi.SessionName+"=")

	var n int64
	require.NoError(t, db.Private.Table("sessions").Count(&n).Error)
	require.Equal(t, int64(1), n)
}
