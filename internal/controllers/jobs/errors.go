package jobs

import "github.com/florin-rada/grm-back/internal/apperr"

var (
	ErrInvalidNumJobs        = apperr.Validation("invalid num jobs")
	ErrInvalidSearchCriteria = apperr.Validation("invalid search criteria")
	ErrNoID                  = apperr.Validation("no id")
)
