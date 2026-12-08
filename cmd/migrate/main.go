// Command migrate applies schema migrations and manages admin users.
//
//	migrate [-db public|private|all] up | down N | version | admin grant <email> | admin revoke <email>
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"strconv"

	"github.com/golang-migrate/migrate/v4"
	migratemysql "github.com/golang-migrate/migrate/v4/database/mysql"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/migrations"
)

const usage = "usage: migrate [-db public|private|all] up | down N | version | admin grant <email> | admin revoke <email>"

type cmdArgs struct {
	db          string // public, private or all
	cmd         string // up, down, version or admin
	steps       int    // down only
	adminAction string // admin only: grant or revoke
	email       string // admin only
}

// parseArgs parses the command line (without the program name).
func parseArgs(args []string) (cmdArgs, error) {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	db := fs.String("db", "all", "database: public, private or all")
	if err := fs.Parse(args); err != nil {
		return cmdArgs{}, fmt.Errorf("%w\n%s", err, usage)
	}
	if *db != "public" && *db != "private" && *db != "all" {
		return cmdArgs{}, fmt.Errorf("invalid -db %q: want public, private or all", *db)
	}
	rest := fs.Args()
	if len(rest) == 0 {
		return cmdArgs{}, errors.New(usage)
	}
	out := cmdArgs{db: *db, cmd: rest[0]}
	rest = rest[1:]
	switch out.cmd {
	case "up", "version":
		if len(rest) != 0 {
			return cmdArgs{}, fmt.Errorf("%s takes no arguments", out.cmd)
		}
	case "down":
		if len(rest) != 1 {
			return cmdArgs{}, errors.New("down requires N")
		}
		n, err := strconv.Atoi(rest[0])
		if err != nil || n < 1 {
			return cmdArgs{}, fmt.Errorf("down requires N as a positive integer, got %q", rest[0])
		}
		out.steps = n
	case "admin":
		if len(rest) != 2 || (rest[0] != "grant" && rest[0] != "revoke") {
			return cmdArgs{}, errors.New("usage: migrate admin grant|revoke <email>")
		}
		out.adminAction, out.email = rest[0], rest[1]
	default:
		return cmdArgs{}, fmt.Errorf("unknown command %q\n%s", out.cmd, usage)
	}
	return out, nil
}

func main() {
	args, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, args); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args cmdArgs) error {
	cfg, err := config.LoadDB()
	if err != nil {
		return err
	}
	if args.cmd == "admin" {
		return setAdmin(ctx, cfg.PublicDB, args.adminAction == "grant", args.email)
	}
	for _, t := range []struct {
		name string
		cfg  config.DB
		fsys migrationsFS
	}{
		{"public", cfg.PublicDB, migrationsFS{migrations.Public, "public"}},
		{"private", cfg.PrivateDB, migrationsFS{migrations.Private, "private"}},
	} {
		if args.db != "all" && args.db != t.name {
			continue
		}
		if err := runOne(ctx, t.name, t.cfg, t.fsys, args); err != nil {
			return fmt.Errorf("%s: %w", t.name, err)
		}
	}
	return nil
}

func runOne(ctx context.Context, name string, cfg config.DB, m migrationsFS, args cmdArgs) error {
	db, err := database.OpenSQL(cfg, true)
	if err != nil {
		return err
	}
	defer db.Close()
	switch args.cmd {
	case "up":
		err = database.Migrate(ctx, db, m.fsys, m.path, database.Up, 0)
	case "down":
		err = database.Migrate(ctx, db, m.fsys, m.path, database.Down, args.steps)
	case "version":
		var v uint
		var dirty bool
		if v, dirty, err = version(ctx, db, m); err == nil {
			fmt.Printf("%s: version %d dirty=%t\n", name, v, dirty)
		}
	}
	if err == nil && args.cmd != "version" {
		fmt.Printf("%s: %s done\n", name, args.cmd)
	}
	return err
}

func version(ctx context.Context, db *sql.DB, m migrationsFS) (uint, bool, error) {
	src, err := iofs.New(m.fsys, m.path)
	if err != nil {
		return 0, false, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		_ = src.Close()
		return 0, false, err
	}
	drv, err := migratemysql.WithConnection(ctx, conn, &migratemysql.Config{})
	if err != nil {
		_ = conn.Close()
		_ = src.Close()
		return 0, false, err
	}
	mg, err := migrate.NewWithInstance("iofs", src, "mysql", drv)
	if err != nil {
		_ = drv.Close()
		_ = src.Close()
		return 0, false, err
	}
	defer mg.Close()
	v, dirty, err := mg.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return 0, false, nil
	}
	return v, dirty, err
}

func setAdmin(ctx context.Context, cfg config.DB, grant bool, email string) error {
	db, err := database.OpenSQL(cfg, false)
	if err != nil {
		return err
	}
	defer db.Close()
	res, err := db.ExecContext(ctx, "UPDATE users SET is_admin = ? WHERE email = ?", grant, email)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		// RowsAffected counts changed rows only; tell "no such user" from "already set".
		var exists int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE email = ?", email).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("no user with email %q", email)
		}
	}
	fmt.Printf("admin %s: %s\n", map[bool]string{true: "granted", false: "revoked"}[grant], email)
	return nil
}

type migrationsFS struct {
	fsys fs.FS
	path string
}
