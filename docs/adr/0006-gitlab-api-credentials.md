# 0006. GitLab API credentials: OAuth tokens with optional PAT override, encrypted at rest

- Status: Proposed
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

API calls to GitLab currently use a personal access token (PAT) the user pastes into `gitlab_details`, stored as plaintext. Users who log in with GitLab already grant OAuth scopes (`read_api`, …). Some users need a PAT with more rights, for example an admin service account that can see instance runners. The synchronizer runs without a user present, so it needs credentials that last.

## Decision Drivers

- The synchronizer must work unattended, so OAuth tokens need refreshing.
- A database dump on its own must not expose any secret.
- Users can choose a PAT instead.

## Decision Outcome

- Private DB table `gitlab_credentials`: `user_id BIGINT UNSIGNED PK`, `instance_url`, `oauth_access_token_enc VARBINARY NULL`, `oauth_refresh_token_enc VARBINARY NULL`, `oauth_expires_at DATETIME NULL`, `pat_enc VARBINARY NULL`, `pat_instance_url NULL`, `updated_at`. `user_id` refers to the public `users.id` without a database FK, because it's a different database. The application keeps them consistent.
- Encryption: AES-256-GCM, random 12-byte nonce prefixed to the ciphertext, key from `CRYPTO_KEY` (base64 of 32 bytes, required). The cipher lives in `internal/crypto` as `Sealer` with `Seal(plain []byte) ([]byte, error)` and `Open(sealed []byte) ([]byte, error)`. Key rotation is out of scope; the format reserves a 1-byte key-version prefix (`0x01`).
- **Which credential is used**, in `gitlabx.ClientFactory.ForUser(ctx, userID) (*gl.Client, error)`: the PAT if one is set, otherwise the OAuth token, refreshed through `oauth2.TokenSource` when it's within 60 s of expiry. A refreshed token is written back. If the user has neither, return `apperr.ErrNoGitlabCredentials`.
- Refreshing must be safe across processes: the write-back is a conditional update (`WHERE user_id=? AND updated_at=?`). If the row was changed in the meantime, reload it and use the stored token.
- Endpoints: `PUT /api/v1/me/gitlab/pat` (body `{instance_url, token}`; the token is checked with `GET /user` before it's stored), `DELETE /api/v1/me/gitlab/pat`, `GET /api/v1/me/gitlab` (returns `{has_oauth, has_pat, instance_url, pat_instance_url}`, **never** a token).
- The old `POST /git_details` endpoint and the `gitlab_details` table are removed.
- Keycloak-only users can't call GitLab until they either set a PAT or log in with GitLab once, which links the accounts and stores OAuth tokens.

### Consequences

- Good: unattended sync works, and secrets are encrypted.
- Bad: losing `CRYPTO_KEY` means every user has to log in or enter their PAT again.
