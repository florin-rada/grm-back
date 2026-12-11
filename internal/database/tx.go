package database

import (
	"context"

	"gorm.io/gorm"
)

// WithTx runs fn in a transaction. It commits when fn returns nil and rolls
// back when fn returns an error or panics.
func WithTx(ctx context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error {
	return db.WithContext(ctx).Transaction(fn)
}

// txRetries is how many times WithTxRetry runs fn at most.
const txRetries = 3

// IsRetryable reports whether err is a PostgreSQL error after which the whole
// transaction can safely be re-run: deadlock_detected (40P01),
// serialization_failure (40001) or lock_not_available (55P03).
func IsRetryable(err error) bool {
	switch SQLState(err) {
	case codeDeadlockDetected, codeSerializationFail, codeLockNotAvailable:
		return true
	}
	return false
}

// WithTxRetry is WithTx that re-runs fn (in a new transaction) after a
// deadlock, serialization failure or lock timeout, up to txRetries times. fn must have no side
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
