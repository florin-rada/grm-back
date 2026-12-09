package main

import (
	"io"
	"log/slog"
	"slices"
	"testing"

	"github.com/florin-rada/grm-back/internal/config"
)

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func testConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.LoadFrom(map[string]string{
		"DB_HOST":             "db.internal",
		"DB_USER":             "grm",
		"DB_PASS":             "db-pass",
		"DB_NAME":             "grm",
		"TOKENS_DB_HOST":      "tokens.internal",
		"TOKENS_DB_USER":      "tokens",
		"TOKENS_DB_PASS":      "tokens-pass",
		"TOKENS_DB_NAME":      "tokens",
		"SESSION_SECRET":      "0123456789abcdef0123456789abcdef",
		"CRYPTO_KEY":          "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"GITLAB_API_KEY":      "gl-client-id",
		"GITLAB_SECRET_KEY":   "gl-client-secret",
		"GITLAB_REDIRECT_URL": "http://localhost:8080/auth/gitlab/callback",
		"KEYCLOAK_ENABLED":    "false",
	})
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	return cfg
}

func TestBuild_RegistersTasks(t *testing.T) {
	a, err := buildWith(testConfig(t), nil, nil, quietLogger())
	if err != nil {
		t.Fatalf("buildWith: %v", err)
	}
	if a.Scheduler == nil || a.Sync == nil || a.FailureReporter == nil || a.Insights == nil {
		t.Fatalf("app not fully wired: %+v", a)
	}
	if got, want := a.Scheduler.Names(), []string{"sync", "insights", "alerts"}; !slices.Equal(got, want) {
		t.Fatalf("registered tasks = %v, want %v", got, want)
	}
}
