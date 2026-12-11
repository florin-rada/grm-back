package database

import (
	"strings"
)

// RedactError returns err's text safe for logs: a PostgreSQL server error
// message and detail can quote row values ("Key (email)=(x@y) already
// exists"), so the error is replaced by its SQLSTATE code. Wrapping context
// around it is kept.
func RedactError(err error) string {
	if err == nil {
		return ""
	}
	if pe := pgError(err); pe != nil {
		return strings.ReplaceAll(err.Error(), pe.Error(), "postgres error "+pe.Code)
	}
	return err.Error()
}
