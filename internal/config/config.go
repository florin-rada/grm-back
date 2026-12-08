// Package config loads the typed application configuration from environment
// variables (see docs/adr/0003-configuration-from-environment.md).
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"reflect"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

// Config is the complete application configuration. Every field is read from
// the environment; the envPrefix of each sub-struct is prepended to the
// env names of its fields.
type Config struct {
	HTTP      HTTP     `envPrefix:"HTTP_"`
	PublicDB  DB       `envPrefix:"DB_"`
	PrivateDB DB       `envPrefix:"TOKENS_DB_"`
	Session   Session  `envPrefix:"SESSION_"`
	Keycloak  Keycloak `envPrefix:"KEYCLOAK_"`
	GitLab    GitLab   `envPrefix:"GITLAB_"`
}

type HTTP struct {
	Addr        string   `env:"ADDR" envDefault:":8080"`
	CORSOrigins []string `env:"CORS_ORIGINS" envSeparator:"," envDefault:"http://localhost:5173"`
	StaticDir   string   `env:"STATIC_DIR"`
}

type DB struct {
	Host         string `env:"HOST,required,notEmpty"`
	Port         int    `env:"PORT" envDefault:"3306"`
	User         string `env:"USER,required,notEmpty"`
	Password     string `env:"PASS,required,notEmpty" secret:"true"`
	Name         string `env:"NAME,required,notEmpty"`
	MaxOpenConns int    `env:"MAX_OPEN_CONNS" envDefault:"20"`
}

// DSN returns the MySQL data source name for the database. multiStatements
// adds the driver option that allows several statements in one call.
func (d DB) DSN(multiStatements bool) string {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=true&loc=UTC",
		d.User, d.Password, d.Host, d.Port, d.Name)
	if multiStatements {
		dsn += "&multiStatements=true"
	}
	return dsn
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
}

// Load reads the configuration from the process environment, validates it and
// returns every problem at once.
func Load() (*Config, error) {
	cfg := new(Config)
	return finish(cfg, env.Parse(cfg))
}

// LoadFrom is Load with an explicit set of variables instead of the process
// environment. It exists for tests.
func LoadFrom(vars map[string]string) (*Config, error) {
	cfg := new(Config)
	return finish(cfg, env.ParseWithOptions(cfg, env.Options{Environment: vars}))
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

	if c.Keycloak.Enabled {
		required := []struct{ name, value string }{
			{"KEYCLOAK_HOST", c.Keycloak.Host},
			{"KEYCLOAK_CLIENT_ID", c.Keycloak.ClientID},
			{"KEYCLOAK_REALM", c.Keycloak.Realm},
			{"KEYCLOAK_SECRET", c.Keycloak.Secret},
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
	base := strings.TrimSuffix(c.GitLab.APIURL, "/api/v4")
	if c.GitLab.AuthURL == "" {
		c.GitLab.AuthURL = base + "/oauth/authorize"
	}
	if c.GitLab.TokenURL == "" {
		c.GitLab.TokenURL = base + "/oauth/token"
	}

	return errors.Join(errs...)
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
