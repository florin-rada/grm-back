package database

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
)

func TestIsRetryable(t *testing.T) {
	require.True(t, IsRetryable(fmt.Errorf("x: %w", &mysql.MySQLError{Number: 1213})))
	require.True(t, IsRetryable(&mysql.MySQLError{Number: 1205}))
	require.False(t, IsRetryable(&mysql.MySQLError{Number: 1062}))
	require.False(t, IsRetryable(errors.New("boom")))
	require.False(t, IsRetryable(nil))
}
