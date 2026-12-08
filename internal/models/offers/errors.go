package offers

import "github.com/florin-rada/grm-back/internal/apperr"

var (
	ErrEmptyOfferName     = apperr.Validation("offer name cannot be empty")
	ErrNegativeMaxRunners = apperr.Validation("negative max runners")
	ErrNegativeBasePrice  = apperr.Validation("negative base price")
	ErrEmptyCurrency      = apperr.Validation("empty currency")
	ErrZerodMaxSyncRate   = apperr.Validation("zero max sync rate")
)
