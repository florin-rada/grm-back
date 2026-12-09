package email

import (
	"context"
	"errors"
	"fmt"
	"net/mail"

	gomail "github.com/wneessen/go-mail"

	"github.com/florin-rada/grm-back/internal/config"
)

// SMTPMailer delivers mail through an SMTP server using go-mail.
type SMTPMailer struct {
	cfg  config.SMTP
	opts []gomail.Option
}

// NewSMTPMailer validates cfg and prepares the client options.
func NewSMTPMailer(cfg config.SMTP) (*SMTPMailer, error) {
	if cfg.Host == "" {
		return nil, errors.New("email: SMTP host is empty")
	}
	if _, err := mail.ParseAddress(cfg.From); err != nil {
		return nil, errors.New("email: SMTP from address is invalid")
	}
	opts := []gomail.Option{gomail.WithPort(cfg.Port), gomail.WithTimeout(cfg.Timeout)}
	switch cfg.TLS {
	case "starttls":
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSMandatory))
	case "tls":
		opts = append(opts, gomail.WithSSL())
	case "none":
		opts = append(opts, gomail.WithTLSPolicy(gomail.NoTLS))
	default:
		return nil, fmt.Errorf("email: unknown SMTP TLS mode %q", cfg.TLS)
	}
	if cfg.Username != "" {
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthAutoDiscover),
			gomail.WithUsername(cfg.Username), gomail.WithPassword(cfg.Password))
	}
	return &SMTPMailer{cfg: cfg, opts: opts}, nil
}

// String omits the password so the mailer is safe to print or log.
func (m *SMTPMailer) String() string {
	return fmt.Sprintf("SMTPMailer{%s:%d tls=%s}", m.cfg.Host, m.cfg.Port, m.cfg.TLS)
}

// GoString implements fmt.GoStringer.
func (m *SMTPMailer) GoString() string { return m.String() }

// Send implements Mailer. Errors carry go-mail's message, which does not
// include credentials.
func (m *SMTPMailer) Send(ctx context.Context, msg Message) error {
	if len(msg.To) == 0 {
		return errors.New("email: message has no recipients")
	}
	out := gomail.NewMsg()
	if err := out.From(m.cfg.From); err != nil {
		return fmt.Errorf("email: from: %w", err)
	}
	if err := out.To(msg.To...); err != nil {
		return fmt.Errorf("email: to: %w", err)
	}
	out.Subject(msg.Subject)
	switch {
	case msg.TextBody != "" && msg.HTMLBody != "":
		out.SetBodyString(gomail.TypeTextPlain, msg.TextBody)
		out.AddAlternativeString(gomail.TypeTextHTML, msg.HTMLBody)
	case msg.HTMLBody != "":
		out.SetBodyString(gomail.TypeTextHTML, msg.HTMLBody)
	default:
		out.SetBodyString(gomail.TypeTextPlain, msg.TextBody)
	}
	c, err := gomail.NewClient(m.cfg.Host, m.opts...)
	if err != nil {
		return fmt.Errorf("email: client: %w", err)
	}
	if err := c.DialAndSendWithContext(ctx, out); err != nil {
		return fmt.Errorf("email: send: %w", err)
	}
	return nil
}
