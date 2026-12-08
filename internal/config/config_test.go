package config

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

const testDBPass = "s3cret-db-pass-xyz"

func validEnv() map[string]string {
	return map[string]string{
		"DB_HOST":                   "db.internal",
		"DB_USER":                   "grm",
		"DB_PASS":                   testDBPass,
		"DB_NAME":                   "grm",
		"TOKENS_DB_HOST":            "tokens.internal",
		"TOKENS_DB_USER":            "tokens",
		"TOKENS_DB_PASS":            "tokens-pass",
		"TOKENS_DB_NAME":            "tokens",
		"SESSION_SECRET":            "0123456789abcdef0123456789abcdef", // 32 chars
		"KEYCLOAK_HOST":             "https://keycloak.internal",
		"KEYCLOAK_CLIENT_ID":        "grm",
		"KEYCLOAK_REALM":            "grm",
		"KEYCLOAK_SECRET":           "kc-secret",
		"KEYCLOAK_ADMIN_CLI_SECRET": "kc-admin-secret",
		"GITLAB_API_KEY":            "gl-client-id",
		"GITLAB_SECRET_KEY":         "gl-client-secret",
		"GITLAB_REDIRECT_URL":       "http://localhost:8080/auth/gitlab/callback",
	}
}

func without(env map[string]string, keys ...string) map[string]string {
	for _, k := range keys {
		delete(env, k)
	}
	return env
}

func TestLoadFrom_Defaults(t *testing.T) {
	cfg, err := LoadFrom(validEnv())
	if err != nil {
		t.Fatalf("LoadFrom: unexpected error: %v", err)
	}
	if cfg.HTTP.Addr != ":8080" {
		t.Errorf("HTTP.Addr = %q, want %q", cfg.HTTP.Addr, ":8080")
	}
	if cfg.PublicDB.Port != 3306 {
		t.Errorf("PublicDB.Port = %d, want 3306", cfg.PublicDB.Port)
	}
	if cfg.Session.MaxAge != 24*time.Hour {
		t.Errorf("Session.MaxAge = %v, want 24h", cfg.Session.MaxAge)
	}
	if cfg.GitLab.AuthURL != "https://gitlab.com/oauth/authorize" {
		t.Errorf("GitLab.AuthURL = %q, want %q", cfg.GitLab.AuthURL, "https://gitlab.com/oauth/authorize")
	}
	if cfg.GitLab.TokenURL != "https://gitlab.com/oauth/token" {
		t.Errorf("GitLab.TokenURL = %q, want %q", cfg.GitLab.TokenURL, "https://gitlab.com/oauth/token")
	}
}

func TestLoadFrom_ReportsAllErrors(t *testing.T) {
	env := without(validEnv(), "DB_HOST")
	env["SESSION_SECRET"] = "short"

	_, err := LoadFrom(env)
	if err == nil {
		t.Fatal("LoadFrom: expected an error, got nil")
	}
	msg := err.Error()
	for _, want := range []string{"DB_HOST", "SESSION_SECRET"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not mention %q", msg, want)
		}
	}
}

func TestLoadFrom_KeycloakOptionalWhenDisabled(t *testing.T) {
	env := without(validEnv(),
		"KEYCLOAK_HOST", "KEYCLOAK_CLIENT_ID", "KEYCLOAK_REALM",
		"KEYCLOAK_SECRET", "KEYCLOAK_ADMIN_CLI_SECRET")
	env["KEYCLOAK_ENABLED"] = "false"

	if _, err := LoadFrom(env); err != nil {
		t.Fatalf("LoadFrom with Keycloak disabled: unexpected error: %v", err)
	}
}

func TestDSN(t *testing.T) {
	db := DB{Host: "h", Port: 3306, User: "u", Password: "p", Name: "n"}

	if got, want := db.DSN(false), "u:p@tcp(h:3306)/n?charset=utf8mb4&parseTime=true&loc=UTC"; got != want {
		t.Errorf("DSN(false) = %q, want %q", got, want)
	}
	if got := db.DSN(true); !strings.HasSuffix(got, "&multiStatements=true") {
		t.Errorf("DSN(true) = %q, want suffix %q", got, "&multiStatements=true")
	}
}

func TestLogValue_RedactsSecrets(t *testing.T) {
	cfg, err := LoadFrom(validEnv())
	if err != nil {
		t.Fatalf("LoadFrom: unexpected error: %v", err)
	}
	cfg.PublicDB.Password = testDBPass

	// fmt path: slog.Any -> Attr.String -> fmt %+v -> Config.String.
	out := fmt.Sprint(slog.Any("c", cfg))
	if strings.Contains(out, testDBPass) {
		t.Errorf("fmt output leaks DB password: %s", out)
	}
	if !strings.Contains(out, "[redacted]") {
		t.Errorf("fmt output has no redaction marker: %s", out)
	}

	// slog path: a real handler resolves LogValue.
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("start", "config", cfg)
	if strings.Contains(buf.String(), testDBPass) {
		t.Errorf("slog output leaks DB password: %s", buf.String())
	}
	if !strings.Contains(buf.String(), "[redacted]") {
		t.Errorf("slog output has no redaction marker: %s", buf.String())
	}
}
