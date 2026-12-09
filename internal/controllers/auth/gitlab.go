package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	gl "gitlab.com/gitlab-org/api/client-go/v2"
	"golang.org/x/oauth2"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/gitlabx"
	"github.com/florin-rada/grm-back/internal/services/credentials"
	"github.com/florin-rada/grm-back/internal/services/users"
)

// Error codes appended to the post-login redirect as ?login_error=<code>.
const (
	errInvalidState   = "invalid_state"
	errExchangeFailed = "exchange_failed"
	errGitlab         = "gitlab_error"
	errEmailConflict  = "email_conflict"
	errInternal       = "internal"
)

// GitLabController handles the GitLab OAuth (PKCE) login.
type GitLabController struct {
	cfg     config.GitLab
	oauth   *oauth2.Config
	users   *users.Service
	creds   *credentials.Repository
	factory *gitlabx.ClientFactory
}

// NewGitLabController returns the controller.
func NewGitLabController(cfg config.GitLab, oauth *oauth2.Config, usersSvc *users.Service, creds *credentials.Repository, factory *gitlabx.ClientFactory) *GitLabController {
	// OAuth credentials are stored under the same normalized instance URL the
	// personal-token path uses, so one GitLab never gets two instance_url
	// values (trailing slash, letter case, missing /api/v4).
	if u, err := gitlabx.NormalizeInstanceURL(cfg.APIURL); err == nil {
		cfg.APIURL = u
	}
	return &GitLabController{cfg: cfg, oauth: oauth, users: usersSvc, creds: creds, factory: factory}
}

// Register implements httpapi.RouteRegistrar.
func (g *GitLabController) Register(public, _ *gin.RouterGroup) {
	public.GET("/auth/gitlab/login", g.login)
	public.GET("/auth/gitlab/callback", g.callback)
	registerTestRoutes(public)
}

func randomState() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (g *GitLabController) login(c *gin.Context) {
	state, err := randomState()
	if err != nil {
		slog.Error("gitlab login: generate state", "error", database.RedactError(err))
		g.redirectError(c, errInternal)
		return
	}
	verifier := oauth2.GenerateVerifier()

	s := sessions.Default(c)
	s.Set(sessOAuthState, state)
	s.Set(sessOAuthVerifier, verifier)
	if err := s.Save(); err != nil {
		slog.Error("gitlab login: save session", "error", database.RedactError(err))
		g.redirectError(c, errInternal)
		return
	}
	c.Redirect(http.StatusFound, g.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)))
}

func (g *GitLabController) callback(c *gin.Context) {
	s := sessions.Default(c)
	wantState, _ := s.Get(sessOAuthState).(string)
	verifier, _ := s.Get(sessOAuthVerifier).(string)
	// Single use, whatever happens next.
	s.Delete(sessOAuthState)
	s.Delete(sessOAuthVerifier)
	if err := s.Save(); err != nil {
		slog.Error("gitlab callback: save session", "error", database.RedactError(err))
		g.redirectError(c, errInternal)
		return
	}

	gotState := c.Query("state")
	if wantState == "" || verifier == "" || gotState == "" ||
		subtle.ConstantTimeCompare([]byte(gotState), []byte(wantState)) != 1 {
		g.redirectError(c, errInvalidState)
		return
	}

	code := c.Query("code")
	if code == "" {
		g.redirectError(c, errExchangeFailed)
		return
	}
	ctx := c.Request.Context()
	tok, err := g.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		// The error text can quote the upstream body; log only the status.
		status := 0
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.Response != nil {
			status = re.Response.StatusCode
		}
		slog.Warn("gitlab callback: code exchange failed", "upstream_status", status)
		g.redirectError(c, errExchangeFailed)
		return
	}

	uid, code2 := g.finishLogin(ctx, tok)
	if code2 != "" {
		g.redirectError(c, code2)
		return
	}
	if err := startSession(c, uid, "gitlab"); err != nil {
		slog.Error("gitlab callback: start session", "error", database.RedactError(err))
		g.redirectError(c, errInternal)
		return
	}
	c.Redirect(http.StatusFound, g.cfg.PostLoginRedirect)
}

// finishLogin fetches the GitLab user, resolves the local user and stores the
// token. It returns the user id, or a login_error code.
func (g *GitLabController) finishLogin(ctx context.Context, tok *oauth2.Token) (uint64, string) {
	cl, err := g.factory.ForToken(g.cfg.APIURL, tok.AccessToken, true)
	if err != nil {
		slog.Error("gitlab callback: build client", "error", database.RedactError(err))
		return 0, errInternal
	}
	u, _, err := cl.Users.CurrentUser(gl.WithContext(ctx))
	if err != nil {
		slog.Warn("gitlab callback: current user failed", "error", database.RedactError(err))
		return 0, errGitlab
	}
	usr, err := g.users.ResolveLogin(ctx, users.ExternalIdentity{
		Provider:      "gitlab",
		GitlabUserID:  u.ID,
		Email:         u.Email,
		EmailVerified: u.ConfirmedAt != nil,
		Username:      u.Username,
		FullName:      u.Name,
	})
	if err != nil {
		if errors.Is(err, apperr.ErrConflict) {
			return 0, errEmailConflict
		}
		slog.Error("gitlab callback: resolve login", "error", database.RedactError(err))
		return 0, errInternal
	}
	if err := g.creds.SaveOAuth(ctx, usr.ID, g.cfg.APIURL, tok); err != nil {
		slog.Error("gitlab callback: save credentials", "error", database.RedactError(err), "user_id", usr.ID)
		return 0, errInternal
	}
	return usr.ID, ""
}

// redirectError sends the browser to the post-login URL with the error code.
func (g *GitLabController) redirectError(c *gin.Context, code string) {
	target := g.cfg.PostLoginRedirect
	u, err := url.Parse(target)
	if err != nil {
		slog.Error("invalid POST_LOGIN_REDIRECT", "error", database.RedactError(err))
		c.Status(http.StatusInternalServerError)
		return
	}
	q := u.Query()
	q.Set("login_error", code)
	u.RawQuery = q.Encode()
	c.Redirect(http.StatusFound, u.String())
}
