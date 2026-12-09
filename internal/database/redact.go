package database

import (
	"errors"
	"fmt"
	"strings"

	"github.com/go-sql-driver/mysql"
)

// RedactError returns err's text safe for logs: a MySQL server error message
// can quote row values (a duplicate email, a token), so it is replaced by
// its error number. Wrapping context around it is kept.
func RedactError(err error) string {
	if err == nil {
		return ""
	}
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return strings.ReplaceAll(err.Error(), me.Error(), fmt.Sprintf("mysql error %d", me.Number))
	}
	return err.Error()
}
