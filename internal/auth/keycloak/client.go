// Package keycloak is the Keycloak client used for password login and
// registration (ADR-0005). Errors never carry passwords or tokens.
package keycloak

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Nerzal/gocloak/v12"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/config"
)

// Tokens are the tokens Keycloak issued. They stay server-side.
type Tokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int
}

// UserInfo is the OIDC userinfo of the logged-in user.
type UserInfo struct {
	Sub               string
	Email             string
	PreferredUsername string
	Name              string
	EmailVerified     bool
}

// Client is the Keycloak operations the application needs.
type Client interface {
	// Login returns apperr.ErrUnauthorized for invalid credentials.
	Login(ctx context.Context, username, password string) (*Tokens, error)
	Refresh(ctx context.Context, refreshToken string) (*Tokens, error)
	Introspect(ctx context.Context, accessToken string) (active bool, err error)
	UserInfo(ctx context.Context, accessToken string) (*UserInfo, error)
	// Register returns apperr.ErrConflict for a duplicate user.
	Register(ctx context.Context, email, password, firstName, lastName string) (sub string, err error)
}

type gocloakClient struct {
	gc  *gocloak.GoCloak
	cfg config.Keycloak
}

// NewGocloakClient returns a Client backed by gocloak.
func NewGocloakClient(cfg config.Keycloak) Client {
	return &gocloakClient{gc: gocloak.NewClient(cfg.Host), cfg: cfg}
}

// upstream wraps err without leaking request data: only the status/message
// Keycloak returned is kept (gocloak errors do not include credentials).
func upstream(err error) error {
	return apperr.Wrap(apperr.ErrKeycloakUpstream, "keycloak error", err)
}

// isBadGrant reports whether Keycloak rejected the user's credentials or
// token: 401, or 400 with OAuth error invalid_grant (disabled user, revoked
// or expired refresh token). Other 4xx (e.g. unauthorized_client from a wrong
// client secret) are configuration problems and stay upstream errors.
func isBadGrant(err error) bool {
	var ae *gocloak.APIError
	if !errors.As(err, &ae) {
		return false
	}
	return ae.Code == http.StatusUnauthorized ||
		(ae.Code == http.StatusBadRequest && strings.Contains(ae.Message, "invalid_grant"))
}

func apiCode(err error) int {
	var ae *gocloak.APIError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return 0
}

func toTokens(j *gocloak.JWT) *Tokens {
	return &Tokens{AccessToken: j.AccessToken, RefreshToken: j.RefreshToken, ExpiresIn: j.ExpiresIn}
}

func (g *gocloakClient) Login(ctx context.Context, username, password string) (*Tokens, error) {
	j, err := g.gc.Login(ctx, g.cfg.ClientID, g.cfg.Secret, g.cfg.Realm, username, password)
	if err != nil {
		if isBadGrant(err) {
			return nil, apperr.ErrUnauthorized
		}
		return nil, upstream(err)
	}
	return toTokens(j), nil
}

func (g *gocloakClient) Refresh(ctx context.Context, refreshToken string) (*Tokens, error) {
	j, err := g.gc.RefreshToken(ctx, refreshToken, g.cfg.ClientID, g.cfg.Secret, g.cfg.Realm)
	if err != nil {
		if isBadGrant(err) {
			return nil, apperr.ErrUnauthorized
		}
		return nil, upstream(err)
	}
	return toTokens(j), nil
}

func (g *gocloakClient) Introspect(ctx context.Context, accessToken string) (bool, error) {
	res, err := g.gc.RetrospectToken(ctx, accessToken, g.cfg.ClientID, g.cfg.Secret, g.cfg.Realm)
	if err != nil {
		return false, upstream(err)
	}
	return res != nil && res.Active != nil && *res.Active, nil
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (g *gocloakClient) UserInfo(ctx context.Context, accessToken string) (*UserInfo, error) {
	ui, err := g.gc.GetUserInfo(ctx, accessToken, g.cfg.Realm)
	if err != nil {
		if apiCode(err) == http.StatusUnauthorized {
			return nil, apperr.ErrUnauthorized
		}
		return nil, upstream(err)
	}
	if ui.Sub == nil || *ui.Sub == "" {
		return nil, apperr.Wrap(apperr.ErrKeycloakUpstream, "keycloak error", errors.New("userinfo without sub"))
	}
	return &UserInfo{
		Sub:               str(ui.Sub),
		Email:             str(ui.Email),
		PreferredUsername: str(ui.PreferredUsername),
		Name:              str(ui.Name),
		EmailVerified:     ui.EmailVerified != nil && *ui.EmailVerified,
	}, nil
}

func (g *gocloakClient) Register(ctx context.Context, email, password, firstName, lastName string) (string, error) {
	// Admin token via the master realm's admin-cli client credentials, as in
	// the legacy implementation.
	adm, err := g.gc.GetToken(ctx, "master", gocloak.TokenOptions{
		ClientID:     gocloak.StringP("admin-cli"),
		GrantType:    gocloak.StringP("client_credentials"),
		ClientSecret: &g.cfg.AdminCLISecret,
	})
	if err != nil {
		return "", upstream(err)
	}
	enabled, temporary, credType := true, false, "password"
	sub, err := g.gc.CreateUser(ctx, adm.AccessToken, g.cfg.Realm, gocloak.User{
		Username:  &email,
		Email:     &email,
		FirstName: &firstName,
		LastName:  &lastName,
		Enabled:   &enabled,
		Credentials: &[]gocloak.CredentialRepresentation{
			{Type: &credType, Value: &password, Temporary: &temporary},
		},
	})
	if err != nil {
		switch apiCode(err) {
		case http.StatusConflict:
			return "", apperr.ErrConflict
		case http.StatusBadRequest: // e.g. the realm's password policy rejected it
			return "", apperr.Validation("registration rejected by the identity provider (check the password policy)")
		}
		return "", upstream(err)
	}
	return sub, nil
}
