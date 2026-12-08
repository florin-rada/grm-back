# 0005. Dual authentication (Keycloak and GitLab OAuth), local users canonical

- Status: Proposed
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

Today, login is a Keycloak password grant (`POST /login`). The middleware introspects the Keycloak token on every request and puts the Keycloak `sub` (a string) into the context as `user_id`. Runners, jobs and credentials are keyed by that string. A GitLab OAuth flow (PKCE) was started, but its users can't get past the Keycloak middleware, and returning users get a duplicate-key error. The decision is to **support both** login methods.

## Decision Drivers

- One identity per person, whichever provider they use.
- Middleware that doesn't depend on any provider.
- Don't call the identity provider on every request.

## Considered Options

1. GitLab only (drop Keycloak).
2. **Both providers, with the local `users` table canonical.**
3. Keycloak brokering GitLab.

## Decision Outcome

Chosen option: **2**.

- `users` (public DB): `id BIGINT UNSIGNED PK`, `email UNIQUE`, `username`, `full_name`, `is_admin BOOL`, `keycloak_sub VARCHAR NULL UNIQUE`, `gitlab_user_id BIGINT NULL UNIQUE`, timestamps.
- **Login resolution**, in `UserService.ResolveLogin(ctx, ExternalIdentity) (*user.User, error)`:
  1. Look up the user by provider id (`keycloak_sub` or `gitlab_user_id`). If found, update the profile fields and return the user.
  2. Otherwise, if the provider reports the email as verified (Keycloak `email_verified`; GitLab `confirmed_at != nil`), look up the user by email. If found, attach the provider id (account linking) and return the user.
  3. Otherwise, if the email belongs to an existing user but isn't verified, return `apperr.ErrConflict` ("email in use; log in with the other provider to link"). Never link on an unverified email.
  4. Otherwise create the user. On creation, also create the user's **personal team** (ADR-0007) in the same transaction.
- **Session** (gormstore, private DB, cookie `GILMO_SESSION`): `uid` (uint64), `provider` ("keycloak" | "gitlab"), plus the Keycloak access and refresh tokens **only** for Keycloak sessions. GitLab OAuth tokens aren't stored in the session; they go to `gitlab_credentials` (ADR-0006).
- **Middleware** `RequireAuth`: reads `uid` from the session. If `provider == keycloak`, it re-validates the Keycloak token at most once every `Session.RevalidateInterval` (default 5m, with the last check time kept in the session) and refreshes it when it has expired. If the refresh fails, it clears the session and returns 401. For `gitlab` sessions, the session itself is the proof of login: the GitLab token is only refreshed when the GitLab API is called. It then loads the user and calls `authctx.SetUser`. Every failure path calls `c.Abort()`.
- **Routes** under `/api/v1/auth`: `GET gitlab/login`, `GET gitlab/callback`, `POST keycloak/login`, `POST keycloak/register`, `POST logout`, `GET me`. Keycloak routes are registered only when `Keycloak.Enabled`. The old `/validate_token` and `/refresh_token` endpoints are removed, because the middleware handles refresh.
- After the callback, the user is redirected to `GitLab.PostLoginRedirect` (from config), never to the `Referer` header. This prevents open redirects.
- OAuth `state` comes from `crypto/rand` (32 bytes, base64url), not from `math/rand`.

### Consequences

- Good: the data model doesn't depend on the provider, and per-request latency drops.
- Bad: email-based linking trusts that the provider verified the email. Mitigated by linking only when the email is verified.
- Follow-up: the synchronizer lists users from the DB, not from `keycloak.GetUsers()`.
