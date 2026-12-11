# Architecture Decision Records

This folder records the significant architectural decisions for `grm-back`. The format is [MADR](https://adr.github.io/madr/) 3.x.

## Conventions

- One decision per file, named `NNNN-kebab-case-title.md`. Numbers are sequential and never reused.
- Statuses: `Proposed`, then `Accepted`, then optionally `Deprecated` or `Superseded by ADR-NNNN`.
- Once an ADR is `Accepted`, its decision text doesn't change. To change a decision, write a new ADR and mark the old one `Superseded`. Fixing typos and adding links is fine.
- New ADRs start from `template.md`.
- A pull request that implements or changes an architectural decision links the ADR in its description.

## Index

| # | Title | Status |
|---|-------|--------|
| [0001](0001-record-architecture-decisions.md) | Record architecture decisions | Accepted |
| [0002](0002-project-layout-and-dependency-injection.md) | Project layout (`internal/`) and explicit dependency injection | Proposed |
| [0003](0003-configuration-from-environment.md) | Typed configuration loaded from the environment | Proposed |
| [0004](0004-schema-migrations-with-golang-migrate.md) | Schema migrations with golang-migrate | Proposed |
| [0005](0005-dual-authentication-keycloak-and-gitlab.md) | Dual authentication (Keycloak and GitLab OAuth), local users canonical | Proposed |
| [0006](0006-gitlab-api-credentials.md) | GitLab API credentials: OAuth tokens with optional PAT override, encrypted at rest | Proposed |
| [0007](0007-team-owned-runners.md) | Team-owned runners, personal teams, exclusive or shared assignment | Proposed |
| [0008](0008-authorization-model.md) | Authorization: team roles and system admin | Proposed |
| [0009](0009-http-api-conventions.md) | HTTP API conventions | Proposed |
| [0010](0010-cost-model-and-calculation.md) | Cost models and cost calculation | Proposed |
| [0011](0011-insights-and-alerts.md) | Insights detection and alert evaluation | Proposed |
| [0012](0012-email-delivery-via-smtp.md) | Email delivery via SMTP | Proposed |
| [0013](0013-testing-strategy.md) | Testing strategy | Proposed |
| [0014](0014-job-synchronization-strategy.md) | Job synchronization strategy (cursor plus refresh of unfinished jobs) | Proposed |
| [0015](0015-postgresql.md) | PostgreSQL instead of MySQL | Accepted |
