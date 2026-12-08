//go:build integration && testauth

package testutil

import (
	"github.com/florin-rada/grm-back/internal/httpapi"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// LoginAs starts a session for userID through the testauth-only login route
// and returns the session cookie. The handler must include the GitLab auth
// controller's registrar and be built with -tags testauth.
func LoginAs(t *testing.T, h http.Handler, userID uint64) *http.Cookie {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/_test/login/"+strconv.FormatUint(userID, 10), nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	require.Equal(t, http.StatusNoContent, w.Code, "testauth login route (build with -tags testauth)")
	for _, c := range w.Result().Cookies() {
		if c.Name == httpapi.SessionName {
			return c
		}
	}
	require.FailNow(t, "no "+httpapi.SessionName+" cookie in login response")
	return nil
}
