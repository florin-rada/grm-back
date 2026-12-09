package projects

import "testing"

func TestLikeContains(t *testing.T) {
	for in, want := range map[string]string{"a": "%a%", "a%": `%a\%%`, "a_b": `%a\_b%`, `a\`: `%a\\%`} {
		if got := likeContains(in); got != want {
			t.Errorf("likeContains(%q) = %q, want %q", in, got, want)
		}
	}
}
