package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"

	"github.com/golang-migrate/migrate/v4"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// Direction selects whether Migrate applies or reverts migrations.
type Direction int

const (
	Up Direction = iota
	Down
)

// Migrate applies the migrations found under path in fsys to db. steps is used only for Down: it is
// the number of migrations to revert, and 0 means all of them. Migrate
// returns nil when there is nothing to do. db is left open.
//
// golang-migrate's pgx driver closes the *sql.DB it is given when the migrator
// closes, so Migrate hands it a private pool opened with the same connection
// settings as db instead (see privatePool) and db stays usable afterwards.
// Migration files may hold several statements: pgx sends a query without
// arguments through the simple protocol, which allows that.
func Migrate(ctx context.Context, db *sql.DB, fsys fs.FS, path string, direction Direction, steps int) error {
	if steps < 0 {
		return fmt.Errorf("migrate: steps must not be negative, got %d", steps)
	}
	src, err := iofs.New(fsys, path)
	if err != nil {
		return fmt.Errorf("migrate: open source %q: %w", path, err)
	}
	pool, err := privatePool(ctx, db)
	if err != nil {
		_ = src.Close()
		return fmt.Errorf("migrate: %w", err)
	}
	// The driver owns pool from here on and closes it in drv.Close.
	drv, err := migratepgx.WithInstance(pool, &migratepgx.Config{})
	if err != nil {
		_ = pool.Close()
		_ = src.Close()
		return fmt.Errorf("migrate: open driver: %w", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "pgx5", drv)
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

// privatePool opens a new *sql.DB that connects like db does, by reading the
// pgx connection settings off one of db's connections. The caller owns it.
func privatePool(ctx context.Context, db *sql.DB) (*sql.DB, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("get connection: %w", err)
	}
	defer conn.Close()
	var cfg *pgx.ConnConfig
	err = conn.Raw(func(driverConn any) error {
		c, ok := driverConn.(*stdlib.Conn)
		if !ok {
			return fmt.Errorf("unsupported database driver connection %T (want pgx)", driverConn)
		}
		cfg = c.Conn().Config().Copy()
		return nil
	})
	if err != nil {
		return nil, err
	}
	pool := stdlib.OpenDB(*cfg)
	// The migrator holds one connection for its whole run (advisory lock,
	// version bookkeeping and statements all use it).
	pool.SetMaxOpenConns(2)
	return pool, nil
}
