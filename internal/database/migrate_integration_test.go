//go:build integration

package database_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/testutil"
	"github.com/florin-rada/grm-back/migrations"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func TestMigrations_UpDownUp(t *testing.T) {
	db := testutil.NewDB(t) // already migrated up
	ctx := context.Background()
	require.NoError(t, database.RequireVersion(db.PublicSQL, database.ExpectedPublicVersion))
	require.NoError(t, database.Migrate(ctx, db.PublicSQL, migrations.Public, "public", database.Down, 0))
	require.Error(t, database.RequireVersion(db.PublicSQL, database.ExpectedPublicVersion))
	require.NoError(t, database.Migrate(ctx, db.PublicSQL, migrations.Public, "public", database.Up, 0))
	var n int
	require.NoError(t, db.PublicSQL.QueryRow("SELECT COUNT(*) FROM offers WHERE is_default_offer").Scan(&n))
	require.Equal(t, 1, n)
}

func TestRequireVersion_Dirty(t *testing.T) {
	db := testutil.NewDB(t)
	_, err := db.PublicSQL.Exec("UPDATE schema_migrations SET dirty=1")
	require.NoError(t, err)
	err = database.RequireVersion(db.PublicSQL, database.ExpectedPublicVersion)
	require.ErrorContains(t, err, "dirty")
}

func TestRequireVersion_Missing(t *testing.T) {
	empty := testutil.NewEmptyDB(t)
	err := database.RequireVersion(empty, database.ExpectedPublicVersion)
	require.ErrorContains(t, err, "migrate up")
}

func TestVersion_ReportsApplied(t *testing.T) {
	ctx := context.Background()
	db := testutil.NewDB(t)
	version, dirty, applied, err := database.Version(ctx, db.PublicSQL)
	require.NoError(t, err)
	require.True(t, applied)
	require.EqualValues(t, 1, version)
	require.False(t, dirty)

	_, _, applied, err = database.Version(ctx, testutil.NewEmptyDB(t))
	require.NoError(t, err)
	require.False(t, applied)
}

func TestOffers_SecondDefaultRejected(t *testing.T) {
	db := testutil.NewDB(t)
	_, err := db.PublicSQL.Exec("INSERT INTO offers (name, max_runners, currency, is_default_offer) VALUES ('second', 1, 'EUR', TRUE)")
	require.Error(t, err)
	require.ErrorContains(t, err, "Duplicate entry")
}
