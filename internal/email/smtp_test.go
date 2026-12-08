package email

import (
	"bufio"
	"context"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/florin-rada/grm-back/internal/config"
)

// fakeSMTP is a minimal line-based SMTP server that records the DATA payload.
func fakeSMTP(t *testing.T) (port int, data <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	ch := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(10 * time.Second))
		r := bufio.NewReader(c)
		w := func(s string) { c.Write([]byte(s + "\r\n")) }
		w("220 fake ESMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
				w("250 fake")
			case strings.HasPrefix(cmd, "MAIL"), strings.HasPrefix(cmd, "RCPT"), strings.HasPrefix(cmd, "RSET"), strings.HasPrefix(cmd, "NOOP"):
				w("250 OK")
			case strings.HasPrefix(cmd, "DATA"):
				w("354 go ahead")
				var b strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					b.WriteString(l)
					if strings.HasSuffix(b.String(), "\r\n.\r\n") {
						break
					}
				}
				ch <- b.String()
				w("250 queued")
			case strings.HasPrefix(cmd, "QUIT"):
				w("221 bye")
				return
			default:
				w("500 unknown")
			}
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, ch
}

func TestSMTPMailer_SendsToFakeServer(t *testing.T) {
	port, data := fakeSMTP(t)
	m, err := NewSMTPMailer(config.SMTP{Host: "127.0.0.1", Port: port, From: "GRM <grm@example.com>", TLS: "none", Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := RenderDigest("https://grm.example.com", items())
	if err != nil {
		t.Fatal(err)
	}
	msg.To = []string{"alice@example.com"}
	if err := m.Send(context.Background(), msg); err != nil {
		t.Fatalf("Send: %v", err)
	}
	select {
	case got := <-data:
		if !strings.Contains(got, "Subject: GRM alerts: 2 new issue(s)") {
			t.Errorf("DATA lacks subject:\n%s", got)
		}
		if !strings.Contains(got, "alice@example.com") {
			t.Errorf("DATA lacks recipient:\n%s", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server received no DATA")
	}
}

// starttls is mandatory: a server that doesn't offer STARTTLS gets no
// message (and no credentials), never a plaintext fallback.
func TestSMTPMailer_StartTLSRequired(t *testing.T) {
	port, data := fakeSMTP(t) // advertises no STARTTLS
	m, err := NewSMTPMailer(config.SMTP{Host: "127.0.0.1", Port: port, From: "grm@example.com", TLS: "starttls",
		Username: "u", Password: "pw", Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := RenderDigest("https://grm.example.com", items())
	if err != nil {
		t.Fatal(err)
	}
	msg.To = []string{"alice@example.com"}
	if err := m.Send(context.Background(), msg); err == nil {
		t.Fatal("Send succeeded without STARTTLS")
	}
	select {
	case got := <-data:
		t.Fatalf("server received DATA without TLS:\n%s", got)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestSMTPMailer_NoRecipients(t *testing.T) {
	m, err := NewSMTPMailer(config.SMTP{Host: "127.0.0.1", Port: 1, From: "grm@example.com", TLS: "none", Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(context.Background(), Message{Subject: "x"}); err == nil {
		t.Error("expected an error for a message without recipients")
	}
}

func TestSMTPMailer_PasswordNotPrinted(t *testing.T) {
	m, err := NewSMTPMailer(config.SMTP{Host: "h", Port: 587, From: "grm@example.com", TLS: "starttls", Username: "u", Password: "pw-leak-check", Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	out := m.String() + strconv.Quote(slog.AnyValue(m).String())
	if strings.Contains(out, "pw-leak-check") {
		t.Errorf("password leaked: %s", out)
	}
}

func TestFromConfig_EmptyHostIsLogMailer(t *testing.T) {
	m, err := FromConfig(config.SMTP{}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*LogMailer); !ok {
		t.Errorf("FromConfig(empty host) = %T, want *LogMailer", m)
	}
	m, err = FromConfig(config.SMTP{Host: "h", Port: 25, From: "grm@example.com", TLS: "none", Timeout: time.Second}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*SMTPMailer); !ok {
		t.Errorf("FromConfig(host) = %T, want *SMTPMailer", m)
	}
}

func TestNewSMTPMailer_InvalidConfig(t *testing.T) {
	if _, err := NewSMTPMailer(config.SMTP{Host: "h", Port: 25, From: "bad", TLS: "none", Timeout: time.Second}); err == nil {
		t.Error("expected error for an invalid From")
	}
	if _, err := NewSMTPMailer(config.SMTP{Host: "h", Port: 25, From: "grm@example.com", TLS: "weird", Timeout: time.Second}); err == nil {
		t.Error("expected error for an unknown TLS mode")
	}
}
