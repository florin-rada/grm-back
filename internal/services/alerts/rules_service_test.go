package alerts

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestValidateThreshold(t *testing.T) {
	for _, tc := range []struct {
		in string
		ok bool
	}{
		{"0", true},
		{"0.123456", true},
		{"10.000000000", true},
		{"999999999999.999999", true},
		{"-1", false},
		{"0.1234567", false},
		{"1000000000000", false},
		{"1e10000", false},
		{"1e-10000", false},
	} {
		d := decimal.RequireFromString(tc.in)
		err := validateThreshold(&d)
		if (err == nil) != tc.ok {
			t.Errorf("threshold %s: err=%v, want ok=%v", tc.in, err, tc.ok)
		}
	}
	for _, exp := range []int32{1000000000, -1000000000} {
		d := decimal.New(1, exp)
		if err := validateThreshold(&d); err == nil {
			t.Errorf("threshold 1e%d accepted", exp)
		}
	}
	if err := validateThreshold(nil); err != nil {
		t.Errorf("nil threshold: %v", err)
	}
}
