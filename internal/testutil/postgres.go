//go:build integration

// PostgreSQL harness for integration tests.
//
// Main starts one postgres:18-alpine container per test package through
// testcontainers (Docker required). To use an existing PostgreSQL server
// instead, set TEST_POSTGRES_DSN to a superuser URL, for example
//
//	TEST_POSTGRES_DSN='postgres://postgres:pw@127.0.0.1:5432/postgres?sslmode=disable'
//
// and no container is started. Each test then gets its own pair of throwaway
// databases (t_<8 hex>) on that server.
package testutil

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/migrations"
)

const (
	postgresImage = "postgres:18-alpine"
	rootPass      = "testroot"
)

// rootURL is the server URL shared by all tests of the package, set by Main.
var rootURL *url.URL

// TestDB is a freshly migrated pair of databases.
type TestDB struct {
	Public, Private       *gorm.DB
	PublicSQL, PrivateSQL *sql.DB
}

// Main is meant to be called from TestMain. It starts the PostgreSQL server (or
// uses TEST_POSTGRES_DSN), runs the tests, stops the server and exits.
func Main(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx := context.Background()
	if raw := os.Getenv("TEST_POSTGRES_DSN"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" {
			fmt.Fprintln(os.Stderr, "testutil: invalid TEST_POSTGRES_DSN: want a postgres:// URL")
			return 1
		}
		rootURL = u
		return m.Run()
	}

	ctr, err := tcpostgres.Run(ctx, postgresImage,
		tcpostgres.WithDatabase("postgres"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword(rootPass),
		// Many tests, each with two pools: the default of 100 is too tight.
		testcontainers.WithCmd("postgres", "-c", "fsync=off", "-c", "max_connections=500"),
		// Waits for the "ready to accept connections" log line twice (the
		// image restarts the server once after initialisation) and for the port.
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, "testutil: start postgres container (is Docker running? or set TEST_POSTGRES_DSN):", err)
		return 1
	}
	defer func() {
		tctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := testcontainers.TerminateContainer(ctr, testcontainers.StopContext(tctx)); err != nil {
			fmt.Fprintln(os.Stderr, "testutil: terminate container:", err)
		}
	}()
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintln(os.Stderr, "testutil: connection string:", err)
		return 1
	}
	u, err := url.Parse(dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "testutil: parse dsn:", err)
		return 1
	}
	rootURL = u
	return m.Run()
}

// NewEmptyDB creates one empty throwaway database and returns a handle to it.
// The database is dropped when the test ends.
func NewEmptyDB(t *testing.T) *sql.DB {
	t.Helper()
	db, _ := createDB(t)
	return db
}

// NewDB creates the public and private databases, migrates both up and
// registers cleanup that drops them.
func NewDB(t *testing.T) *TestDB {
	t.Helper()
	pubSQL, pubGorm := createDB(t)
	privSQL, privGorm := createDB(t)
	ctx := context.Background()
	require.NoError(t, database.Migrate(ctx, pubSQL, migrations.Public, "public", database.Up, 0))
	require.NoError(t, database.Migrate(ctx, privSQL, migrations.Private, "private", database.Up, 0))
	return &TestDB{Public: pubGorm, Private: privGorm, PublicSQL: pubSQL, PrivateSQL: privSQL}
}

// createDB creates a database named t_<8 hex>, opens sql and gorm handles to
// it and registers cleanup (close handles, drop database).
func createDB(t *testing.T) (*sql.DB, *gorm.DB) {
	t.Helper()
	require.NotNil(t, rootURL, "testutil.Main must be called from TestMain")

	var b [4]byte
	_, err := rand.Read(b[:])
	require.NoError(t, err)
	name := "t_" + hex.EncodeToString(b[:])

	admin, err := database.NewPool(serverDSN(""))
	require.NoError(t, err)
	admin.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = admin.Close() })
	_, err = admin.Exec("CREATE DATABASE " + name)
	require.NoError(t, err)
	// Registered before anything else can fail, so the database never leaks.
	// Cleanups run LIFO: handles below close first, then this drop runs.
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)"); err != nil {
			t.Logf("testutil: drop database %s: %v", name, err)
		}
	})

	sqlDB, err := database.NewPool(serverDSN(name))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	gdb, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	return sqlDB, gdb
}

// serverDSN returns a DSN for the test server and the given database name
// (empty: the server's maintenance database). It keeps the server's address and
// credentials and forces the UTC session time zone the code relies on.
func serverDSN(dbName string) string {
	u := *rootURL
	if dbName != "" {
		u.Path = "/" + dbName
	}
	q := u.Query()
	q.Set("timezone", "UTC")
	u.RawQuery = q.Encode()
	return u.String()
}
