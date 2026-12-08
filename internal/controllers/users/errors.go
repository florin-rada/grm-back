package users

import "github.com/florin-rada/grm-back/internal/apperr"

var (
	ErrInvalidToken = apperr.Validation("invalid token")
)
