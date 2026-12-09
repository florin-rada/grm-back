//go:build integration

package testutil

import (
	"testing"

	"github.com/florin-rada/grm-back/internal/config"
)

// CostConfig returns the validated default cost configuration (threshold 50 %,
// minimum baseline 1.00, 7 baseline days), with MinBaseline parsed.
func CostConfig(t testing.TB) config.Cost {
	t.Helper()
	cfg, err := config.LoadFrom(map[string]string{
		"DB_HOST": "h", "DB_USER": "u", "DB_PASS": "p", "DB_NAME": "n",
		"TOKENS_DB_HOST": "h", "TOKENS_DB_USER": "u", "TOKENS_DB_PASS": "p", "TOKENS_DB_NAME": "n",
		"SESSION_SECRET": "0123456789abcdef0123456789abcdef",
		"CRYPTO_KEY":     "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"KEYCLOAK_HOST":  "https://keycloak.internal", "KEYCLOAK_CLIENT_ID": "grm", "KEYCLOAK_REALM": "grm",
		"KEYCLOAK_SECRET": "s", "KEYCLOAK_ADMIN_CLI_SECRET": "s",
		"GITLAB_API_KEY": "id", "GITLAB_SECRET_KEY": "secret",
		"GITLAB_REDIRECT_URL": "http://localhost:8080/auth/gitlab/callback",
	})
	if err != nil {
		t.Fatalf("load default config: %v", err)
	}
	return cfg.Cost
}
