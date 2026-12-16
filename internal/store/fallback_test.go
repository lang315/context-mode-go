package store

import (
	"testing"
	"unicode/utf16"
)

func TestLevenshtein(t *testing.T) {
	u := func(s string) []uint16 { return utf16.Encode([]rune(s)) }
	for _, c := range []struct {
		a, b string
		want int
	}{{"", "abc", 3}, {"kitten", "sitting", 3}, {"conection", "connection", 1}, {"😀", "a", 2}} {
		if got := levenshtein(u(c.a), u(c.b)); got != c.want {
			t.Errorf("levenshtein(%q,%q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
