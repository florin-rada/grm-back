// Package config loads the typed application configuration from environment
// variables (see docs/adr/0003-configuration-from-environment.md).
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/mail"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/shopspring/decimal"
)

// Config is the complete application configuration. Every field is read from
// the environment; the envPrefix of each sub-struct is prepended to the
// env names of its fields.
type Config struct {
	HTTP      HTTP     `envPrefix:"HTTP_"`
	PublicDB  DB       `envPrefix:"DB_"`
	PrivateDB DB       `envPrefix:"TOKENS_DB_"`
	Session   Session  `envPrefix:"SESSION_"`
	Crypto    Crypto   `envPrefix:"CRYPTO_"`
	Keycloak  Keycloak `envPrefix:"KEYCLOAK_"`
	GitLab    GitLab   `envPrefix:"GITLAB_"`
	Sync      Sync     `envPrefix:"SYNC_"`
	Cost      Cost     `envPrefix:"COST_"`
	Insights  Insights `envPrefix:"INSIGHTS_"`
	SMTP      SMTP     `envPrefix:"SMTP_"`
	App       App      `envPrefix:"APP_"`
}

// App holds settings about the application's public face.
type App struct {
	// BaseURL is the frontend origin used for links in emails.
	BaseURL string `env:"BASE_URL" envDefault:"http://localhost:5173"`
}

// SMTP configures email delivery (see docs/adr/0012-email-delivery-via-smtp.md).
// An empty Host selects the log mailer and disables the other checks.
type SMTP struct {
	Host     string        `env:"HOST"`
	Port     int           `env:"PORT" envDefault:"587"`
	Username string        `env:"USERNAME"`
	Password string        `env:"PASSWORD" secret:"true"`
	From     string        `env:"FROM"`
	TLS      string        `env:"TLS" envDefault:"starttls"` // starttls | tls | none
	Timeout  time.Duration `env:"TIMEOUT" envDefault:"10s"`
}

// String and GoString redact the password so printing an SMTP value with any
// fmt verb cannot leak it.
func (s SMTP) String() string {
	return fmt.Sprintf("{Host:%s Port:%d Username:%s Password:[redacted] From:%s TLS:%s Timeout:%s}",
		s.Host, s.Port, s.Username, s.From, s.TLS, s.Timeout)
}

// GoString implements fmt.GoStringer.
func (s SMTP) GoString() string { return s.String() }

// Insights configures runner insight detection (see docs/adr/0011-insights-and-alerts.md).
type Insights struct {
	Interval             time.Duration `env:"INTERVAL" envDefault:"15m"`
	Window               time.Duration `env:"WINDOW" envDefault:"168h"`
	IdleAfter            time.Duration `env:"IDLE_AFTER" envDefault:"24h"`
	ZombieAfter          time.Duration `env:"ZOMBIE_AFTER" envDefault:"24h"`
	UnderutilizedMinJobs int           `env:"UNDERUTILIZED_MIN_JOBS" envDefault:"5"`
	FailureMinJobs       int           `env:"FAILURE_MIN_JOBS" envDefault:"10"`
	FailureRatePct       float64       `env:"FAILURE_RATE_PCT" envDefault:"25"`
	CostSpikePct         float64       `env:"COST_SPIKE_PCT" envDefault:"50"`
	ManualResolveSnooze  time.Duration `env:"MANUAL_RESOLVE_SNOOZE" envDefault:"24h"`
}

// Cost configures cost anomaly detection (see docs/adr/0010-cost-model-and-calculation.md).
type Cost struct {
	AnomalyThresholdPct float64 `env:"ANOMALY_THRESHOLD_PCT" envDefault:"50"`
	// AnomalyMinBaseline is a decimal string; Validate parses it. Read it
	// through MinBaseline.
	AnomalyMinBaseline  string `env:"ANOMALY_MIN_BASELINE" envDefault:"1.00"`
	AnomalyBaselineDays int    `env:"ANOMALY_BASELINE_DAYS" envDefault:"7"`

	minBaseline decimal.Decimal
}

// MinBaseline returns AnomalyMinBaseline parsed by Validate.
func (c Cost) MinBaseline() decimal.Decimal { return c.minBaseline }

// Sync configures the synchronizer (see docs/adr/0014-job-synchronization-strategy.md).
type Sync struct {
	Interval            time.Duration `env:"INTERVAL" envDefault:"60s"`
	BackfillDays        int           `env:"BACKFILL_DAYS" envDefault:"30"`
	MaxPagesPerRun      int           `env:"MAX_PAGES_PER_RUN" envDefault:"50"`
	MaxOpenJobRefresh   int           `env:"MAX_OPEN_JOB_REFRESH" envDefault:"100"`
	MaxNewPipelineFetch int           `env:"MAX_NEW_PIPELINE_FETCH" envDefault:"100"`
	Concurrency         int           `env:"CONCURRENCY" envDefault:"8"`
	RunnerTimeout       time.Duration `env:"RUNNER_TIMEOUT" envDefault:"2m"`
}

