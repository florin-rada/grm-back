package database

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// PostgreSQL SQLSTATE codes the application reacts to.
const (
	codeUniqueViolation     = "23505"
	codeForeignKeyViolation = "23503"
	codeUndefinedTable      = "42P01"
	codeDeadlockDetected    = "40P01"
	codeSerializationFail   = "40001"
	codeLockNotAvailable    = "55P03"
)

// pgError returns the PostgreSQL server error in err's chain, or nil.
func pgError(err error) *pgconn.PgError {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe
	}
	return nil
}

// SQLState returns the SQLSTATE code of the PostgreSQL error in err's chain,
// or "" when there is none.
func SQLState(err error) string {
	if pe := pgError(err); pe != nil {
		return pe.Code
	}
	return ""
}

// IsUniqueViolation reports whether err is a unique constraint violation
// (SQLSTATE 23505).
func IsUniqueViolation(err error) bool { return SQLState(err) == codeUniqueViolation }

// IsForeignKeyViolation reports whether err is a foreign key violation
// (SQLSTATE 23503).
func IsForeignKeyViolation(err error) bool { return SQLState(err) == codeForeignKeyViolation }

// ConstraintName returns the name of the constraint or unique index that
// caused the PostgreSQL error in err's chain, or "" when it has none. It is
// the constraint name, never a row value.
func ConstraintName(err error) string {
	if pe := pgError(err); pe != nil {
		return pe.ConstraintName
	}
	return ""
}
