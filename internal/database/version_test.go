package database

import (
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestIsNoSuchTable(t *testing.T) {
	if !isNoSuchTable(fmt.Errorf("wrap: %w", &mysql.MySQLError{Number: 1146})) {
		t.Error("1146 should be recognised")
	}
	if isNoSuchTable(&mysql.MySQLError{Number: 1045}) || isNoSuchTable(nil) {
		t.Error("other errors must not match")
	}
}

func TestMigrateRejectsNegativeSteps(t *testing.T) {
	if err := Migrate(t.Context(), nil, nil, "public", Down, -1); err == nil {
		t.Error("want error for negative steps")
	}
}
