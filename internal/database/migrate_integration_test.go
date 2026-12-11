//go:build integration

package database_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/models/costmodel"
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
	_, err := db.PublicSQL.Exec("UPDATE schema_migrations SET dirty = true")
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
	require.EqualValues(t, database.ExpectedPublicVersion, version)
	require.False(t, dirty)

	_, _, applied, err = database.Version(ctx, testutil.NewEmptyDB(t))
	require.NoError(t, err)
	require.False(t, applied)
}

func TestOffers_SecondDefaultRejected(t *testing.T) {
	db := testutil.NewDB(t)
	_, err := db.PublicSQL.Exec("INSERT INTO offers (name, max_runners, currency, is_default_offer) VALUES ('second', 1, 'EUR', TRUE)")
	require.Error(t, err)
	require.True(t, database.IsUniqueViolation(err))
	require.Equal(t, "uq_offers_default", database.ConstraintName(err))
}

func TestCostModelsMigration_UniqueScope(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner := testutil.User(t, db)
	tm := testutil.Team(t, db, owner)

	perTag := func(m *costmodel.CostModel) {
		tag := "docker"
		m.Type, m.TeamID, m.Tag, m.CreatedBy = costmodel.TypePerTag, &tm.ID, &tag, owner.ID
	}
	first := testutil.CostModel(t, db, perTag)
	require.Equal(t, first.ComputeScopeKey(), first.ScopeKey)

	dup := costmodel.CostModel{Rate: first.Rate, Currency: first.Currency}
	perTag(&dup)
	require.True(t, database.IsUniqueViolation(db.Create(&dup).Error))

	// Only one global model is allowed in total, whatever its currency.
	testutil.CostModel(t, db, func(m *costmodel.CostModel) { m.CreatedBy = owner.ID })
	g := costmodel.CostModel{Type: costmodel.TypeGlobal, Rate: first.Rate, Currency: "EUR", CreatedBy: owner.ID}
	require.True(t, database.IsUniqueViolation(db.Create(&g).Error))

	// Tags that differ only in case are distinct scopes (scope_key is compared case-sensitively).
	upper := costmodel.CostModel{Rate: first.Rate, Currency: first.Currency}
	perTag(&upper)
	tagUpper := "Docker"
	upper.Tag = &tagUpper
	require.NoError(t, db.Create(&upper).Error)

	// A rate/currency update and a Save keep scope_key correct.
	require.NoError(t, db.Model(&first).Updates(map[string]any{"rate": "2.5", "currency": "EUR"}).Error)
	var got costmodel.CostModel
	require.NoError(t, db.First(&got, first.ID).Error)
	require.Equal(t, got.ComputeScopeKey(), got.ScopeKey)
	got.Currency = "GBP"
	require.NoError(t, db.Save(&got).Error)
	require.NoError(t, db.First(&got, first.ID).Error)
	require.Equal(t, got.ComputeScopeKey(), got.ScopeKey)
}
