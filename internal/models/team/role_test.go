package team_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/team"
)

func TestRole_AtLeast(t *testing.T) {
	require.True(t, team.RoleOwner.AtLeast(team.RoleAdmin))
	require.True(t, team.RoleAdmin.AtLeast(team.RoleMember))
	require.True(t, team.RoleOwner.AtLeast(team.RoleOwner))
	require.False(t, team.RoleMember.AtLeast(team.RoleAdmin))
	require.False(t, team.Role("").AtLeast(team.RoleMember))
}

func TestParseRole_Unknown(t *testing.T) {
	_, err := team.ParseRole("root")
	require.ErrorIs(t, err, apperr.ErrValidation)
	r, err := team.ParseRole("admin")
	require.NoError(t, err)
	require.Equal(t, team.RoleAdmin, r)
}