// Crypto holds the key for sealing secrets at rest (see
// docs/adr/0006-gitlab-api-credentials.md).
type Crypto struct {
	// Key is CRYPTO_KEY, base64 of 32 bytes. Decoded by parseBytes.
	Key []byte `env:"KEY,required,notEmpty" secret:"true"`
}

// envOptions returns fresh parser options (no shared mutable state). []byte
// fields are decoded from base64; CRYPTO_KEY is the only []byte field, so the
// decode error names it. Give a new []byte field its own type if added.
func envOptions() env.Options {
	return env.Options{
		FuncMap: map[reflect.Type]env.ParserFunc{
			reflect.TypeOf([]byte(nil)): parseBytes,
		},
	}
}

// parseBytes base64-decodes a []byte field. Its error names the variable but
// never the value, so a bad key cannot leak into logs.
func parseBytes(v string) (any, error) {
	b, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil, errors.New("CRYPTO_KEY must be standard base64 encoded")
	}
	return b, nil
}

type HTTP struct {
	Addr        string   `env:"ADDR" envDefault:":8080"`
	CORSOrigins []string `env:"CORS_ORIGINS" envSeparator:"," envDefault:"http://localhost:5173"`
	StaticDir   string   `env:"STATIC_DIR"`
}

type DB struct {
	Host         string `env:"HOST,required,notEmpty"`
	Port         int    `env:"PORT" envDefault:"5432"`
	User         string `env:"USER,required,notEmpty"`
	Password     string `env:"PASS,required,notEmpty" secret:"true"`
	Name         string `env:"NAME,required,notEmpty"`
	SSLMode      string `env:"SSLMODE" envDefault:"prefer"` // libpq sslmode: disable, allow, prefer, require, verify-ca, verify-full
	MaxOpenConns int    `env:"MAX_OPEN_CONNS" envDefault:"20"`
}

// DSN returns the PostgreSQL connection URL for the database, with the
// session time zone set to UTC. User and password are escaped by net/url, so
// special characters are safe. The result contains the password: never log it.
func (d DB) DSN() string {
	sslMode := d.SSLMode
	if sslMode == "" {
		sslMode = "prefer"
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(d.User, d.Password),
		Host:     net.JoinHostPort(d.Host, strconv.Itoa(d.Port)),
		Path:     "/" + d.Name,
		RawQuery: url.Values{"sslmode": {sslMode}, "timezone": {"UTC"}}.Encode(),
	}
	return u.String()
}

type Session struct {
	Secret             string        `env:"SECRET,required,notEmpty" secret:"true"`
	Secure             bool          `env:"SECURE" envDefault:"true"`
	MaxAge             time.Duration `env:"MAX_AGE" envDefault:"24h"`
	RevalidateInterval time.Duration `env:"REVALIDATE_INTERVAL" envDefault:"5m"`
}

type Keycloak struct {
	Enabled        bool   `env:"ENABLED" envDefault:"true"`
	Host           string `env:"HOST"`
	ClientID       string `env:"CLIENT_ID"`
	Realm          string `env:"REALM"`
	Secret         string `env:"SECRET" secret:"true"`
	AdminCLISecret string `env:"ADMIN_CLI_SECRET" secret:"true"`
}

type GitLab struct {
	APIURL            string `env:"API_URL" envDefault:"https://gitlab.com/api/v4"`
	ClientID          string `env:"API_KEY,required,notEmpty"`
	ClientSecret      string `env:"SECRET_KEY,required,notEmpty" secret:"true"`
	AuthURL           string `env:"AUTH_URL"`
	TokenURL          string `env:"TOKEN_URL"`
	RedirectURL       string `env:"REDIRECT_URL,required,notEmpty"`
	PostLoginRedirect string `env:"POST_LOGIN_REDIRECT" envDefault:"/"`
	// AllowedInstances are the GitLab API base URLs the user may connect to.
	// Defaults to [APIURL] in Validate when empty.
	AllowedInstances []string `env:"ALLOWED_INSTANCES" envSeparator:","`
}

// Load reads the configuration from the process environment, validates it and
// returns every problem at once.
func Load() (*Config, error) {
	cfg := new(Config)
	return finish(cfg, env.ParseWithOptions(cfg, envOptions()))
}

