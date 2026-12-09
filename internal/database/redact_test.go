package database

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestRedactError(t *testing.T) {
	me := &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'alice@example.com' for key 'uq_users_email'"}
	got := RedactError(fmt.Errorf("create user: %w", me))
	if strings.Contains(got, "alice@example.com") || got != "create user: mysql error 1062" {
		t.Fatalf("got %q", got)
	}
	if got := RedactError(errors.New("plain")); got != "plain" {
		t.Fatalf("got %q", got)
	}
	if RedactError(nil) != "" {
		t.Fatal("nil")
	}
}
