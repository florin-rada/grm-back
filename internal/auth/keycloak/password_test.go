package keycloak_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/auth/keycloak"
)

func TestValidatePassword(t *testing.T) {
	cases := []struct {
		name, pw, want string
	}{
		{"too short", "short1!A", "10 characters"},
		{"no upper", "alllowercase1!", "upper case"},
		{"no lower", "ALLUPPER123!!", "lower case"},
		{"no digit", "NoDigits-Here", "digit"},
		{"no symbol", "NoSymbols1234", "non-alphanumeric"},
		{"valid", "Valid-Passw0rd", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := keycloak.ValidatePassword(tc.pw)
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.want)
		})
	}
}
