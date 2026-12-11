package config

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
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
		"SESSION_SECRET":            "0123456789abcdef0123456789abcdef",             // 32 chars
		"CRYPTO_KEY":                "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=", // base64 of 32 bytes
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
	if cfg.PublicDB.Port != 5432 {
		t.Errorf("PublicDB.Port = %d, want 5432", cfg.PublicDB.Port)
	}
	if cfg.PublicDB.SSLMode != "prefer" || cfg.PrivateDB.SSLMode != "prefer" {
		t.Errorf("SSLMode = %q/%q, want prefer", cfg.PublicDB.SSLMode, cfg.PrivateDB.SSLMode)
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
	db := DB{Host: "h", Port: 5432, User: "u", Password: "p", Name: "n", SSLMode: "disable"}
	if got, want := db.DSN(), "postgres://u:p@h:5432/n?sslmode=disable&timezone=UTC"; got != want {
		t.Errorf("DSN() = %q, want %q", got, want)
	}

	// An empty SSLMode falls back to prefer.
	db.SSLMode = ""
	if got := db.DSN(); !strings.Contains(got, "sslmode=prefer") {
		t.Errorf("DSN() = %q, want sslmode=prefer", got)
	}
}

func TestDSN_EscapesSpecialCharacters(t *testing.T) {
	db := DB{Host: "db.example", Port: 5433, User: "us@er", Password: "p@ss:w/rd?#%", Name: "n", SSLMode: "require"}
	u, err := url.Parse(db.DSN())
	if err != nil {
		t.Fatalf("DSN() is not a valid URL: %v", err)
	}
	if got, _ := u.User.Password(); got != db.Password || u.User.Username() != db.User {
		t.Errorf("credentials did not round-trip: user=%q pass=%q", u.User.Username(), got)
	}
	if u.Host != "db.example:5433" || u.Path != "/n" || u.Query().Get("sslmode") != "require" || u.Query().Get("timezone") != "UTC" {
		t.Errorf("unexpected DSN: host=%q path=%q query=%q", u.Host, u.Path, u.RawQuery)
	}
}

func TestLoadFrom_SSLModeFromEnv(t *testing.T) {
	env := validEnv()
	env["DB_SSLMODE"] = "disable"
	env["TOKENS_DB_SSLMODE"] = "require"
	cfg, err := LoadFrom(env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PublicDB.SSLMode != "disable" || cfg.PrivateDB.SSLMode != "require" {
		t.Errorf("SSLMode = %q/%q", cfg.PublicDB.SSLMode, cfg.PrivateDB.SSLMode)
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

func TestLoadFrom_EmptyRequiredValueRejected(t *testing.T) {
	env := validEnv()
	env["DB_HOST"] = ""
	env["GITLAB_REDIRECT_URL"] = ""
	_, err := LoadFrom(env)
	if err == nil {
		t.Fatal("expected error for empty required values")
	}
	for _, k := range []string{"DB_HOST", "GITLAB_REDIRECT_URL"} {
		if !strings.Contains(err.Error(), k) {
			t.Errorf("error %q does not mention %s", err, k)
		}
	}
}

func TestLoadFrom_KeycloakEnabledRequiresSettings(t *testing.T) {
	env := without(validEnv(), "KEYCLOAK_HOST", "KEYCLOAK_SECRET", "KEYCLOAK_ADMIN_CLI_SECRET")
	_, err := LoadFrom(env)
	if err == nil {
		t.Fatal("expected error when keycloak is enabled without settings")
	}
	for _, k := range []string{"KEYCLOAK_HOST", "KEYCLOAK_SECRET", "KEYCLOAK_ADMIN_CLI_SECRET"} {
		if !strings.Contains(err.Error(), k) {
			t.Errorf("error %q does not mention %s", err, k)
		}
	}
}

func TestLoadFrom_RelativeGitlabAPIURLRejected(t *testing.T) {
	env := validEnv()
	env["GITLAB_API_URL"] = "gitlab.example/api/v4"
	_, err := LoadFrom(env)
	if err == nil || !strings.Contains(err.Error(), "GITLAB_API_URL") {
		t.Fatalf("expected GITLAB_API_URL error, got %v", err)
	}
}

func TestLoadFrom_GitlabOAuthURLs(t *testing.T) {
	env := validEnv()
	env["GITLAB_API_URL"] = "https://gitlab.example.com/api/v4"
	env["GITLAB_TOKEN_URL"] = "https://sso.example.com/token"
	cfg, err := LoadFrom(env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GitLab.AuthURL != "https://gitlab.example.com/oauth/authorize" {
		t.Errorf("derived AuthURL = %q", cfg.GitLab.AuthURL)
	}
	if cfg.GitLab.TokenURL != "https://sso.example.com/token" {
		t.Errorf("explicit TokenURL overwritten: %q", cfg.GitLab.TokenURL)
	}
}

func TestLogValue_RedactsAllSecrets(t *testing.T) {
	cfg, err := LoadFrom(validEnv())
	if err != nil {
		t.Fatal(err)
	}
	out := fmt.Sprint(cfg) + fmt.Sprint(slog.Any("c", cfg))
	for _, s := range []string{"tokens-pass", "0123456789abcdef0123456789abcdef", "kc-secret", "kc-admin-secret", "gl-client-secret"} {
		if strings.Contains(out, s) {
			t.Errorf("secret %q leaked in output", s)
		}
	}
}

func TestLoadFrom_CryptoKeyMustBe32Bytes(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"32 bytes", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=", false},
		{"16 bytes", "MDEyMzQ1Njc4OWFiY2RlZg==", true},
		{"invalid base64", "not*base64!!", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := validEnv()
			env["CRYPTO_KEY"] = tc.value
			cfg, err := LoadFrom(env)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got := len(cfg.Crypto.Key); got != 32 {
					t.Errorf("decoded key length = %d, want 32", got)
				}
				return
			}
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), "CRYPTO_KEY") {
				t.Errorf("error %q does not mention CRYPTO_KEY", err)
			}
			if strings.Contains(err.Error(), tc.value) {
				t.Errorf("error %q leaks the CRYPTO_KEY value", err)
			}
		})
	}
}