// LoadFrom is Load with an explicit set of variables instead of the process
// environment. It exists for tests.
func LoadFrom(vars map[string]string) (*Config, error) {
	cfg := new(Config)
	opts := envOptions()
	opts.Environment = vars
	return finish(cfg, env.ParseWithOptions(cfg, opts))
}

// finish validates the parsed config even when parsing failed, so that the
// caller sees every problem in one error.
func finish(cfg *Config, parseErr error) (*Config, error) {
	if err := errors.Join(parseErr, cfg.Validate()); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate checks the rules the struct tags cannot express. It also fills in
// the GitLab OAuth endpoints derived from APIURL when they are not set.
func (c *Config) Validate() error {
	var errs []error

	if len(c.Session.Secret) < 32 {
		errs = append(errs, errors.New("SESSION_SECRET must be at least 32 bytes"))
	}

	// A failed base64 decode leaves Key empty; that error is already reported
	// by the parser, so only a decoded key of the wrong length is checked here.
	if n := len(c.Crypto.Key); n != 0 && n != 32 {
		errs = append(errs, fmt.Errorf("CRYPTO_KEY must decode to 32 bytes, got %d", n))
	}

	if c.Keycloak.Enabled {
		required := []struct{ name, value string }{
			{"KEYCLOAK_HOST", c.Keycloak.Host},
			{"KEYCLOAK_CLIENT_ID", c.Keycloak.ClientID},
			{"KEYCLOAK_REALM", c.Keycloak.Realm},
			{"KEYCLOAK_SECRET", c.Keycloak.Secret},
			{"KEYCLOAK_ADMIN_CLI_SECRET", c.Keycloak.AdminCLISecret},
		}
		for _, r := range required {
			if r.value == "" {
				errs = append(errs, fmt.Errorf("%s is required when KEYCLOAK_ENABLED is true", r.name))
			}
		}
	}

	if u, err := url.Parse(c.GitLab.APIURL); err != nil || !u.IsAbs() {
		errs = append(errs, fmt.Errorf("GITLAB_API_URL must be an absolute URL, got %q", c.GitLab.APIURL))
	}
	c.GitLab.AllowedInstances = trimNonEmpty(c.GitLab.AllowedInstances)
	if len(c.GitLab.AllowedInstances) == 0 {
		c.GitLab.AllowedInstances = []string{c.GitLab.APIURL}
	}
	base := strings.TrimSuffix(c.GitLab.APIURL, "/api/v4")
	if c.GitLab.AuthURL == "" {
		c.GitLab.AuthURL = base + "/oauth/authorize"
	}
	if c.GitLab.TokenURL == "" {
		c.GitLab.TokenURL = base + "/oauth/token"
	}

	syncChecks := []struct {
		name string
		ok   bool
	}{
		{"SYNC_INTERVAL", c.Sync.Interval > 0},
		{"SYNC_BACKFILL_DAYS", c.Sync.BackfillDays > 0},
		{"SYNC_MAX_PAGES_PER_RUN", c.Sync.MaxPagesPerRun > 0},
		{"SYNC_MAX_OPEN_JOB_REFRESH", c.Sync.MaxOpenJobRefresh > 0},
		{"SYNC_MAX_NEW_PIPELINE_FETCH", c.Sync.MaxNewPipelineFetch > 0},
		{"SYNC_CONCURRENCY", c.Sync.Concurrency > 0},
		{"SYNC_RUNNER_TIMEOUT", c.Sync.RunnerTimeout > 0},
	}
	for _, sc := range syncChecks {
		if !sc.ok {
			errs = append(errs, fmt.Errorf("%s must be greater than 0", sc.name))
		}
	}

	if d, err := decimal.NewFromString(strings.TrimSpace(c.Cost.AnomalyMinBaseline)); err != nil || d.IsNegative() {
		errs = append(errs, fmt.Errorf("COST_ANOMALY_MIN_BASELINE must be a decimal >= 0, got %q", c.Cost.AnomalyMinBaseline))
	} else {
		c.Cost.minBaseline = d
	}
	if !(c.Cost.AnomalyThresholdPct > 0) || math.IsInf(c.Cost.AnomalyThresholdPct, 0) { // also rejects NaN
		errs = append(errs, errors.New("COST_ANOMALY_THRESHOLD_PCT must be greater than 0"))
	}
	if c.Cost.AnomalyBaselineDays <= 0 {
		errs = append(errs, errors.New("COST_ANOMALY_BASELINE_DAYS must be greater than 0"))
	}

	insightChecks := []struct {
		name string
		ok   bool
	}{
		{"INSIGHTS_INTERVAL", c.Insights.Interval > 0},
		{"INSIGHTS_WINDOW", c.Insights.Window > 0},
		{"INSIGHTS_IDLE_AFTER", c.Insights.IdleAfter > 0},
		{"INSIGHTS_ZOMBIE_AFTER", c.Insights.ZombieAfter > 0},
		{"INSIGHTS_UNDERUTILIZED_MIN_JOBS", c.Insights.UnderutilizedMinJobs > 0},
		{"INSIGHTS_FAILURE_MIN_JOBS", c.Insights.FailureMinJobs > 0},
		{"INSIGHTS_FAILURE_RATE_PCT", positiveFinite(c.Insights.FailureRatePct)},
		{"INSIGHTS_COST_SPIKE_PCT", positiveFinite(c.Insights.CostSpikePct)},
		{"INSIGHTS_MANUAL_RESOLVE_SNOOZE", c.Insights.ManualResolveSnooze > 0},
	}
	for _, ic := range insightChecks {
		if !ic.ok {
			errs = append(errs, fmt.Errorf("%s must be greater than 0", ic.name))
		}
	}

	if c.SMTP.Host != "" {
		if _, err := mail.ParseAddress(c.SMTP.From); err != nil {
			errs = append(errs, errors.New("SMTP_FROM must be a valid email address when SMTP_HOST is set"))
		}
		if c.SMTP.Port < 1 || c.SMTP.Port > 65535 {
			errs = append(errs, fmt.Errorf("SMTP_PORT must be between 1 and 65535, got %d", c.SMTP.Port))
		}
		if !slices.Contains([]string{"starttls", "tls", "none"}, c.SMTP.TLS) {
			errs = append(errs, fmt.Errorf("SMTP_TLS must be one of starttls, tls, none, got %q", c.SMTP.TLS))
		}
		if c.SMTP.Timeout <= 0 {
			errs = append(errs, errors.New("SMTP_TIMEOUT must be greater than 0"))
		}
		if c.SMTP.TLS == "none" && (c.SMTP.Username != "" || c.SMTP.Password != "") {
			errs = append(errs, errors.New("SMTP_TLS=none would send SMTP credentials in cleartext: use starttls or tls"))
		}
	}

	return errors.Join(errs...)
}

// positiveFinite reports whether f is > 0 and neither NaN nor Inf.
func positiveFinite(f float64) bool { return f > 0 && !math.IsInf(f, 0) }

// trimNonEmpty returns the values with surrounding whitespace removed, dropping
// entries that are empty after trimming.
func trimNonEmpty(in []string) []string {
	var out []string
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// LogValue renders the configuration for slog with every field tagged
// secret:"true" replaced by "[redacted]". Sub-structs are logged as groups.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(redactAttrs(reflect.ValueOf(c))...)
}

func redactAttrs(v reflect.Value) []slog.Attr {
	t := v.Type()
	attrs := make([]slog.Attr, 0, t.NumField())
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		fv := v.Field(i)
		switch {
		case f.Tag.Get("secret") == "true":
			attrs = append(attrs, slog.String(f.Name, "[redacted]"))
		case fv.Kind() == reflect.Struct:
			attrs = append(attrs, slog.Attr{Key: f.Name, Value: slog.GroupValue(redactAttrs(fv)...)})
		default:
			attrs = append(attrs, slog.Any(f.Name, fv.Interface()))
		}
	}
	return attrs
}

