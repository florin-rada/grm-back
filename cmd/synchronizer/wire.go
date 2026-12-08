package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/crypto"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/gitlabx"
	"github.com/florin-rada/grm-back/internal/scheduler"
	"github.com/florin-rada/grm-back/internal/services/credentials"
	"github.com/florin-rada/grm-back/internal/services/syncer"
)

// app is the wired synchronizer. Phase 08 replaces FailureReporter with the
// database implementation and adds tasks.
type app struct {
	Scheduler       *scheduler.Scheduler
	Sync            *syncer.Service
	FailureReporter syncer.FailureReporter
}

// build opens and version-checks both databases, then wires the app.
func build(cfg *config.Config) (*app, error) {
	publicDB, err := openChecked("public", cfg.PublicDB, database.ExpectedPublicVersion)
	if err != nil {
		return nil, err
	}
	privateDB, err := openChecked("private", cfg.PrivateDB, database.ExpectedPrivateVersion)
	if err != nil {
		return nil, err
	}
	return buildWith(cfg, publicDB, privateDB, slog.Default())
}

// buildWith does the wiring over already-open databases. The sync repository
// reads the public database and the credentials store reads the private one.
// Nothing is queried here, so the databases may be nil in tests.
func buildWith(cfg *config.Config, publicDB, privateDB *gorm.DB, log *slog.Logger) (*app, error) {
	sealer, err := crypto.NewSealer(cfg.Crypto.Key)
	if err != nil {
		return nil, fmt.Errorf("crypto: %w", err)
	}
	credsRepo := credentials.NewRepository(privateDB, sealer)
	oauthCfg := gitlabx.OAuthConfig(cfg.GitLab)
	factory := gitlabx.NewClientFactory(credsRepo, oauthCfg, time.Now)

	fr := syncer.LogFailureReporter{Logger: log}
	svc := syncer.NewService(syncer.NewRepository(publicDB), factory, fr, cfg.Sync, time.Now, log)

	sched := scheduler.New(log)
	if err := sched.Add(scheduler.Task{
		Name:     "sync",
		Interval: cfg.Sync.Interval,
		Run: func(ctx context.Context) error {
			sum, err := svc.SyncAll(ctx)
			if err != nil {
				return err
			}
			log.Info("sync run finished",
				"runners", sum.Runners,
				"succeeded", sum.Succeeded,
				"failed", sum.Failed,
				"jobs_upserted", sum.JobsUpserted,
				"gaps_logged", sum.GapsLogged,
			)
			return nil
		},
	}); err != nil {
		return nil, err
	}
	return &app{Scheduler: sched, Sync: svc, FailureReporter: fr}, nil
}

// openChecked opens a database and refuses to continue unless its migrations
// are at the expected version.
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
