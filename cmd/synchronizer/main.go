// Command synchronizer syncs GitLab data into the public database. The sync
// tasks arrive in a later phase.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/database"
)

func main() {
	if err := run(); err != nil {
		slog.Error("synchronizer", "error", err)
		os.Exit(1)
	}
}

func openChecked(name string, cfg config.DB, want uint) (*gorm.DB, error) {
	db, err := database.Open(cfg)
	if err != nil {
		return nil, fmt.Errorf("%s db: %w", name, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("%s db: %w", name, err)
	}
	if err := database.RequireVersion(sqlDB, want); err != nil {
		return nil, fmt.Errorf("%s db: %w", name, err)
	}
	return db, nil
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if _, err := openChecked("public", cfg.PublicDB, database.ExpectedPublicVersion); err != nil {
		return err
	}
	if _, err := openChecked("private", cfg.PrivateDB, database.ExpectedPrivateVersion); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.Info("synchronizer: no tasks registered")
	<-ctx.Done()
	return nil
}
