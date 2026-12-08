package user

import "github.com/florin-rada/grm-back/internal/apperr"

var (
	ErrEmptyPassword           = apperr.Validation("empty password")
	ErrPasswordToShort         = apperr.Validation("password shorter than 10 characters")
	ErrPasswordMissingElements = apperr.Validation("password must containt lower case, upper case, digit and at least a symbol")
	ErrEmptyEmail              = apperr.Validation("no email supplied")
	ErrEmptyToken              = apperr.Validation("no token supplied")
	ErrInvalidCredentials      = apperr.Validation("invalid credentials")
	ErrAlreadyConfirmed        = apperr.Validation("already confirmed this request")
	ErrNoUserId                = apperr.Validation("no user id")
)
