//go:build integration

package httpapi_test

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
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

func newStoreRouter(t *testing.T) (*gin.Engine, *testutil.TestDB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := testutil.NewDB(t)
	quit := make(chan struct{})
	t.Cleanup(func() { close(quit) })
	store := httpapi.NewSessionStore(db.Private, config.Session{
		Secret: "0123456789abcdef0123456789abcdef", MaxAge: time.Hour,
	}, quit)
	r := gin.New()
	r.Use(sessions.Sessions(httpapi.SessionName, store))
	return r, db
}

func lastCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	cs := w.Result().Cookies()
	require.NotEmpty(t, cs)
	return cs[len(cs)-1]
}

// A session id from before login must not survive into the logged-in
// session, and the old id must no longer resolve to anything.
func TestRotateSessionID_NewIDOldRowGone(t *testing.T) {
	r, db := newStoreRouter(t)
	r.GET("/pre", func(c *gin.Context) {
		s := sessions.Default(c)
		s.Set("state", "x")
		require.NoError(t, s.Save())
	})
	r.GET("/login", func(c *gin.Context) {
		require.NoError(t, httpapi.RotateSessionID(c))
		s := sessions.Default(c)
		s.Clear()
		s.Set("uid", "5")
		require.NoError(t, s.Save())
	})
	r.GET("/who", func(c *gin.Context) {
		v, _ := sessions.Default(c).Get("uid").(string)
		c.String(200, v)
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/pre", nil))
	pre := lastCookie(t, w)

	req := httptest.NewRequest("GET", "/login", nil)
	req.AddCookie(pre)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	post := lastCookie(t, w)
	require.NotEqual(t, pre.Value, post.Value)
	require.Positive(t, post.MaxAge)

	var n int64
	require.NoError(t, db.Private.Table("sessions").Count(&n).Error)
	require.Equal(t, int64(1), n, "the pre-login row is deleted")

	for c, want := range map[*http.Cookie]string{pre: "", post: "5"} {
		req := httptest.NewRequest("GET", "/who", nil)
		req.AddCookie(c)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, want, w.Body.String())
	}
}

// Session values are encrypted at rest: a stored token is not readable in
// the sessions table.
func TestSessionStore_ValuesEncrypted(t *testing.T) {
	r, db := newStoreRouter(t)
	r.GET("/", func(c *gin.Context) {
		s := sessions.Default(c)
		s.Set("kc_rt", "refresh-token-plaintext")
		require.NoError(t, s.Save())
	})
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	var data []string
	require.NoError(t, db.Private.Table("sessions").Pluck("data", &data).Error)
	require.Len(t, data, 1)
	// securecookie layout: base64("name|date|base64(value)|mac"). A signed-only
	// store leaves value as the gob of the map, plaintext included; an
	// encrypting store leaves ciphertext.
	outer, err := base64.URLEncoding.DecodeString(data[0])
	require.NoError(t, err)
	parts := strings.SplitN(string(outer), "|", 3) // the binary mac may contain '|'
	require.Len(t, parts, 3, "date|value|mac")
	value, err := base64.URLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	require.NotContains(t, string(value), "refresh-token-plaintext")
	require.NotContains(t, string(value), "kc_rt")
}
