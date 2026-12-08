package runnersservice

import "github.com/florin-rada/grm-back/internal/apperr"

var (
	ErrInvalidRunnerDetails = apperr.Validation("invalid runner details")
)
