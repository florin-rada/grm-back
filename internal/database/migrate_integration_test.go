//go:build integration

package database_test

import (
	"testing"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/migrations"
)

// TODO(task 4): switch to testutil's throwaway database. Until then this runs
// against the database in the DB_* environment, which must be empty.
func TestMigrateUpDownUp(t *testing.T) {
	cfg, err := config.LoadDB()
	if err != nil {
		t.Skip("database env not set:", err)
	}
	db, err := database.OpenSQL(cfg.PublicDB, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()

	if err := database.RequireVersion(db, database.ExpectedPublicVersion); err == nil {
		t.Fatal("expected error before migrating")
	}
	for range 2 { // second Up is a no-op
		if err := database.Migrate(ctx, db, migrations.Public, "public", database.Up, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := database.RequireVersion(db, database.ExpectedPublicVersion); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM offers WHERE is_default_offer").Scan(&n); err != nil || n != 1 {
		t.Fatalf("default offer count = %d, err = %v", n, err)
	}
	if err := database.Migrate(ctx, db, migrations.Public, "public", database.Down, 0); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, db, migrations.Public, "public", database.Up, 0); err != nil {
		t.Fatal(err)
	}
}
