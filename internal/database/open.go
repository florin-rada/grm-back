// Package database opens the PostgreSQL databases, runs schema migrations and
// provides transaction helpers. Importing it performs no I/O.
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/utils"

	"github.com/florin-rada/grm-back/internal/config"
)

// OpenSQL opens a plain *sql.DB for cfg through the pgx driver and pings it.
func OpenSQL(cfg config.DB) (*sql.DB, error) {
	db, err := NewPool(cfg.DSN())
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
	sqlDB, err := NewPool(cfg.DSN())
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", cfg.Name, err)
	}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{Logger: newSlogLogger(slog.Default())})
	if err != nil {
		_ = sqlDB.Close()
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

// Trace logs failed and slow queries without their SQL text: GORM 1.23 only
// offers the SQL with values interpolated, and values include tokens and
// email addresses. The caller's file:line identifies the query instead.
func (s slogLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	elapsed := time.Since(begin)
	switch {
	case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
		_, rows := fc()
		s.l.WarnContext(ctx, "gorm query failed", "err", RedactError(err), "elapsed", elapsed, "rows", rows, "caller", utils.FileWithLineNum())
	case elapsed > slowQuery:
		_, rows := fc()
		s.l.WarnContext(ctx, "gorm slow query", "elapsed", elapsed, "rows", rows, "caller", utils.FileWithLineNum())
	}
}
