package database

import (
	"context"
	"errors"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// WithTx runs fn in a transaction. It commits when fn returns nil and rolls
// back when fn returns an error or panics.
func WithTx(ctx context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error {
	return db.WithContext(ctx).Transaction(fn)
}

// txRetries is how many times WithTxRetry runs fn at most.
const txRetries = 3

// MySQL errors after which the whole transaction can safely be re-run.
const (
	errLockDeadlock = 1213 // ER_LOCK_DEADLOCK
	errLockWait     = 1205 // ER_LOCK_WAIT_TIMEOUT
)

// IsRetryable reports whether err is a deadlock or lock-wait timeout.
func IsRetryable(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && (me.Number == errLockDeadlock || me.Number == errLockWait)
}

// WithTxRetry is WithTx that re-runs fn (in a new transaction) after a
// deadlock or lock-wait timeout, up to txRetries times. fn must have no side
// effects outside the transaction.
func WithTxRetry(ctx context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error {
	var err error
	for i := 0; i < txRetries; i++ {
		if err = WithTx(ctx, db, fn); !IsRetryable(err) {
			return err
		}
		if ctx.Err() != nil {
			return err
		}
	}
	return err
}
