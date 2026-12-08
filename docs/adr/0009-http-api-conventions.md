# 0009. HTTP API conventions

- Status: Proposed
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

Routes sit under `/authorized` and the response shapes don't agree with each other. Errors are sometimes `err.Error()` and sometimes the error value itself, and some failures answer 200 with an error string. About 50 new endpoints are coming, so the conventions have to be fixed first.

## Decision Outcome

- **Base path** `/api/v1`. Public: `/api/v1/auth/*` and `/api/v1/health`. Everything else needs authentication. `/tracking` moves to `/api/v1/tracking` and stays public. The SPA static file serving stays at `/`.
- **Envelope**, written only through `internal/httpapi`:
  - Success: `{"data": <payload>}`. Lists: `{"data": [...], "meta": {"page": 1, "per_page": 25, "total": 123}}`.
  - Error: `{"error": {"code": "not_found", "message": "team not found"}}`.
  - Helpers: `httpapi.OK(c *gin.Context, status int, data any)`, `httpapi.List(c *gin.Context, items any, total int64, p Page)`, `httpapi.Fail(c *gin.Context, err error)`.
- **Errors**: `internal/apperr` defines `type Error struct { Code string; Status int; Message string; Err error }` with `Error()`, `Unwrap()`, `Is(target error) bool` (compares Code). Sentinels: `ErrNotFound`(404 `not_found`), `ErrForbidden`(403 `forbidden`), `ErrUnauthorized`(401 `unauthorized`), `ErrConflict`(409 `conflict`), `ErrValidation`(422 `validation_failed`), `ErrNoGitlabCredentials`(412 `gitlab_credentials_missing`), `ErrUpstream`(502 `gitlab_error`), `ErrKeycloakUpstream`(502 `keycloak_error`, added in phase 03). `apperr.Validation(msg string) error` and `apperr.Wrap(sentinel *Error, msg string, cause error) error`. `httpapi.Fail` maps `gorm.ErrRecordNotFound` to 404, and any error that isn't an `apperr` to 500 `internal` with a generic message (the cause is logged, not returned).
- **Pagination**: query `page` (1-based, default 1) and `per_page` (default 25, max 100). `httpapi.ParsePage(c) (Page, error)`. `Page{Page, PerPage int}` with `Offset() int`.
- **Time**: RFC 3339 in UTC in both directions. Range filters are `from` and `to` (to is exclusive). Defaults: `to = now`, `from = to - 30d`. The maximum range is 366 days (`ErrValidation` beyond it). Buckets `bucket=hour|day|week|month`, computed in UTC. A week starts on Monday (ISO).
- **IDs** in paths are internal ids (`uint64`) and are parsed with `httpapi.ParseID(c, "id") (uint64, error)`.
- **Multi-value filters** are repeated query params (`?tag=docker&tag=linux`) or comma-separated (`?runner_id=1,2`); both are accepted.
- **Methods**: `POST` creates (201), `PUT` replaces mutable fields (200), `DELETE` returns 204 with no body (except runner unassign, ADR-0007).
- **CORS**: allowed origins come from `HTTP.CORSOrigins` (config) and are registered once, on the root engine.

### Consequences

- Bad: breaking change for the existing frontend. It has to move to `/api/v1` and the new envelope.
