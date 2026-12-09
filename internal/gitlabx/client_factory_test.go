package gitlabx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	gl "gitlab.com/gitlab-org/api/client-go/v2"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/gitlabx/gitlabtest"
	"github.com/florin-rada/grm-back/internal/services/credentials"
)

type fakeStore struct {
	creds   []*credentials.Credentials // successive Get results; the last repeats
	gets    int
	casOK   bool
	casToks []*oauth2.Token
	casPrev []time.Time
}

func (s *fakeStore) Get(_ context.Context, _ uint64) (*credentials.Credentials, error) {
	if len(s.creds) == 0 {
		return nil, apperr.ErrNotFound
	}
	i := s.gets
	if i >= len(s.creds) {
		i = len(s.creds) - 1
	}
	s.gets++
	c := *s.creds[i]
	return &c, nil
}

func (s *fakeStore) CompareAndSwapOAuth(_ context.Context, _ uint64, tok *oauth2.Token, prev time.Time) (bool, error) {
	s.casToks = append(s.casToks, tok)
	s.casPrev = append(s.casPrev, prev)
	return s.casOK, nil
}

func newFactory(f *gitlabtest.Fake, st CredentialStore, now time.Time) *ClientFactory {
	cfg := &oauth2.Config{
		ClientID: "id", ClientSecret: "secret",
		Endpoint: oauth2.Endpoint{TokenURL: f.TokenURL(), AuthStyle: oauth2.AuthStyleInParams},
	}
	return NewClientFactory(st, cfg, func() time.Time { return now })
}

func tokenPosts(f *gitlabtest.Fake) int {
	n := 0
	for _, r := range f.Requests() {
		if r.Method == http.MethodPost && r.URL.Path == "/oauth/token" {
			n++
		}
	}
	return n
}

func TestClientFactory_PrefersPAT(t *testing.T) {
	f := gitlabtest.New(t)
	exp := time.Now().Add(time.Hour)
	st := &fakeStore{creds: []*credentials.Credentials{{
		UserID: 1, InstanceURL: "https://other.example/api/v4", OAuthAccessToken: "oa", OAuthRefreshToken: "or", OAuthExpiresAt: &exp,
		PAT: "pat", PATInstanceURL: f.URL(),
	}}}
	cl, inst, err := newFactory(f, st, time.Now()).ForUser(context.Background(), 1)
	require.NoError(t, err)
	assert.Equal(t, f.URL()+"/", cl.BaseURL().String())
	assert.Equal(t, f.URL(), inst)
	assert.Zero(t, tokenPosts(f))
}

func TestClientFactory_RefreshesExpiring(t *testing.T) {
	f := gitlabtest.New(t)
	f.SetToken("newA", "newR", 7200)
	f.SetUser(gl.User{ID: 9, Username: "u9"})
	now := time.Now()
	exp := now.Add(30 * time.Second)
	prev := now.Add(-time.Hour).Truncate(time.Millisecond)
	st := &fakeStore{casOK: true, creds: []*credentials.Credentials{{
		UserID: 1, InstanceURL: f.URL(), OAuthAccessToken: "oldA", OAuthRefreshToken: "oldR", OAuthExpiresAt: &exp, UpdatedAt: prev,
	}}}
	cl, _, err := newFactory(f, st, now).ForUser(context.Background(), 1)
	require.NoError(t, err)
	assert.Equal(t, 1, tokenPosts(f))
	require.Len(t, st.casToks, 1)
	assert.Equal(t, "newA", st.casToks[0].AccessToken)
	assert.Equal(t, "newR", st.casToks[0].RefreshToken)
	assert.Equal(t, prev, st.casPrev[0])

	u, _, err := cl.Users.CurrentUser()
	require.NoError(t, err)
	assert.Equal(t, int64(9), u.ID)
	last := f.Requests()[len(f.Requests())-1]
	assert.Equal(t, "Bearer newA", last.Header.Get("Authorization"))
}

func TestClientFactory_RefreshCASLost(t *testing.T) {
	f := gitlabtest.New(t)
	f.SetToken("mineA", "mineR", 7200)
	now := time.Now()
	exp := now.Add(30 * time.Second)
	later := now.Add(time.Hour)
	st := &fakeStore{casOK: false, creds: []*credentials.Credentials{
		{UserID: 1, InstanceURL: f.URL(), OAuthAccessToken: "oldA", OAuthRefreshToken: "oldR", OAuthExpiresAt: &exp},
		{UserID: 1, InstanceURL: f.URL(), OAuthAccessToken: "theirA", OAuthRefreshToken: "theirR", OAuthExpiresAt: &later},
	}}
	cl, _, err := newFactory(f, st, now).ForUser(context.Background(), 1)
	require.NoError(t, err)
	assert.Equal(t, 2, st.gets)
	assert.Equal(t, 1, tokenPosts(f))

	_, _, err = cl.Users.CurrentUser()
	require.NoError(t, err)
	last := f.Requests()[len(f.Requests())-1]
	assert.Equal(t, "Bearer theirA", last.Header.Get("Authorization"))
}

