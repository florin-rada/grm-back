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

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/auth/keycloak"
	"github.com/florin-rada/grm-back/internal/config"
	alertsctl "github.com/florin-rada/grm-back/internal/controllers/alerts"
	authctl "github.com/florin-rada/grm-back/internal/controllers/auth"
	costctl "github.com/florin-rada/grm-back/internal/controllers/cost"
	dashboardctl "github.com/florin-rada/grm-back/internal/controllers/dashboard"
	exportctl "github.com/florin-rada/grm-back/internal/controllers/export"
	insightsctl "github.com/florin-rada/grm-back/internal/controllers/insights"
	jobsctl "github.com/florin-rada/grm-back/internal/controllers/jobs"
	mectl "github.com/florin-rada/grm-back/internal/controllers/me"
	pipelinesctl "github.com/florin-rada/grm-back/internal/controllers/pipelines"
	projectsctl "github.com/florin-rada/grm-back/internal/controllers/projects"
	reportsctl "github.com/florin-rada/grm-back/internal/controllers/reports"
	runnersctl "github.com/florin-rada/grm-back/internal/controllers/runners"
	teamsctl "github.com/florin-rada/grm-back/internal/controllers/teams"
	trackingctl "github.com/florin-rada/grm-back/internal/controllers/tracking"
	"github.com/florin-rada/grm-back/internal/crypto"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/gitlabx"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/services/access"
	alertssvc "github.com/florin-rada/grm-back/internal/services/alerts"
	costsvc "github.com/florin-rada/grm-back/internal/services/cost"
	"github.com/florin-rada/grm-back/internal/services/credentials"
	dashboardsvc "github.com/florin-rada/grm-back/internal/services/dashboard"
	exportsvc "github.com/florin-rada/grm-back/internal/services/export"
	insightssvc "github.com/florin-rada/grm-back/internal/services/insights"
	jobssvc "github.com/florin-rada/grm-back/internal/services/jobs"
	"github.com/florin-rada/grm-back/internal/services/offers"
	pipelinessvc "github.com/florin-rada/grm-back/internal/services/pipelines"
	projectssvc "github.com/florin-rada/grm-back/internal/services/projects"
	reportssvc "github.com/florin-rada/grm-back/internal/services/reports"
	runnerssvc "github.com/florin-rada/grm-back/internal/services/runners"
	teamssvc "github.com/florin-rada/grm-back/internal/services/teams"
	trackingsvc "github.com/florin-rada/grm-back/internal/services/tracking"
	"github.com/florin-rada/grm-back/internal/services/users"
)

func main() {
	// Gin defaults to debug mode (route dump, debug warnings); production
	// runs in release mode unless GIN_MODE says otherwise.
	if os.Getenv("GIN_MODE") == "" {
		gin.SetMode(gin.ReleaseMode)
	}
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

	quit := make(chan struct{})
	defer close(quit) // stops the expired-session cleanup goroutine
	store := httpapi.NewSessionStore(privateDB, cfg.Session, quit)

	sealer, err := crypto.NewSealer(cfg.Crypto.Key)
	if err != nil {
		return fmt.Errorf("crypto: %w", err)
	}
	usersSvc := users.NewService(users.NewRepository(publicDB))
	credsRepo := credentials.NewRepository(privateDB, sealer)
	oauthCfg := gitlabx.OAuthConfig(cfg.GitLab)
	factory := gitlabx.NewClientFactory(credsRepo, oauthCfg, time.Now)

	// kc stays a true nil interface when Keycloak is disabled; a typed nil
	// pointer would pass the middleware's nil check.
	var kc keycloak.Client
	if cfg.Keycloak.Enabled {
		kc = keycloak.NewGocloakClient(cfg.Keycloak)
	}
	mw := authctl.NewMiddleware(usersSvc, kc, cfg.Session, time.Now)

	accessSvc := access.NewService(access.NewRepository(publicDB))
	teamsSvc := teamssvc.NewService(teamssvc.NewRepository(publicDB), accessSvc, offers.NewRepository(publicDB))
	scoper := reportssvc.NewScoper(accessSvc, reportssvc.NewRepository(publicDB))
	calc := costsvc.NewCalculator(scoper, reportssvc.NewRepository(publicDB), costsvc.NewModelsRepository(publicDB), cfg.Cost)
	projects := projectssvc.NewService(projectssvc.NewRepository(publicDB), accessSvc)
	registrars := []httpapi.RouteRegistrar{
		authctl.NewGitLabController(cfg.GitLab, oauthCfg, usersSvc, credsRepo, factory),
		mectl.New(credsRepo, factory, cfg.GitLab.AllowedInstances),
		trackingctl.New(trackingsvc.NewRepository(publicDB)),
		teamsctl.New(teamsSvc, accessSvc),
		runnersctl.New(runnerssvc.NewService(runnerssvc.NewRepository(publicDB), accessSvc, factory, teamsSvc)),
		costctl.NewModels(costsvc.NewModelsService(costsvc.NewModelsRepository(publicDB), accessSvc)),
		costctl.NewReports(calc),
		insightsctl.New(insightssvc.NewQueryService(insightssvc.NewRepository(publicDB), accessSvc, time.Now)),
		alertsctl.New(alertssvc.NewRulesService(alertssvc.NewRulesRepository(publicDB), accessSvc)),
		jobsctl.New(jobssvc.NewService(jobssvc.NewRepository(publicDB), accessSvc, scoper)),
		pipelinesctl.New(pipelinessvc.NewService(pipelinessvc.NewRepository(publicDB), accessSvc)),
		projectsctl.New(projects),
		reportsctl.New(reportssvc.NewService(reportssvc.NewRepository(publicDB), accessSvc, scoper, projects)),
		dashboardctl.New(dashboardsvc.NewService(scoper, reportssvc.NewRepository(publicDB), dashboardsvc.NewRepository(publicDB), calc, insightssvc.NewRepository(publicDB), cfg.Insights.FailureMinJobs)),
		exportctl.New(exportsvc.NewService(scoper, publicDB), calc),
	}
	registrars = append(registrars, authctl.KeycloakRegistrars(cfg.Keycloak, kc, usersSvc)...)

	router := httpapi.NewRouter(httpapi.Deps{
		Config:     cfg,
		Sessions:   store,
		Auth:       mw.RequireAuth(),
		Registrars: registrars,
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