// String renders the configuration as key=value pairs with every secret
// redacted. The ADR requires Config.String to redact as well as LogValue.
// fmt uses it when a Config is printed, including through slog.Any.
func (c Config) String() string {
	var b strings.Builder
	writeRedacted(&b, "", redactAttrs(reflect.ValueOf(c)))
	return b.String()
}

func writeRedacted(b *strings.Builder, prefix string, attrs []slog.Attr) {
	for _, a := range attrs {
		if a.Value.Kind() == slog.KindGroup {
			writeRedacted(b, prefix+a.Key+".", a.Value.Group())
			continue
		}
		b.WriteString(prefix + a.Key + "=" + a.Value.String() + " ")
	}
}

// DBConfig is the subset of Config needed by tools that only touch the
// databases (cmd/migrate), so they need no GitLab, Keycloak or session values.
type DBConfig struct {
	PublicDB  DB `envPrefix:"DB_"`
	PrivateDB DB `envPrefix:"TOKENS_DB_"`
}

// LoadDB reads only the database settings from the process environment.
func LoadDB() (*DBConfig, error) {
	cfg := new(DBConfig)
	if err := env.Parse(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// LoadDBFrom is LoadDB with an explicit set of variables. It exists for tests.
func LoadDBFrom(vars map[string]string) (*DBConfig, error) {
	cfg := new(DBConfig)
	if err := env.ParseWithOptions(cfg, env.Options{Environment: vars}); err != nil {
		return nil, err
	}
	return cfg, nil
}
