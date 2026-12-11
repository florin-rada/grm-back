package database

import (
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestIsNoSuchTable(t *testing.T) {
	if !isNoSuchTable(fmt.Errorf("wrap: %w", &pgconn.PgError{Code: "42P01"})) {
		t.Error("42P01 should be recognised")
	}
	if isNoSuchTable(&pgconn.PgError{Code: "28P01"}) || isNoSuchTable(nil) {
		t.Error("other errors must not match")
	}
}

func TestMigrateRejectsNegativeSteps(t *testing.T) {
	if err := Migrate(t.Context(), nil, nil, "public", Down, -1); err == nil {
		t.Error("want error for negative steps")
	}
}
