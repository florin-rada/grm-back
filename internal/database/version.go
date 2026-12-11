package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Schema versions this build of the code expects.
const (
	ExpectedPublicVersion  uint = 4
	ExpectedPrivateVersion uint = 2
)

// Version reads the applied schema version without modifying the database.
// applied is false when no migration has run yet (missing or empty
// schema_migrations table).
func Version(ctx context.Context, db *sql.DB) (version uint, dirty bool, applied bool, err error) {
	err = db.QueryRowContext(ctx, "SELECT version, dirty FROM schema_migrations").Scan(&version, &dirty)
	switch {
	case isNoSuchTable(err), errors.Is(err, sql.ErrNoRows):
		return 0, false, false, nil
	case err != nil:
		return 0, false, false, fmt.Errorf("read schema version: %w", err)
	}
	return version, dirty, true, nil
}

// RequireVersion checks that db has been migrated to exactly version want and
// is not dirty. The server and synchronizer call it at start-up instead of
// migrating.
func RequireVersion(db *sql.DB, want uint) error {
	version, dirty, applied, err := Version(context.Background(), db)
	switch {
	case err != nil:
		return err
	case !applied:
		return fmt.Errorf("database has no applied migrations (want version %d); run: migrate up", want)
	case dirty:
		return fmt.Errorf("database schema is dirty at version %d; fix it manually, then run: migrate up", version)
	case version != want:
		return fmt.Errorf("database schema is at version %d, want %d; run: migrate up", version, want)
	}
	return nil
}

// isNoSuchTable reports whether err is PostgreSQL's undefined_table (42P01).
// Version runs outside a transaction, so the failed statement aborts nothing.
func isNoSuchTable(err error) bool { return SQLState(err) == codeUndefinedTable }
