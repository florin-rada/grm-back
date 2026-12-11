package database

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestRedactError(t *testing.T) {
	pe := &pgconn.PgError{
		Severity: "ERROR", Code: "23505",
		Message: `duplicate key value violates unique constraint "uq_users_email"`,
		Detail:  "Key (email)=(alice@example.com) already exists.",
	}
	got := RedactError(fmt.Errorf("create user: %w", pe))
	if strings.Contains(got, "alice@example.com") || got != "create user: postgres error 23505" {
		t.Fatalf("got %q", got)
	}
	if got := RedactError(errors.New("plain")); got != "plain" {
		t.Fatalf("got %q", got)
	}
	if RedactError(nil) != "" {
		t.Fatal("nil")
	}
}
