package authservice

import "github.com/florin-rada/grm-back/internal/apperr"

var (
	ErrNoStateOrPKCE = apperr.Validation("no state or pkce supplied")
)
