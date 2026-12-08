package teams_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/services/teams"
)

// Validation runs before any store access, so nil collaborators are safe.
func TestService_ValidatesNameAndDescription(t *testing.T) {
	s := teams.NewService(nil, nil)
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
