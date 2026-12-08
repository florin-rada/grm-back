package teams_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/services/teams"
)

// Validation runs before any store access, so nil collaborators are safe.
func TestService_ValidatesNameAndDescription(t *testing.T) {
	s := teams.NewService(nil, nil, nil)
	ctx := context.Background()
	for _, name := range []string{"", "   ", strings.Repeat("é", 101)} {
		_, err := s.Create(ctx, 1, name, "")
		require.ErrorIs(t, err, apperr.ErrValidation, "name %q", name)
		_, err = s.Update(ctx, 1, 1, name, "")
		require.ErrorIs(t, err, apperr.ErrValidation, "name %q", name)
	}
	_, err := s.Create(ctx, 1, "ok", strings.Repeat("x", 1001))
	require.ErrorIs(t, err, apperr.ErrValidation)
}

func TestService_MemberRoleValidation(t *testing.T) {
	s := teams.NewService(nil, nil, nil)
	ctx := context.Background()
	for _, r := range []team.Role{team.RoleOwner, "", "root"} {
		_, err := s.AddMember(ctx, 1, 1, "a@b.c", r)
		require.ErrorIs(t, err, apperr.ErrValidation, "role %q", r)
	}
	_, err := s.AddMember(ctx, 1, 1, "  ", team.RoleMember)
	require.ErrorIs(t, err, apperr.ErrValidation)
	require.ErrorIs(t, s.ChangeRole(ctx, 1, 1, 2, "root"), apperr.ErrValidation)
}
