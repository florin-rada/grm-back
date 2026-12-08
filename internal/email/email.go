// Package email sends mail (see docs/adr/0012-email-delivery-via-smtp.md).
package email

import (
	"context"
	"log/slog"

	"github.com/florin-rada/grm-back/internal/config"
)

// Message is one outgoing email. Subject must be fixed text, never built from
// user data; user data belongs in the escaped bodies only.
type Message struct {
	To                 []string
	Subject            string
	TextBody, HTMLBody string
}

// Mailer sends a Message.
type Mailer interface {
	Send(ctx context.Context, m Message) error
}

// FromConfig returns an SMTPMailer, or a LogMailer when cfg.Host is empty.
func FromConfig(cfg config.SMTP, l *slog.Logger) (Mailer, error) {
	if cfg.Host == "" {
		return NewLogMailer(l), nil
	}
	return NewSMTPMailer(cfg)
}
