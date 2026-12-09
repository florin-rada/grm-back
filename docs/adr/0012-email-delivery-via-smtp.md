# 0012. Email delivery via SMTP

- Status: Proposed
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

Alerts need email. The `email` package is empty. Tying the service to one provider's API would make it harder to self-host.

## Decision Outcome

- `internal/email` defines `type Message struct { To []string; Subject, TextBody, HTMLBody string }` and `type Mailer interface { Send(ctx context.Context, m Message) error }`.
- `SMTPMailer` uses `github.com/wneessen/go-mail` (maintained, handles STARTTLS and auth, builds MIME multipart). Config: `SMTP.Host`, `SMTP.Port` (587), `SMTP.Username`, `SMTP.Password` (secret), `SMTP.From`, `SMTP.TLS` (`starttls|tls|none`, default `starttls`), `SMTP.Timeout` (10 s).
- `LogMailer` writes the message to `slog` and is used when `SMTP.Host == ""` (dev) and in tests. `RecordingMailer` (in `internal/email/emailtest`) stores messages for assertions.
- Templates are `text/template` and `html/template` files embedded from `internal/email/templates`.
- A failed send is logged and leaves no `alert_deliveries` row, so the next run retries it.

### Consequences

- Good: works with any provider, and is easy to test.
- Bad: there's no delivery tracking (bounces).
