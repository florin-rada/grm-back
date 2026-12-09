//go:build integration

// MySQL harness for integration tests.
//
// Main starts one mysql:8.0 container per test package through testcontainers
// (Docker required). To use an existing MySQL server instead, set
// TEST_MYSQL_DSN to a root DSN, for example
//
//	TEST_MYSQL_DSN='root:pw@tcp(127.0.0.1:3306)/'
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
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/migrations"
)

const (
	mysqlImage = "mysql:8.0"
	rootPass   = "testroot"
)

// rootDSN is the server DSN shared by all tests of the package, set by Main.
var rootDSN *mysql.Config

// TestDB is a freshly migrated pair of databases.
type TestDB struct {
	Public, Private       *gorm.DB
	PublicSQL, PrivateSQL *sql.DB
}

// Main is meant to be called from TestMain. It starts the MySQL server (or uses
// TEST_MYSQL_DSN), runs the tests, stops the server and exits.
func Main(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx := context.Background()
	if raw := os.Getenv("TEST_MYSQL_DSN"); raw != "" {
		cfg, err := mysql.ParseDSN(raw)
		if err != nil {
			fmt.Fprintln(os.Stderr, "testutil: invalid TEST_MYSQL_DSN:", err)
			return 1
		}
		rootDSN = cfg
		return m.Run()
	}

	ctr, err := tcmysql.Run(ctx, mysqlImage,
		tcmysql.WithDatabase("test"),
		tcmysql.WithUsername("root"),
		tcmysql.WithPassword(rootPass),
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, "testutil: start mysql container (is Docker running? or set TEST_MYSQL_DSN):", err)
		return 1
	}
	defer func() {
		tctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := ctr.Terminate(tctx); err != nil {
			fmt.Fprintln(os.Stderr, "testutil: terminate container:", err)
		}
	}()
	dsn, err := ctr.ConnectionString(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "testutil: connection string:", err)
		return 1
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "testutil: parse dsn:", err)
		return 1
	}
	rootDSN = cfg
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
	require.NotNil(t, rootDSN, "testutil.Main must be called from TestMain")

	var b [4]byte
	_, err := rand.Read(b[:])
	require.NoError(t, err)
	name := "t_" + hex.EncodeToString(b[:])

	admin, err := sql.Open("mysql", serverDSN(""))
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })
	_, err = admin.Exec("CREATE DATABASE " + name + " CHARACTER SET utf8mb4")
	require.NoError(t, err)
	// Registered before anything else can fail, so the database never leaks.
	// Cleanups run LIFO: handles below close first, then this drop runs.
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP DATABASE IF EXISTS " + name); err != nil {
			t.Logf("testutil: drop database %s: %v", name, err)
		}
	})

	sqlDB, err := sql.Open("mysql", serverDSN(name))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	gdb, err := gorm.Open(gormmysql.New(gormmysql.Config{Conn: sqlDB}), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	return sqlDB, gdb
}

// serverDSN returns a DSN for the test server and the given database name.
// It keeps the server's network, address and credentials (escaped properly by
// FormatDSN) and forces the options the migrations and models rely on.
func serverDSN(dbName string) string {
	cfg := rootDSN.Clone()
	cfg.DBName = dbName
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.MultiStatements = true
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["charset"] = "utf8mb4"
	return cfg.FormatDSN()
}
