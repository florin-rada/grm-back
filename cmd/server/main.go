// Command server runs the HTTP API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-contrib/sessions"
	gormsessions "github.com/gin-contrib/sessions/gorm"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/config"
	trackingctl "github.com/florin-rada/grm-back/internal/controllers/tracking"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/httpapi"
	trackingsvc "github.com/florin-rada/grm-back/internal/services/tracking"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server", "error", err)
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
	publicDB, err := openChecked("public", cfg.PublicDB, database.ExpectedPublicVersion)
	if err != nil {
		return err
	}
	privateDB, err := openChecked("private", cfg.PrivateDB, database.ExpectedPrivateVersion)
	if err != nil {
		return err
	}

	store := gormsessions.NewStore(privateDB, true, []byte(cfg.Session.Secret))
	store.Options(sessions.Options{
		Path:     "/",
		MaxAge:   int(cfg.Session.MaxAge.Seconds()),
		Secure:   cfg.Session.Secure,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})

	router := httpapi.NewRouter(httpapi.Deps{
		Config:   cfg,
		Sessions: store,
		Registrars: []httpapi.RouteRegistrar{
			trackingctl.New(trackingsvc.NewRepository(publicDB)),
		},
	})
	srv := &http.Server{Addr: cfg.HTTP.Addr, Handler: router, ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("server listening", "addr", cfg.HTTP.Addr)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
