package keycloak

import (
	"unicode"

	"github.com/florin-rada/grm-back/internal/apperr"
)

// MinPasswordLen is the minimum accepted password length.
const MinPasswordLen = 10

// ValidatePassword enforces the registration password policy: at least 10
// characters with a lower case, an upper case, a digit and a symbol.
func ValidatePassword(p string) error {
	if len([]rune(p)) < MinPasswordLen {
		return apperr.Validation("password must be at least 10 characters")
	}
	var lower, upper, digit, other bool
	for _, r := range p {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		default:
			other = true
		}
	}
	switch {
	case !lower:
		return apperr.Validation("password must contain a lower case letter")
	case !upper:
		return apperr.Validation("password must contain an upper case letter")
	case !digit:
		return apperr.Validation("password must contain a digit")
	case !other:
		return apperr.Validation("password must contain a non-alphanumeric character")
	}
	return nil
}
