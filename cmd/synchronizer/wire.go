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
	"github.com/florin-rada/grm-back/internal/email"
	"github.com/florin-rada/grm-back/internal/gitlabx"
	"github.com/florin-rada/grm-back/internal/scheduler"
	"github.com/florin-rada/grm-back/internal/services/access"
	"github.com/florin-rada/grm-back/internal/services/alerts"
	"github.com/florin-rada/grm-back/internal/services/cost"
	"github.com/florin-rada/grm-back/internal/services/credentials"
	"github.com/florin-rada/grm-back/internal/services/insights"
	"github.com/florin-rada/grm-back/internal/services/reports"
	"github.com/florin-rada/grm-back/internal/services/syncer"
)

// app is the wired synchronizer.
type app struct {
	Scheduler       *scheduler.Scheduler
	Sync            *syncer.Service
	Insights        *insights.Service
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

	insightsRepo := insights.NewRepository(publicDB)
	fr := insights.NewDBFailureReporter(insightsRepo, time.Now, log)
	svc := syncer.NewService(syncer.NewRepository(publicDB), factory, fr, cfg.Sync, time.Now, log)

	// Rates needs only the reports repository and the models repository; the
	// scoper (user access) is unused, so it is nil here.
	reportsRepo := reports.NewRepository(publicDB)
	calc := cost.NewCalculator(nil, reportsRepo, cost.NewModelsRepository(publicDB), cfg.Cost)
	insightsSvc := insights.NewService(insightsRepo,
		insights.NewFactsLoader(publicDB, reportsRepo, calc), cfg.Insights, time.Now, log)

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
	if err := sched.Add(scheduler.Task{
		Name:     "insights",
		Interval: cfg.Insights.Interval,
		Run: func(ctx context.Context) error {
			r, err := insightsSvc.Run(ctx)
			log.Info("insights run finished",
				"opened", r.Opened,
				"updated", r.Updated,
				"auto_resolved", r.AutoResolved,
				"snoozed", r.Snoozed,
			)
			return err
		},
	}); err != nil {
		return nil, err
	}
	mailer, err := email.FromConfig(cfg.SMTP, log)
	if err != nil {
		return nil, fmt.Errorf("email: %w", err)
	}
	evaluator := alerts.NewEvaluator(publicDB, access.NewService(access.NewRepository(publicDB)),
		mailer, cfg.App.BaseURL, time.Now, log)
	if err := sched.Add(scheduler.Task{Name: "alerts", After: "insights", Run: evaluator.Run}); err != nil {
		return nil, err
	}
	return &app{Scheduler: sched, Sync: svc, Insights: insightsSvc, FailureReporter: fr}, nil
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
