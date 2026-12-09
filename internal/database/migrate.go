package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"

	_ "github.com/go-sql-driver/mysql" // registers the "mysql" database/sql driver
	"github.com/golang-migrate/migrate/v4"
	migratemysql "github.com/golang-migrate/migrate/v4/database/mysql"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// Direction selects whether Migrate applies or reverts migrations.
type Direction int

const (
	Up Direction = iota
	Down
)

// Migrate applies the migrations found under path in fsys to db. db must have
// been opened with multiStatements=true. steps is used only for Down: it is
// the number of migrations to revert, and 0 means all of them. Migrate
// returns nil when there is nothing to do. db is left open.
func Migrate(ctx context.Context, db *sql.DB, fsys fs.FS, path string, direction Direction, steps int) error {
	if steps < 0 {
		return fmt.Errorf("migrate: steps must not be negative, got %d", steps)
	}
	src, err := iofs.New(fsys, path)
	if err != nil {
		return fmt.Errorf("migrate: open source %q: %w", path, err)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		_ = src.Close()
		return fmt.Errorf("migrate: get connection: %w", err)
	}
	// WithConnection (unlike WithInstance) leaves db open when the migrator closes.
	drv, err := migratemysql.WithConnection(ctx, conn, &migratemysql.Config{})
	if err != nil {
		_ = conn.Close()
		_ = src.Close()
		return fmt.Errorf("migrate: open driver: %w", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "mysql", drv)
	if err != nil {
		_ = drv.Close()
		_ = src.Close()
		return fmt.Errorf("migrate: init: %w", err)
	}
	defer m.Close()

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			select {
			case m.GracefulStop <- true:
			default:
			}
		case <-done:
		}
	}()

	switch {
	case direction == Up:
		err = m.Up()
	case steps == 0:
		err = m.Down()
	default:
		err = m.Steps(-steps)
	}
	if err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("migrate %s: %w", path, err)
	}
	return nil
}
