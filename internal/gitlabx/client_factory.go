package gitlabx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"golang.org/x/oauth2"

	gl "gitlab.com/gitlab-org/api/client-go/v2"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/services/credentials"
)

// refreshWindow is how close to expiry an OAuth token is refreshed.
const refreshWindow = 60 * time.Second

// CredentialStore is the persistence the factory needs.
type CredentialStore interface {
	Get(ctx context.Context, userID uint64) (*credentials.Credentials, error)
	CompareAndSwapOAuth(ctx context.Context, userID uint64, tok *oauth2.Token, prevUpdatedAt time.Time) (bool, error)
}

// ClientFactory builds GitLab clients for users.
type ClientFactory struct {
	store CredentialStore
	oauth *oauth2.Config
	now   func() time.Time
}

// NewClientFactory returns a factory. A nil now means time.Now.
func NewClientFactory(store CredentialStore, oauth *oauth2.Config, now func() time.Time) *ClientFactory {
	if now == nil {
		now = time.Now
	}
	return &ClientFactory{store: store, oauth: oauth, now: now}
}

// ForUser returns a client for the user and the instance URL it talks to. A
// PAT wins over OAuth. An OAuth token within 60 s of expiry is refreshed and
// written back with a compare-and-swap; when another writer got there first the
// stored token is used instead. apperr.ErrNoGitlabCredentials if the user has
// neither.
func (f *ClientFactory) ForUser(ctx context.Context, userID uint64) (*gl.Client, string, error) {
	c, err := f.store.Get(ctx, userID)
	if err != nil {
		if errors.Is(err, apperr.ErrNotFound) {
			return nil, "", apperr.ErrNoGitlabCredentials
		}
		return nil, "", err
	}
	if c.PAT != "" {
		cl, err := f.ForToken(c.PATInstanceURL, c.PAT, false)
		return cl, c.PATInstanceURL, err
	}
	if c.OAuthAccessToken == "" && c.OAuthRefreshToken == "" {
		return nil, "", apperr.ErrNoGitlabCredentials
	}

	access := c.OAuthAccessToken
	if c.OAuthRefreshToken != "" && (access == "" || (c.OAuthExpiresAt != nil && c.OAuthExpiresAt.Before(f.now().Add(refreshWindow)))) {
		access, err = f.refresh(ctx, userID, c)
		if err != nil {
			return nil, "", err
		}
	}
	cl, err := f.ForToken(c.InstanceURL, access, true)
	return cl, c.InstanceURL, err
}

// refresh exchanges the refresh token and stores the result. It returns the
// access token to use.
func (f *ClientFactory) refresh(ctx context.Context, userID uint64, c *credentials.Credentials) (string, error) {
	stale := &oauth2.Token{RefreshToken: c.OAuthRefreshToken, Expiry: f.now().Add(-time.Hour)}
	tok, err := f.oauth.TokenSource(ctx, stale).Token()
	if err != nil {
		// GitLab refresh tokens are single-use: if another process refreshed
		// first, ours is now invalid. Use what they stored when the row moved.
		if again, gerr := f.store.Get(ctx, userID); gerr == nil &&
			!again.UpdatedAt.Equal(c.UpdatedAt) && again.OAuthAccessToken != "" {
			return again.OAuthAccessToken, nil
		}
		return "", apperr.Wrap(apperr.ErrUpstream, "gitlab token refresh failed", err)
	}
	if tok.RefreshToken == "" {
		tok.RefreshToken = c.OAuthRefreshToken
	}
	swapped, err := f.store.CompareAndSwapOAuth(ctx, userID, tok, c.UpdatedAt)
	if err != nil {
		return "", fmt.Errorf("store refreshed gitlab token: %w", err)
	}
	if swapped {
		return tok.AccessToken, nil
	}
	// Someone else refreshed first: use what they stored.
	again, err := f.store.Get(ctx, userID)
	if err != nil {
		if errors.Is(err, apperr.ErrNotFound) {
			return "", apperr.ErrNoGitlabCredentials
		}
		return "", err
	}
	if again.OAuthAccessToken == "" {
		return "", apperr.ErrNoGitlabCredentials
	}
	return again.OAuthAccessToken, nil
}

// ForToken builds a client for an explicit token. oauth selects bearer OAuth
// authentication instead of a personal access token header.
func (f *ClientFactory) ForToken(instanceURL, token string, oauth bool) (*gl.Client, error) {
	if instanceURL == "" {
		// gl.WithBaseURL("") would silently fall back to gitlab.com and send
		// the token there.
		return nil, errors.New("create gitlab client: empty instance URL")
	}
	var (
		cl  *gl.Client
		err error
	)
	opts := []gl.ClientOptionFunc{gl.WithBaseURL(instanceURL), gl.WithHTTPClient(newHTTPClient())}
	if oauth {
		cl, err = gl.NewOAuthClient(token, opts...)
	} else {
		cl, err = gl.NewClient(token, opts...)
	}
	if err != nil {
		// The error names the URL, never the token.
		return nil, fmt.Errorf("create gitlab client: %w", err)
	}
	return cl, nil
}

// OAuthConfig builds the OAuth2 configuration for the GitLab application.
func OAuthConfig(cfg config.GitLab) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		RedirectURL:  cfg.RedirectURL,
		Scopes:       []string{"read_user", "read_api"},
		Endpoint: oauth2.Endpoint{
			AuthURL:   cfg.AuthURL,
			TokenURL:  cfg.TokenURL,
			AuthStyle: oauth2.AuthStyleInParams,
		},
	}
}

// httpTimeout bounds every GitLab API call.
const httpTimeout = 30 * time.Second

// newHTTPClient returns the HTTP client for GitLab calls. Redirects to another
// host are not followed: Go forwards custom headers such as Private-Token on
// redirects, so following one could send the token to a third party.
func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: httpTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("gitlab: too many redirects")
			}
			if req.URL.Host != via[0].URL.Host || req.URL.Scheme != via[0].URL.Scheme {
				// Stop here and hand back the 3xx itself: the caller sees an
				// error status, nothing is sent to the other host, and the
				// retrying transport has no transport error to retry.
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}
