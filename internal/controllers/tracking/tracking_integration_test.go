//go:build integration

package tracking_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/controllers/tracking"
	"github.com/florin-rada/grm-back/internal/httpapi"
	model "github.com/florin-rada/grm-back/internal/models/tracking"
	svc "github.com/florin-rada/grm-back/internal/services/tracking"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func newRouter(t *testing.T) (http.Handler, *testutil.TestDB) {
	db := testutil.NewDB(t)
	store := cookie.NewStore([]byte("test-secret"))
	store.Options(sessions.Options{Path: "/", MaxAge: int(time.Hour.Seconds()), HttpOnly: true})
	r := httpapi.NewRouter(httpapi.Deps{
		Config:     &config.Config{},
		Sessions:   store,
		Registrars: []httpapi.RouteRegistrar{tracking.New(svc.NewRepository(db.Public))},
	})
	return r, db
}

func post(r http.Handler, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tracking", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestTracking_PostEvent(t *testing.T) {
	r, db := newRouter(t)
	w := post(r, `{"action":"visit","target":"/"}`)
	require.Equal(t, http.StatusNoContent, w.Code)
	var n int64
	require.NoError(t, db.Public.Model(&model.Event{}).Count(&n).Error)
	require.EqualValues(t, 1, n)
	found := false
	for _, c := range w.Result().Cookies() {
		found = found || c.Name == httpapi.SessionName
	}
	require.True(t, found, "GILMO_SESSION cookie expected")
}

func TestTracking_PostEvent_Invalid(t *testing.T) {
	r, _ := newRouter(t)
	require.Equal(t, http.StatusUnprocessableEntity, post(r, `{"action":"bogus"}`).Code)
	require.Equal(t, http.StatusUnprocessableEntity, post(r, ``).Code)
}
