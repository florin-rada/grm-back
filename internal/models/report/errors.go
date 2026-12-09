package report

import "github.com/florin-rada/grm-back/internal/apperr"

var (
	ErrInvalidRange  = apperr.Validation("from must be before to")
	ErrRangeTooLong  = apperr.Validation("range cannot exceed 366 days")
	ErrInvalidBucket = apperr.Validation("bucket must be hour, day, week or month")
)
