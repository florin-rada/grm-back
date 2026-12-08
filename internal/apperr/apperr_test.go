package apperr_test

import (
	"database/sql"
	"testing"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/stretchr/testify/require"
)

func TestWrap_IsMatchesSentinel(t *testing.T) {
	err := apperr.Wrap(apperr.ErrNotFound, "team not found", sql.ErrNoRows)
	require.ErrorIs(t, err, apperr.ErrNotFound)
	require.ErrorIs(t, err, sql.ErrNoRows)
	var ae *apperr.Error
	require.ErrorAs(t, err, &ae)
	require.Equal(t, 404, ae.Status)
	require.Equal(t, "team not found", ae.Message)
}

func TestValidation(t *testing.T) {
	err := apperr.Validation("bad page")
	require.ErrorIs(t, err, apperr.ErrValidation)
}
