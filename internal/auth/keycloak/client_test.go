package keycloak

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/config"
)

const (
	testPassword = "Sup3r-Secret!"
	testToken    = "refresh-tok-xyz"
)

// fakeKC answers the token and users endpoints with canned statuses/bodies.
type fakeKC struct {
	tokenStatus int
	tokenBody   string
	usersStatus int
}

func (f *fakeKC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, "/protocol/openid-connect/token"):
		w.WriteHeader(f.tokenStatus)
		_, _ = w.Write([]byte(f.tokenBody))
	case strings.HasSuffix(r.URL.Path, "/users") && r.Method == http.MethodPost:
		if f.usersStatus == http.StatusCreated {
			w.Header().Set("Location", "http://kc/admin/realms/grm/users/new-sub")
		}
		w.WriteHeader(f.usersStatus)
		_ = json.NewEncoder(w).Encode(map[string]string{"errorMessage": "x"})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newTestClient(t *testing.T, f *fakeKC) Client {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return NewGocloakClient(config.Keycloak{Host: srv.URL, ClientID: "grm", Realm: "grm", Secret: "s", AdminCLISecret: "a"})
}

const okToken = `{"access_token":"a","refresh_token":"r","expires_in":300}`

func TestGocloak_Login_StatusMapping(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   *apperr.Error
	}{
		{"wrong password 401", 401, `{"error":"invalid_grant","error_description":"Invalid user credentials"}`, apperr.ErrUnauthorized},
		{"disabled user 400 invalid_grant", 400, `{"error":"invalid_grant","error_description":"Account disabled"}`, apperr.ErrUnauthorized},
		{"wrong client secret 400", 400, `{"error":"unauthorized_client","error_description":"Invalid client secret"}`, apperr.ErrKeycloakUpstream},
		{"server error", 500, `{}`, apperr.ErrKeycloakUpstream},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kc := newTestClient(t, &fakeKC{tokenStatus: tc.status, tokenBody: tc.body})
			_, err := kc.Login(context.Background(), "alice", testPassword)
			require.ErrorIs(t, err, tc.want)
			require.NotContains(t, err.Error(), testPassword)
		})
	}
}

func TestGocloak_Login_OK(t *testing.T) {
	kc := newTestClient(t, &fakeKC{tokenStatus: 200, tokenBody: okToken})
	tok, err := kc.Login(context.Background(), "alice", testPassword)
	require.NoError(t, err)
	require.Equal(t, "r", tok.RefreshToken)
}

func TestGocloak_Refresh_RevokedIsUnauthorized(t *testing.T) {
	kc := newTestClient(t, &fakeKC{tokenStatus: 400, tokenBody: `{"error":"invalid_grant","error_description":"Token is not active"}`})
	_, err := kc.Refresh(context.Background(), testToken)
	require.ErrorIs(t, err, apperr.ErrUnauthorized)
	require.NotContains(t, err.Error(), testToken)
}

func TestGocloak_Register_StatusMapping(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   *apperr.Error
	}{
		{"duplicate", 409, apperr.ErrConflict},
		{"policy rejected", 400, apperr.ErrValidation},
		{"server error", 500, apperr.ErrKeycloakUpstream},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kc := newTestClient(t, &fakeKC{tokenStatus: 200, tokenBody: okToken, usersStatus: tc.status})
			_, err := kc.Register(context.Background(), "a@x.com", testPassword, "A", "B")
			require.ErrorIs(t, err, tc.want)
			require.NotContains(t, err.Error(), testPassword)
		})
	}
}

func TestGocloak_Register_OK(t *testing.T) {
	kc := newTestClient(t, &fakeKC{tokenStatus: 200, tokenBody: okToken, usersStatus: http.StatusCreated})
	sub, err := kc.Register(context.Background(), "a@x.com", testPassword, "A", "B")
	require.NoError(t, err)
	require.Equal(t, "new-sub", sub)
}

func TestGocloak_Register_AdminTokenFails_Upstream(t *testing.T) {
	kc := newTestClient(t, &fakeKC{tokenStatus: 401, tokenBody: `{"error":"unauthorized_client"}`})
	_, err := kc.Register(context.Background(), "a@x.com", testPassword, "A", "B")
	require.ErrorIs(t, err, apperr.ErrKeycloakUpstream)
}
