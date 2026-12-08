package jobsservice

import "github.com/florin-rada/grm-back/internal/apperr"

var (
	ErrNoStartOrEndDate = apperr.Validation("no start or end date")
)
