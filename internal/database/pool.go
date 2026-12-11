package database

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"
)

// NewPool returns a *sql.DB for the PostgreSQL DSN without connecting. pgx
// returns timestamptz values in the process's local time zone by default;
// every connection of the pool is set up to return them in UTC instead, so API
// output and comparisons do not depend on the server's TZ. The session time
// zone is set to UTC by the DSN as well (see config.DB.DSN).
func NewPool(dsn string) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		// pgx's parse error can echo the DSN, which holds the password.
		return nil, fmt.Errorf("parse postgres dsn: invalid connection string")
	}
	return stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(scanTimesInUTC)), nil
}

// scanTimesInUTC makes conn decode timestamptz values as UTC times.
func scanTimesInUTC(_ context.Context, conn *pgx.Conn) error {
	conn.TypeMap().RegisterType(&pgtype.Type{
		Name:  "timestamptz",
		OID:   pgtype.TimestamptzOID,
		Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC},
	})
	return nil
}
