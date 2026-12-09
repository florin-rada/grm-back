//go:build integration

package credentials_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/crypto"
	"github.com/florin-rada/grm-back/internal/services/credentials"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func newRepo(t *testing.T) (*credentials.Repository, *testutil.TestDB) {
	t.Helper()
	db := testutil.NewDB(t)
	key := bytes.Repeat([]byte{7}, 32)
	s, err := crypto.NewSealer(key)
	require.NoError(t, err)
	return credentials.NewRepository(db.Private, s), db
}

func TestCredentials_RoundTripEncrypted(t *testing.T) {
	ctx := context.Background()
	repo, db := newRepo(t)
	exp := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)

	require.NoError(t, repo.SaveOAuth(ctx, 5, "https://gitlab.example/api/v4", &oauth2.Token{AccessToken: "access-secret", RefreshToken: "refresh-secret", Expiry: exp}))
	require.NoError(t, repo.SetPAT(ctx, 5, "https://gitlab.example/api/v4", "pat-secret"))

	var raw struct {
		Acc, Ref, PAT []byte
	}
	require.NoError(t, db.Private.Raw("SELECT oauth_access_token_enc AS acc, oauth_refresh_token_enc AS ref, pat_enc AS pat FROM gitlab_credentials WHERE user_id = 5").Scan(&raw).Error)
	for _, b := range [][]byte{raw.Acc, raw.Ref, raw.PAT} {
		require.NotEmpty(t, b)
	}
	assert.NotContains(t, string(raw.Acc), "access-secret")
	assert.NotContains(t, string(raw.Ref), "refresh-secret")
	assert.NotContains(t, string(raw.PAT), "pat-secret")

	c, err := repo.Get(ctx, 5)
	require.NoError(t, err)
	assert.Equal(t, "access-secret", c.OAuthAccessToken)
	assert.Equal(t, "refresh-secret", c.OAuthRefreshToken)
	assert.Equal(t, "pat-secret", c.PAT)
	assert.Equal(t, "https://gitlab.example/api/v4", c.InstanceURL)
	assert.Equal(t, "https://gitlab.example/api/v4", c.PATInstanceURL)
	require.NotNil(t, c.OAuthExpiresAt)
	assert.True(t, exp.Equal(*c.OAuthExpiresAt))

	require.NoError(t, repo.ClearPAT(ctx, 5))
	c, err = repo.Get(ctx, 5)
	require.NoError(t, err)
	assert.Empty(t, c.PAT)
	assert.Equal(t, "access-secret", c.OAuthAccessToken)

	require.NoError(t, repo.Delete(ctx, 5))
	_, err = repo.Get(ctx, 5)
	assert.ErrorIs(t, err, apperr.ErrNotFound)
}

func TestCredentials_CASStaleFails(t *testing.T) {
	ctx := context.Background()
	repo, _ := newRepo(t)
	require.NoError(t, repo.SaveOAuth(ctx, 6, "https://gitlab.example/api/v4", &oauth2.Token{AccessToken: "a0", RefreshToken: "r0"}))
	c0, err := repo.Get(ctx, 6)
	require.NoError(t, err)

	ok, err := repo.CompareAndSwapOAuth(ctx, 6, &oauth2.Token{AccessToken: "a1", RefreshToken: "r1"}, c0.UpdatedAt)
	require.NoError(t, err)
	assert.True(t, ok)

	// A second writer holding the old updated_at loses.
	ok, err = repo.CompareAndSwapOAuth(ctx, 6, &oauth2.Token{AccessToken: "a2", RefreshToken: "r2"}, c0.UpdatedAt)
	require.NoError(t, err)
	assert.False(t, ok)

	c1, err := repo.Get(ctx, 6)
	require.NoError(t, err)
	assert.Equal(t, "a1", c1.OAuthAccessToken)
	assert.True(t, c1.UpdatedAt.After(c0.UpdatedAt))
}
