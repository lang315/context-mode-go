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

func TestSearchWithFallbackGolden(t *testing.T) {
	t.Skip("removed in Task 7: pins the TS order, which v2 ranking replaces")
	s := openTest(t)
	seedCorpus(t, s, "p")
	search := func(q string) []SearchResult {
		t.Helper()
		res, err := s.SearchWithFallback(q, SearchOpts{Project: "p"})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	// Expected values from TS store.searchWithFallback(q, 3).
	checkHits(t, "connection pool", search("connection pool"), []hit{
		{"docA", "Connection Pool", Prose, -0.03278688524590164},
		{"log:run", "error: connection refused", Prose, -0.031746031746031744},
		{"docA", "Connection Pool > Timeout", Prose, -0.03225806451612903},
	})
	// Typos: first RRF pass finds nothing for "conection pol"; fuzzy retry does.
	checkHits(t, "conection pol", search("conection pol"), []hit{
		{"docA", "Connection Pool", Prose, -0.03278688524590164},
		{"log:run", "error: connection refused", Prose, -0.031746031746031744},
		{"docA", "Connection Pool > Timeout", Prose, -0.03225806451612903},
	})
	checkHits(t, "kubernets", search("kubernets"), []hit{
		{"docD", "Deploy", Prose, -0.01639344262295082},
	})
	if got := search("zzzz qqqq"); len(got) != 0 {
		t.Fatalf("zzzz qqqq: %d hits", len(got))
	}
	// Other projects are invisible.
	if res, _ := s.SearchWithFallback("connection", SearchOpts{Project: "nope"}); len(res) != 0 {
		t.Fatalf("project leak: %d", len(res))
	}
}
