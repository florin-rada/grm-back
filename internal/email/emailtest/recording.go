// Package emailtest provides a Mailer for tests.
package emailtest

import (
	"context"

	"github.com/florin-rada/grm-back/internal/email"
)

// RecordingMailer stores sent messages. When Err is set, Send returns it and
// records nothing.
type RecordingMailer struct {
	Sent []email.Message
	Err  error
}

// Send implements email.Mailer.
func (r *RecordingMailer) Send(_ context.Context, m email.Message) error {
	if r.Err != nil {
		return r.Err
	}
	r.Sent = append(r.Sent, m)
	return nil
}

var _ email.Mailer = (*RecordingMailer)(nil)
