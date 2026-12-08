package database

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/go-sql-driver/mysql"
)

// Schema versions this build of the code expects.
const (
	ExpectedPublicVersion  uint = 1
	ExpectedPrivateVersion uint = 1
)

const errNoSuchTable = 1146 // MySQL ER_NO_SUCH_TABLE

// RequireVersion checks that db has been migrated to exactly version want and
// is not dirty. The server and synchronizer call it at start-up instead of
// migrating.
func RequireVersion(db *sql.DB, want uint) error {
	var version uint
	var dirty bool
	err := db.QueryRow("SELECT version, dirty FROM schema_migrations").Scan(&version, &dirty)
	switch {
	case isNoSuchTable(err), errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("database has no applied migrations (want version %d); run: migrate up", want)
	case err != nil:
		return fmt.Errorf("read schema version: %w", err)
	case dirty:
		return fmt.Errorf("database schema is dirty at version %d; fix it manually, then run: migrate up", version)
	case version != want:
		return fmt.Errorf("database schema is at version %d, want %d; run: migrate up", version, want)
	}
	return nil
}

func isNoSuchTable(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == errNoSuchTable
}
