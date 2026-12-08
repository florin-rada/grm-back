package runners

import "github.com/florin-rada/grm-back/internal/apperr"

var (
	ErrInvalidID = apperr.Validation("invalid id")
	ErrNoID      = apperr.Validation("no id")
)
