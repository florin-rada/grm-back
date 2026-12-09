package export

import "testing"

func TestSafeCell(t *testing.T) {
	cases := map[string]string{
		"=1+1":     "'=1+1",
		"-5":       "'-5",
		"+1":       "'+1",
		"@SUM(A1)": "'@SUM(A1)",
		"\tx":      "'\tx",
		"\rx":      "'\rx",
		"abc":      "abc",
		"a=b":      "a=b",
		"":         "",
	}
	for in, want := range cases {
		if got := SafeCell(in); got != want {
			t.Errorf("SafeCell(%q) = %q, want %q", in, got, want)
		}
	}
}
