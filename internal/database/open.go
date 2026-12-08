// Package database opens the MySQL databases, runs schema migrations and
// provides transaction helpers. Importing it performs no I/O.
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/florin-rada/grm-back/internal/config"
)

// OpenSQL opens a plain *sql.DB for cfg and pings it. Pass
// multiStatements=true for migrations, which need several statements per call.
func OpenSQL(cfg config.DB, multiStatements bool) (*sql.DB, error) {
	db, err := sql.Open("mysql", cfg.DSN(multiStatements))
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", cfg.Name, err)
	}
	if cfg.MaxOpenConns > 0 {
		db.SetMaxOpenConns(cfg.MaxOpenConns)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping database %s: %w", cfg.Name, err)
	}
	return db, nil
}

// Open opens a GORM handle for cfg. GORM log output goes to slog (warnings
// and errors only).
func Open(cfg config.DB) (*gorm.DB, error) {
	db, err := gorm.Open(gormmysql.Open(cfg.DSN(false)), &gorm.Config{Logger: newSlogLogger(slog.Default())})
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", cfg.Name, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", cfg.Name, err)
	}
	if cfg.MaxOpenConns > 0 {
		sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping database %s: %w", cfg.Name, err)
	}
	return db, nil
}

const slowQuery = 500 * time.Millisecond

// slogLogger adapts GORM's logger to slog at Warn level.
type slogLogger struct{ l *slog.Logger }

func newSlogLogger(l *slog.Logger) logger.Interface { return slogLogger{l: l} }

func (s slogLogger) LogMode(logger.LogLevel) logger.Interface { return s }

func (s slogLogger) Info(ctx context.Context, msg string, args ...any) {}

func (s slogLogger) Warn(ctx context.Context, msg string, args ...any) {
	s.l.WarnContext(ctx, fmt.Sprintf(msg, args...))
}

func (s slogLogger) Error(ctx context.Context, msg string, args ...any) {
	s.l.WarnContext(ctx, fmt.Sprintf(msg, args...))
}

func (s slogLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	elapsed := time.Since(begin)
	switch {
	case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
		sqlText, rows := fc()
		s.l.WarnContext(ctx, "gorm query failed", "err", err, "elapsed", elapsed, "rows", rows, "sql", sqlText)
	case elapsed > slowQuery:
		sqlText, rows := fc()
		s.l.WarnContext(ctx, "gorm slow query", "elapsed", elapsed, "rows", rows, "sql", sqlText)
	}
}
