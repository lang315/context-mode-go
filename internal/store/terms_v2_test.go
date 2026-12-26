package store

import (
	"encoding/json"
	"os"
	"testing"
)

type v2UnitCase struct {
	Fn     string
	ID     string
	Docs   json.RawMessage
	Input  json.RawMessage
	Output json.RawMessage
}

// loadV2Units returns the cases of one fn in v2-units.json.
func loadV2Units(t *testing.T, fn string) []v2UnitCase {
	t.Helper()
	b, err := os.ReadFile("../../testdata/golden/v2-units.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Upstream string
		Cases    []v2UnitCase
	}
	if err := json.Unmarshal(b, &g); err != nil || g.Upstream != "v2.2.7" {
		t.Fatalf("v2-units.json: %v (%q)", err, g.Upstream)
	}
	var out []v2UnitCase
	for _, c := range g.Cases {
		if c.Fn == fn {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		t.Fatalf("no %q cases", fn)
	}
	return out
}

func TestBuildMatch(t *testing.T) {
	for _, c := range loadV2Units(t, "match") {
		var in string
		var want struct {
			Porter, All, Trigram string
			Rejected             []string
		}
		if err := json.Unmarshal(c.Input, &in); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(c.Output, &want); err != nil {
			t.Fatal(err)
		}
		got := buildMatch(in)
		if got.Porter != want.Porter || got.All != want.All || got.Trigram != want.Trigram {
			t.Errorf("%q: got %+v want %+v", in, got, want)
		}
	}
}

// TestSearchOddWords: FTS syntax and punctuation in a query stay inert; FTS5
// accepts every match string (v2 goldens show no rejection either).
func TestSearchOddWords(t *testing.T) {
	s := openTest(t)
	for _, q := range []string{"-", `"`, "*", "(", "AND", "NEAR(x", "a:b", "'", "alpha -", "(alpha", "alpha OR", `"alpha`, "a\x00b", ""} {
		m := buildMatch(q)
		for table, ms := range map[string]string{"chunks": m.Porter, "chunks_trigram": m.Trigram} {
			if table == "chunks" && m.All != "" {
				ms2 := m.All
				var n int
				if err := s.db.QueryRow("SELECT count(*) FROM chunks WHERE chunks MATCH ?", ms2).Scan(&n); err != nil {
					t.Errorf("%q all %q: %v", q, ms2, err)
				}
			}
			if ms == "" {
				continue
			}
			var n int
			if err := s.db.QueryRow("SELECT count(*) FROM "+table+" WHERE "+table+" MATCH ?", ms).Scan(&n); err != nil {
				t.Errorf("%q %s %q: %v", q, table, ms, err)
			}
		}
	}
}

func TestSnippetV2Units(t *testing.T) {
	s := openTest(t)
	for _, c := range loadV2Units(t, "snippet") {
		var in struct{ Body, Query string }
		var want string
		if err := json.Unmarshal(c.Input, &in); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(c.Output, &want); err != nil {
			t.Fatal(err)
		}
		if got := s.Snippet(in.Body, in.Query, SnippetMaxBytes); got != want {
			t.Errorf("%s:\n got %q\nwant %q", c.ID, got, want)
		}
	}
}
