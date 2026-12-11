package database

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

func TestIsRetryable(t *testing.T) {
	require.True(t, IsRetryable(fmt.Errorf("x: %w", &pgconn.PgError{Code: "40P01"})))
	require.True(t, IsRetryable(&pgconn.PgError{Code: "40001"}))
	require.True(t, IsRetryable(&pgconn.PgError{Code: "55P03"}))
	require.False(t, IsRetryable(&pgconn.PgError{Code: "23505"}))
	require.False(t, IsRetryable(errors.New("boom")))
	require.False(t, IsRetryable(nil))
}

func TestConstraintViolationHelpers(t *testing.T) {
	uniq := fmt.Errorf("wrap: %w", &pgconn.PgError{Code: "23505", ConstraintName: "uq_users_email"})
	require.True(t, IsUniqueViolation(uniq))
	require.False(t, IsForeignKeyViolation(uniq))
	require.Equal(t, "uq_users_email", ConstraintName(uniq))
	require.Equal(t, "23505", SQLState(uniq))

	fk := &pgconn.PgError{Code: "23503", ConstraintName: "fk_teams_owner"}
	require.True(t, IsForeignKeyViolation(fk))
	require.False(t, IsUniqueViolation(fk))

	require.False(t, IsUniqueViolation(nil))
	require.False(t, IsUniqueViolation(errors.New("boom")))
	require.Equal(t, "", ConstraintName(errors.New("boom")))
	require.Equal(t, "", SQLState(nil))
}