func TestClientFactory_NoCredentials(t *testing.T) {
	f := gitlabtest.New(t)
	for name, st := range map[string]*fakeStore{
		"no row":    {},
		"empty row": {creds: []*credentials.Credentials{{UserID: 1}}},
	} {
		_, _, err := newFactory(f, st, time.Now()).ForUser(context.Background(), 1)
		assert.ErrorIs(t, err, apperr.ErrNoGitlabCredentials, name)
	}
}

func TestIsAuthError(t *testing.T) {
	assert.True(t, IsAuthError(&gl.ErrorResponse{StatusCode: 401}))
	assert.True(t, IsAuthError(&gl.ErrorResponse{Response: &http.Response{StatusCode: 403}}))
	assert.False(t, IsAuthError(&gl.ErrorResponse{StatusCode: 404}))
	assert.False(t, IsAuthError(nil))
	assert.False(t, IsAuthError(errors.New("boom")))
	wrapped := errors.Join(errors.New("ctx"), &gl.ErrorResponse{StatusCode: 401})
	assert.True(t, IsAuthError(wrapped))
}

// Another process refreshed first, so our single-use refresh token is rejected:
// use the token they stored instead of failing.
func TestClientFactory_RefreshFailsButRowMoved_UsesStored(t *testing.T) {
	f := gitlabtest.New(t)
	f.FailNext("/oauth/token", 400)
	now := time.Now()
	exp := now.Add(30 * time.Second)
	later := now.Add(time.Hour)
	st := &fakeStore{creds: []*credentials.Credentials{
		{UserID: 1, InstanceURL: f.URL(), OAuthAccessToken: "oldA", OAuthRefreshToken: "oldR", OAuthExpiresAt: &exp, UpdatedAt: now.Add(-time.Minute)},
		{UserID: 1, InstanceURL: f.URL(), OAuthAccessToken: "theirA", OAuthRefreshToken: "theirR", OAuthExpiresAt: &later, UpdatedAt: now},
	}}
	_, _, err := newFactory(f, st, now).ForUser(context.Background(), 1)
	require.NoError(t, err)
	assert.Equal(t, 2, st.gets)
	assert.Empty(t, st.casToks)
}

func TestClientFactory_RefreshFailsRowUnchanged_Upstream(t *testing.T) {
	f := gitlabtest.New(t)
	f.FailNext("/oauth/token", 400)
	now := time.Now()
	exp := now.Add(30 * time.Second)
	st := &fakeStore{creds: []*credentials.Credentials{
		{UserID: 1, InstanceURL: f.URL(), OAuthAccessToken: "oldA", OAuthRefreshToken: "oldR", OAuthExpiresAt: &exp, UpdatedAt: now},
	}}
	_, _, err := newFactory(f, st, now).ForUser(context.Background(), 1)
	require.ErrorIs(t, err, apperr.ErrUpstream)
	assert.NotContains(t, err.Error(), "oldR")
}

func TestClientFactory_PATWithoutInstance_Errors(t *testing.T) {
	f := gitlabtest.New(t)
	st := &fakeStore{creds: []*credentials.Credentials{{UserID: 1, PAT: "glpat-x"}}}
	_, _, err := newFactory(f, st, time.Now()).ForUser(context.Background(), 1)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "glpat-x")
}

// A PAT must not follow a redirect to another host (Private-Token would be
// forwarded there).
func TestForToken_RefusesCrossHostRedirect(t *testing.T) {
	var leaked atomic.Bool
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Private-Token") != "" {
			leaked.Store(true)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":1}`))
	}))
	t.Cleanup(evil.Close)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(redirector.Close)

	f := NewClientFactory(&fakeStore{}, &oauth2.Config{}, time.Now)
	cl, err := f.ForToken(redirector.URL+"/api/v4", "glpat-secret", false)
	require.NoError(t, err)
	_, _, err = cl.Users.CurrentUser()
	require.Error(t, err)
	require.False(t, leaked.Load(), "token was sent to the redirect target")
}
