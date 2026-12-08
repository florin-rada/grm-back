package email

import (
	"context"
	"log/slog"
)

// LogMailer logs that a message would have been sent. It never logs the body or
// the addresses, because bodies hold user data.
type LogMailer struct{ l *slog.Logger }

// NewLogMailer returns a LogMailer writing to l (slog.Default when nil).
func NewLogMailer(l *slog.Logger) *LogMailer {
	if l == nil {
		l = slog.Default()
	}
	return &LogMailer{l: l}
}

// Send implements Mailer.
func (m *LogMailer) Send(ctx context.Context, msg Message) error {
	m.l.InfoContext(ctx, "email not sent (SMTP_HOST is empty)",
		"recipients", len(msg.To),
		"subject", msg.Subject,
		"text_bytes", len(msg.TextBody),
		"html_bytes", len(msg.HTMLBody))
	return nil
}
