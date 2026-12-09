// Command synchronizer syncs GitLab data into the public database on a
// schedule. It shuts down gracefully on SIGINT or SIGTERM.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/florin-rada/grm-back/internal/config"
)

func main() {
	if err := run(); err != nil {
		slog.Error("synchronizer", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	a, err := build(cfg)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.Info("synchronizer starting", "tasks", a.Scheduler.Names())
	return a.Scheduler.Start(ctx)
}
