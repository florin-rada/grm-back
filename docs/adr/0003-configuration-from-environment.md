# 0003. Typed configuration loaded from the environment

- Status: Proposed
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

Configuration is read with `os.Getenv` in `database`, `models/keycloak`, `config` and `cmd/server`. There are no defaults, and most values aren't checked: a missing DB host fails later with a confusing driver error. `.env` and the code don't agree (`REDIRECT_URL` vs `GITLAB_REDIRECT_URL`).

## Decision Drivers

- Fail fast at start-up, and report every missing or invalid value at once.
- One place that documents every setting.
- No new heavyweight dependency.

## Considered Options

1. A hand-written `Load(getenv func(string) string) (*Config, error)` using the stdlib.
2. `kelseyhightower/envconfig` or `caarlos0/env` struct tags.
3. Viper.

## Decision Outcome

Chosen option: **2, `github.com/caarlos0/env/v11`**. Struct tags (`env:"DB_HOST,required"`, `envDefault:"5432"`) document each setting where it's declared, and the library reports every error together. Validation the tags can't express is done in `(*Config).Validate() error`.

- `config.Load() (*Config, error)` reads from the process environment. `config.LoadFrom(env map[string]string) (*Config, error)` exists for tests.
- Sub-structs: `HTTP`, `PublicDB`, `PrivateDB`, `Session`, `Keycloak`, `GitLab`, `Crypto`, `SMTP`, `Sync`, `Insights`, `Cost`. Field lists are in plan 02. Sub-structs that a later phase owns are added by that phase.
- `Keycloak.Enabled bool` (default `true`). When it's false, the Keycloak routes aren't registered and the Keycloak settings aren't required.
- `.env` files are only for local development. Loading them stays outside the binary (shell or IDE).
- `Config.String()`/`LogValue()` redacts every field tagged `secret:"true"`.

### Consequences

- Good: start-up fails with one clear error that lists every bad setting.
- Bad: adds one small dependency.
