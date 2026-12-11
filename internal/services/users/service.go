// Package users resolves external logins to local users and persists them.
package users

import (
	"context"
	"errors"
	"strings"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
)

// ExternalIdentity is what an identity provider reports about a person.
type ExternalIdentity struct {
	Provider      string // "keycloak" | "gitlab"
	KeycloakSub   string // set when Provider == "keycloak"
	GitlabUserID  int64  // set when Provider == "gitlab"
	Email         string
	EmailVerified bool
	Username      string
	FullName      string
}

type store interface {
	FindByID(ctx context.Context, id uint64) (*user.User, error)
	FindByKeycloakSub(ctx context.Context, sub string) (*user.User, error)
	FindByGitlabID(ctx context.Context, id int64) (*user.User, error)
	FindByEmail(ctx context.Context, email string) (*user.User, error)
	UpdateIdentity(ctx context.Context, u *user.User) error
	CreateWithPersonalTeam(ctx context.Context, u *user.User) (team.Team, error)
}

// Service holds the user use cases.
type Service struct{ repo store }

func NewService(repo store) *Service { return &Service{repo: repo} }

// Get returns the user with the given id (apperr.ErrNotFound if absent).
func (s *Service) Get(ctx context.Context, id uint64) (*user.User, error) {
	return s.repo.FindByID(ctx, id)
}

// ResolveLogin maps an external identity to a local user, linking accounts by
// verified email and creating the user (and personal team) when new (ADR-0005).
func (s *Service) ResolveLogin(ctx context.Context, id ExternalIdentity) (*user.User, error) {
	id.Email = strings.ToLower(strings.TrimSpace(id.Email))
	if id.Email == "" {
		return nil, apperr.Validation("identity has no email")
	}
	if id.Username == "" {
		id.Username, _, _ = strings.Cut(id.Email, "@")
	}

	u, err := s.findByProvider(ctx, id)
	if err == nil {
		u.Username = id.Username
		if id.FullName != "" {
			u.FullName = id.FullName
		}
		if err := s.repo.UpdateIdentity(ctx, u); err != nil {
			return nil, err
		}
		return u, nil
	}
	if !errors.Is(err, apperr.ErrNotFound) {
		return nil, err
	}

	u, err = s.findByEmail(ctx, id)
	if err == nil {
		return u, nil
	}
	if !errors.Is(err, apperr.ErrNotFound) {
		return nil, err
	}

	nu := &user.User{Email: id.Email, Username: id.Username, FullName: id.FullName}
	setProviderID(nu, id)
	_, createErr := s.repo.CreateWithPersonalTeam(ctx, nu)
	if createErr == nil {
		return nu, nil
	}
	if !database.IsUniqueViolation(createErr) {
		return nil, createErr
	}

	// A concurrent login created the row first: retry the lookups once.
	u, err = s.findByProvider(ctx, id)
	if err == nil {
		return u, nil
	}
	if !errors.Is(err, apperr.ErrNotFound) {
		return nil, err
	}
	u, err = s.findByEmail(ctx, id)
	if err == nil {
		return u, nil
	}
	if errors.Is(err, apperr.ErrNotFound) {
		return nil, createErr
	}
	return nil, err
}

func (s *Service) findByProvider(ctx context.Context, id ExternalIdentity) (*user.User, error) {
	switch id.Provider {
	case "keycloak":
		return s.repo.FindByKeycloakSub(ctx, id.KeycloakSub)
	case "gitlab":
		return s.repo.FindByGitlabID(ctx, id.GitlabUserID)
	}
	return nil, apperr.Validation("unknown provider: " + id.Provider)
}

// findByEmail returns the user owning the email, linking the provider id when
// the email is verified. An unverified match is a conflict, never linked.
func (s *Service) findByEmail(ctx context.Context, id ExternalIdentity) (*user.User, error) {
	u, err := s.repo.FindByEmail(ctx, id.Email)
	if err != nil {
		return nil, err
	}
	if !id.EmailVerified {
		return nil, apperr.Wrap(apperr.ErrConflict, "email in use; log in with the other provider to link", nil)
	}
	if hasDifferentProviderID(u, id) {
		return nil, apperr.Wrap(apperr.ErrConflict, "email belongs to an account linked to another "+id.Provider+" identity", nil)
	}
	setProviderID(u, id)
	if err := s.repo.UpdateIdentity(ctx, u); err != nil {
		return nil, err
	}
	return u, nil
}

func setProviderID(u *user.User, id ExternalIdentity) {
	switch id.Provider {
	case "keycloak":
		sub := id.KeycloakSub
		u.KeycloakSub = &sub
	case "gitlab":
		gid := id.GitlabUserID
		u.GitlabUserID = &gid
	}
}

func hasDifferentProviderID(u *user.User, id ExternalIdentity) bool {
	switch id.Provider {
	case "keycloak":
		return u.KeycloakSub != nil && *u.KeycloakSub != id.KeycloakSub
	case "gitlab":
		return u.GitlabUserID != nil && *u.GitlabUserID != id.GitlabUserID
	}
	return false
}