func TestLoadFrom_AllowedInstancesDefaultsToAPIURL(t *testing.T) {
	cfg, err := LoadFrom(validEnv())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"https://gitlab.com/api/v4"}; !slices.Equal(cfg.GitLab.AllowedInstances, want) {
		t.Errorf("AllowedInstances = %q, want %q", cfg.GitLab.AllowedInstances, want)
	}

	env := validEnv()
	env["GITLAB_ALLOWED_INSTANCES"] = " https://a.example/api/v4 , https://b.example/api/v4 "
	cfg, err = LoadFrom(env)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"https://a.example/api/v4", "https://b.example/api/v4"}; !slices.Equal(cfg.GitLab.AllowedInstances, want) {
		t.Errorf("AllowedInstances = %q, want %q", cfg.GitLab.AllowedInstances, want)
	}
}

func TestLoadDBFrom_NeedsOnlyDatabaseVars(t *testing.T) {
	cfg, err := LoadDBFrom(map[string]string{
		"DB_HOST": "a", "DB_USER": "u", "DB_PASS": "p", "DB_NAME": "n",
		"TOKENS_DB_HOST": "b", "TOKENS_DB_USER": "tu", "TOKENS_DB_PASS": "tp", "TOKENS_DB_NAME": "tn",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PublicDB.Host != "a" || cfg.PrivateDB.Name != "tn" || cfg.PublicDB.Port != 5432 {
		t.Errorf("unexpected config: %+v", cfg)
	}
}

func TestLoadDBFrom_MissingVars(t *testing.T) {
	if _, err := LoadDBFrom(map[string]string{"DB_HOST": "a"}); err == nil {
		t.Fatal("want error for missing database variables")
	}
}

func TestLoadFrom_SyncDefaults(t *testing.T) {
	cfg, err := LoadFrom(validEnv())
	if err != nil {
		t.Fatal(err)
	}
	want := Sync{
		Interval: 60 * time.Second, BackfillDays: 30, MaxPagesPerRun: 50, MaxOpenJobRefresh: 100,
		MaxNewPipelineFetch: 100, Concurrency: 8, RunnerTimeout: 2 * time.Minute,
	}
	if cfg.Sync != want {
		t.Errorf("Sync = %+v, want %+v", cfg.Sync, want)
	}
}

func TestLoadFrom_SyncOverridesAndValidation(t *testing.T) {
	env := validEnv()
	env["SYNC_INTERVAL"] = "5s"
	env["SYNC_CONCURRENCY"] = "2"
	cfg, err := LoadFrom(env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Sync.Interval != 5*time.Second || cfg.Sync.Concurrency != 2 {
		t.Errorf("overrides not applied: %+v", cfg.Sync)
	}

	for _, name := range []string{
		"SYNC_INTERVAL", "SYNC_BACKFILL_DAYS", "SYNC_MAX_PAGES_PER_RUN", "SYNC_MAX_OPEN_JOB_REFRESH",
		"SYNC_MAX_NEW_PIPELINE_FETCH", "SYNC_CONCURRENCY", "SYNC_RUNNER_TIMEOUT",
	} {
		env := validEnv()
		env[name] = "0"
		_, err := LoadFrom(env)
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=0: error = %v, want one naming %s", name, err, name)
		}
	}
}

func TestLoadFrom_CostDefaults(t *testing.T) {
	cfg, err := LoadFrom(validEnv())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Cost.AnomalyThresholdPct != 50 || cfg.Cost.AnomalyMinBaseline != "1.00" || cfg.Cost.AnomalyBaselineDays != 7 {
		t.Errorf("Cost = %+v", cfg.Cost)
	}
	if got := cfg.Cost.MinBaseline().String(); got != "1" {
		t.Errorf("MinBaseline = %s, want 1", got)
	}
}

func TestLoadFrom_CostOverridesAndValidation(t *testing.T) {
	env := validEnv()
	env["COST_ANOMALY_THRESHOLD_PCT"] = "25.5"
	env["COST_ANOMALY_MIN_BASELINE"] = "0"
	env["COST_ANOMALY_BASELINE_DAYS"] = "14"
	cfg, err := LoadFrom(env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Cost.AnomalyThresholdPct != 25.5 || cfg.Cost.AnomalyBaselineDays != 14 || !cfg.Cost.MinBaseline().IsZero() {
		t.Errorf("overrides not applied: %+v", cfg.Cost)
	}

	for _, c := range [][2]string{
		{"COST_ANOMALY_THRESHOLD_PCT", "0"},
		{"COST_ANOMALY_THRESHOLD_PCT", "NaN"},
		{"COST_ANOMALY_THRESHOLD_PCT", "+Inf"},
		{"COST_ANOMALY_MIN_BASELINE", "-1"},
		{"COST_ANOMALY_BASELINE_DAYS", "0"},
	} {
		name, bad := c[0], c[1]
		env := validEnv()
		env[name] = bad
		if _, err := LoadFrom(env); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%s: error = %v, want one naming %s", name, bad, err, name)
		}
	}
	env = validEnv()
	env["COST_ANOMALY_MIN_BASELINE"] = "abc"
	if _, err := LoadFrom(env); err == nil || !strings.Contains(err.Error(), "COST_ANOMALY_MIN_BASELINE") {
		t.Errorf("non-decimal baseline: error = %v", err)
	}
}

func TestLoadFrom_InsightsDefaults(t *testing.T) {
	cfg, err := LoadFrom(validEnv())
	if err != nil {
		t.Fatal(err)
	}
	want := Insights{
		Interval: 15 * time.Minute, Window: 168 * time.Hour, IdleAfter: 24 * time.Hour,
		ZombieAfter: 24 * time.Hour, UnderutilizedMinJobs: 5, FailureMinJobs: 10,
		FailureRatePct: 25, CostSpikePct: 50, ManualResolveSnooze: 24 * time.Hour,
	}
	if cfg.Insights != want {
		t.Errorf("Insights = %+v, want %+v", cfg.Insights, want)
	}
}

func TestLoadFrom_InsightsOverridesAndValidation(t *testing.T) {
	env := validEnv()
	env["INSIGHTS_IDLE_AFTER"] = "12h"
	env["INSIGHTS_FAILURE_RATE_PCT"] = "33.5"
	env["INSIGHTS_FAILURE_MIN_JOBS"] = "20"
	cfg, err := LoadFrom(env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Insights.IdleAfter != 12*time.Hour || cfg.Insights.FailureRatePct != 33.5 || cfg.Insights.FailureMinJobs != 20 {
		t.Errorf("overrides not applied: %+v", cfg.Insights)
	}

	for _, c := range [][2]string{
		{"INSIGHTS_INTERVAL", "0s"},
		{"INSIGHTS_WINDOW", "0s"},
		{"INSIGHTS_IDLE_AFTER", "-1h"},
		{"INSIGHTS_ZOMBIE_AFTER", "0s"},
		{"INSIGHTS_UNDERUTILIZED_MIN_JOBS", "0"},
		{"INSIGHTS_FAILURE_MIN_JOBS", "0"},
		{"INSIGHTS_FAILURE_RATE_PCT", "0"},
		{"INSIGHTS_FAILURE_RATE_PCT", "NaN"},
		{"INSIGHTS_COST_SPIKE_PCT", "-5"},
		{"INSIGHTS_COST_SPIKE_PCT", "+Inf"},
		{"INSIGHTS_MANUAL_RESOLVE_SNOOZE", "0s"},
	} {
		name, bad := c[0], c[1]
		env := validEnv()
		env[name] = bad
		if _, err := LoadFrom(env); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%s: error = %v, want one naming %s", name, bad, err, name)
		}
	}
}

func TestLoadFrom_SMTPDefaultsAndLogMailerWhenNoHost(t *testing.T) {
	cfg, err := LoadFrom(validEnv())
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	s := cfg.SMTP
	if s.Host != "" || s.Port != 587 || s.TLS != "starttls" || s.Timeout != 10*time.Second {
		t.Errorf("SMTP defaults = %+v", s)
	}
	if cfg.App.BaseURL != "http://localhost:5173" {
		t.Errorf("App.BaseURL = %q", cfg.App.BaseURL)
	}
}

func TestLoadFrom_SMTPValidation(t *testing.T) {
	ok := func(e map[string]string) map[string]string {
		e["SMTP_HOST"] = "smtp.example.com"
		e["SMTP_FROM"] = "GRM <grm@example.com>"
		return e
	}
	if _, err := LoadFrom(ok(validEnv())); err != nil {
		t.Fatalf("valid SMTP rejected: %v", err)
	}
	cases := []struct {
		name, key, val, want string
	}{
		{"missing from", "SMTP_FROM", "", "SMTP_FROM"},
		{"bad from", "SMTP_FROM", "not an address", "SMTP_FROM"},
		{"port zero", "SMTP_PORT", "0", "SMTP_PORT"},
		{"port too big", "SMTP_PORT", "70000", "SMTP_PORT"},
		{"bad tls", "SMTP_TLS", "ssl", "SMTP_TLS"},
		{"zero timeout", "SMTP_TIMEOUT", "0s", "SMTP_TIMEOUT"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := ok(validEnv())
			e[c.key] = c.val
			_, err := LoadFrom(e)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want mention of %s", err, c.want)
			}
		})
	}
	// Credentials are never sent in cleartext.
	e0 := ok(validEnv())
	e0["SMTP_TLS"], e0["SMTP_USERNAME"], e0["SMTP_PASSWORD"] = "none", "u", "p"
	if _, err := LoadFrom(e0); err == nil || !strings.Contains(err.Error(), "cleartext") {
		t.Errorf("TLS=none with credentials: err = %v, want a cleartext error", err)
	}
	e0["SMTP_USERNAME"], e0["SMTP_PASSWORD"] = "", ""
	if _, err := LoadFrom(e0); err != nil {
		t.Errorf("TLS=none without credentials rejected: %v", err)
	}

	// Without a host nothing else is checked.
	e := validEnv()
	e["SMTP_TLS"] = "bogus"
	if _, err := LoadFrom(e); err != nil {
		t.Errorf("SMTP settings must not be validated when SMTP_HOST is empty: %v", err)
	}
}

func TestSMTPPasswordNeverPrinted(t *testing.T) {
	e := validEnv()
	e["SMTP_HOST"] = "smtp.example.com"
	e["SMTP_FROM"] = "grm@example.com"
	e["SMTP_PASSWORD"] = "smtp-pw-leak-check"
	cfg, err := LoadFrom(e)
	if err != nil {
		t.Fatal(err)
	}
	out := fmt.Sprint(cfg) + fmt.Sprintf("%v %+v %#v", cfg.SMTP, cfg.SMTP, cfg.SMTP) + fmt.Sprint(slog.Any("c", cfg))
	if strings.Contains(out, "smtp-pw-leak-check") {
		t.Errorf("SMTP password leaked: %s", out)
	}
}
