//go:build integration

package database_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/testutil"
)

// Times read through NewPool are UTC whatever the process's local zone is,
// through database/sql and through GORM.
func TestPool_ScansTimestamptzAsUTC(t *testing.T) {
	time.Local = time.FixedZone("UTC+3", 3*60*60) // not UTC, so a local-zone scan would show
	db := testutil.NewDB(t)

	var viaSQL time.Time
	require.NoError(t, db.PublicSQL.QueryRow("SELECT now()").Scan(&viaSQL))
	require.Equal(t, time.UTC, viaSQL.Location())

	var viaGorm struct{ T time.Time }
	require.NoError(t, db.Public.Raw("SELECT now() AS t").Scan(&viaGorm).Error)
	require.Equal(t, time.UTC, viaGorm.T.Location())
}
