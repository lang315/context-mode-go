package store

import (
	"fmt"
	"strings"
	"testing"
)

// rkIndex indexes one source made of the given chunk texts.
func rkIndex(t testing.TB, s *Store, k Key, label string, texts ...string) int64 {
	t.Helper()
	var cs []Chunk
	for _, x := range texts {
		cs = append(cs, Chunk{Content: x})
	}
	r, err := s.Index(k, label, cs)
	if err != nil {
		t.Fatal(err)
	}
	return r.SourceID
}

func rkLabels(res []SearchResult) []string {
	var out []string
	for _, r := range res {
		out = append(out, fmt.Sprintf("%s#%d", r.Source, r.Ord))
	}
	return out
}

func rkWant(t *testing.T, res []SearchResult, want ...string) {
	t.Helper()
	if got := rkLabels(res); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestRankTierOrder(t *testing.T) {
	s := openTest(t)
	rkIndex(t, s, Key{"p", "/wt", "s1"}, "a-session", "alpha beta")
	rkIndex(t, s, Key{"p", "/wt", "s2"}, "b-worktree", "alpha beta")
	rkIndex(t, s, Key{"p", "/other", "s3"}, "c-other", "alpha beta")
	res, err := s.SearchWithFallback("alpha beta", SearchOpts{Project: "p", Worktree: "/wt", Session: "s1", Scope: "project", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	// the newest source (c-other) would lead without tiers
	rkWant(t, res, "a-session#0", "b-worktree#0", "c-other#0")

	// No session known: a source with session_id '' gets no session tier.
	s = openTest(t)
	rkIndex(t, s, Key{"p", "/wt", ""}, "z-nosession", "alpha beta")
	rkIndex(t, s, Key{"p", "/wt", "s2"}, "a-other", "alpha beta")
	res, _ = s.SearchWithFallback("alpha beta", SearchOpts{Project: "p", Worktree: "/wt", Scope: "project", Limit: 10})
	rkWant(t, res, "a-other#0", "z-nosession#0") // equal tier: newer source_id first

	// No worktree known: worktree '' rows get no worktree tier.
	s = openTest(t)
	rkIndex(t, s, Key{"p", "", "s1"}, "a-nowt", "alpha beta")
	rkIndex(t, s, Key{"p", "/x", "s1"}, "b-x", "alpha beta")
	res, _ = s.SearchWithFallback("alpha beta", SearchOpts{Project: "p", Scope: "project", Session: "s1", Limit: 10})
	rkWant(t, res, "b-x#0", "a-nowt#0")
}

func TestRankFullFirst(t *testing.T) {
	s := openTest(t)
	rkIndex(t, s, tk("p"), "x", "alpha alpha alpha alpha alpha alpha alpha", "alpha and beta once", "beta beta beta beta beta")
	res, err := s.SearchWithFallback("alpha beta", SearchOpts{Project: "p", Worktree: "p", Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].Ord != 1 || !res[0].Full || res[1].Full || res[2].Full {
		t.Fatalf("%v full=%v", rkLabels(res), []bool{res[0].Full, res[1].Full, res[2].Full})
	}
}

func TestRankPrefix(t *testing.T) {
	s := openTest(t)
	rkIndex(t, s, tk("p"), "x", "the configuration file")
	res, _ := s.SearchWithFallback("config", SearchOpts{Project: "p", Worktree: "p"})
	rkWant(t, res, "x#0")
}

func TestRankTrigramOnly(t *testing.T) {
	s := openTest(t)
	rkIndex(t, s, tk("p"), "x", "function loadList(items) {}", "oadLi is not a word here but oadLi appears")
	res, _ := s.SearchWithFallback("oadLi", SearchOpts{Project: "p", Worktree: "p", Limit: 5})
	if len(res) == 0 || res[0].Source != "x" {
		t.Fatalf("%v", rkLabels(res))
	}
	for _, r := range res {
		if r.Ord == 0 && r.Full {
			t.Fatal("a trigram-only hit is not full")
		}
	}
	if len(res) == 2 && !res[0].Full && res[0].Ord != 1 {
		// porter hit (chunk 1 holds the token oadLi) ranks before the trigram-only chunk 0
		t.Fatalf("%v", rkLabels(res))
	}
}

func TestRankProjectRecency(t *testing.T) {
	s := openTest(t)
	// ids 1..3; recency a > c > b; v2's inner RRF puts c first (rank_a: c,b,a; rank_b: a,c,b).
	for i, ts := range []string{"2026-12-05 10:00:00", "2026-12-01 10:00:00", "2026-12-03 10:00:00"} {
		id := rkIndex(t, s, Key{"p", "/x", "s"}, string(rune('a'+i))+"-src", "recent topic notes")
		if _, err := s.db.Exec("UPDATE sources SET indexed_at = ? WHERE id = ?", ts, id); err != nil {
			t.Fatal(err)
		}
	}
	res, _ := s.SearchWithFallback("recent topic", SearchOpts{Project: "p", Worktree: "/w", Scope: "project", Limit: 5})
	rkWant(t, res, "c-src#0", "a-src#0", "b-src#0")
}

func TestRankTieBreak(t *testing.T) {
	s := openTest(t)
	rkIndex(t, s, tk("p"), "one", "same words here", "same words here")
	rkIndex(t, s, tk("p"), "two", "same words here")
	res, _ := s.SearchWithFallback("same words", SearchOpts{Project: "p", Worktree: "p", Limit: 5})
	rkWant(t, res, "two#0", "one#0", "one#1")
}

// TestRankPageBodiesOnly: the page holds Content and Title for exactly Limit
// rows over many matches (the lists select ids; no hook counts body reads, so
// BenchmarkSearchCommonPrefix covers the cost).
func TestRankPageBodiesOnly(t *testing.T) {
	s := openTest(t)
	var texts []string
	for i := range 50 {
		texts = append(texts, fmt.Sprintf("common word number %d", i))
	}
	var cs []Chunk
	for _, x := range texts {
		cs = append(cs, Chunk{Title: "T " + x, Content: x})
	}
	if _, err := s.Index(tk("p"), "many", cs); err != nil {
		t.Fatal(err)
	}
	res, err := s.SearchWithFallback("common", SearchOpts{Project: "p", Worktree: "p", Limit: 2})
	if err != nil || len(res) != 2 {
		t.Fatalf("%v %v", res, err)
	}
	for _, r := range res {
		if r.Content == "" || r.Title == "" {
			t.Fatalf("empty body: %+v", r)
		}
	}
	res, _ = s.SearchWithFallback("common", SearchOpts{Project: "p", Worktree: "p", Limit: 2, Offset: 49})
	if len(res) != 1 {
		t.Fatalf("offset 49 of 50: %d rows", len(res))
	}
}

func TestRankFullAndSourceBytes(t *testing.T) {
	s := openTest(t)
	rkIndex(t, s, tk("p"), "plain", "alpha beta é", "gamma")
	if _, err := s.IndexText(tk("p"), "withtext", []Chunk{{Content: "alpha beta"}}, strings.Repeat("t", 999)); err != nil {
		t.Fatal(err)
	}
	res, _ := s.SearchWithFallback("alpha beta", SearchOpts{Project: "p", Worktree: "p", Limit: 5})
	if len(res) != 2 {
		t.Fatalf("%v", rkLabels(res))
	}
	for _, r := range res {
		want := map[string]int64{"plain": int64(len("alpha beta é") + len("gamma")), "withtext": int64(len("alpha beta"))}[r.Source]
		if !r.Full || r.SourceBytes != want {
			t.Fatalf("%s: full=%v bytes=%d want %d", r.Source, r.Full, r.SourceBytes, want)
		}
	}
}

func TestRankRawSkipped(t *testing.T) {
	s := openTest(t)
	rkIndex(t, s, tk("p"), "page", "markup text")
	rkIndex(t, s, tk("p"), "page (raw)", "markup <b>raw</b>")
	res, _ := s.SearchWithFallback("markup", SearchOpts{Project: "p", Worktree: "p", Limit: 5})
	rkWant(t, res, "page#0")
	res, _ = s.SearchWithFallback("markup", SearchOpts{Project: "p", Worktree: "p", Limit: 5, Source: "page (raw)", SourceExact: true})
	rkWant(t, res, "page (raw)#0")
}

// BenchmarkSearchCommonPrefix: 20k chunks of generated text; short is a
// 2-letter prefix of a word in most chunks, phrase two common words, so the
// trigram list and its whole-query phrase run too.
func BenchmarkSearchCommonPrefix(b *testing.B) {
	s, err := Open(b.TempDir() + "/cmgo.db")
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	words := []string{"configuration", "handler", "network", "buffer", "request", "response", "session", "worker", "channel", "service"}
	for src := range 200 {
		var cs []Chunk
		for c := range 100 {
			cs = append(cs, Chunk{Content: fmt.Sprintf("%s %s %s number %d of %d with unique%d%d", words[(src+c)%10], words[(src*3+c)%10], words[(c*7)%10], c, src, src, c)})
		}
		if _, err := s.Index(tk("p"), fmt.Sprintf("src%d", src), cs); err != nil {
			b.Fatal(err)
		}
	}
	// phrase-1k: chunks of about 1 KiB (the ctx_execute size), so content spans
	// pages and the lists read source_id after it.
	big, err := Open(b.TempDir() + "/cmgo.db")
	if err != nil {
		b.Fatal(err)
	}
	defer big.Close()
	for src := range 200 {
		var text strings.Builder
		for c := 0; text.Len() < 100*1024; c++ {
			fmt.Fprintf(&text, "%s %s %s number %d of %d with unique%d%d and some more padding words to fill the line out a bit ", words[(src+c)%10], words[(src*3+c)%10], words[(c*7)%10], c, src, src, c)
			if c%8 == 7 {
				text.WriteString("\n")
			}
		}
		if _, err := big.Index(tk("p"), fmt.Sprintf("src%d", src), ChunkSpans(text.String(), 1024)); err != nil {
			b.Fatal(err)
		}
	}
	// phrase-1k: chunks of about 1 KiB (the ctx_execute size), so content spans
	// pages and the lists read source_id after it.
	big, err2 := Open(b.TempDir() + "/cmgo.db")
	if err2 != nil {
		b.Fatal(err2)
	}
	defer big.Close()
	for src := range 200 {
		var text strings.Builder
		for c := 0; text.Len() < 100*1024; c++ {
			fmt.Fprintf(&text, "%s %s %s number %d of %d with unique%d%d and some more padding words to fill the line out a bit ", words[(src+c)%10], words[(src*3+c)%10], words[(c*7)%10], c, src, src, c)
			if c%8 == 7 {
				text.WriteString("\n")
			}
		}
		if _, err := big.Index(tk("p"), fmt.Sprintf("src%d", src), ChunkSpans(text.String(), 1024)); err != nil {
			b.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, q string
		st      *Store
	}{{"short", "co", s}, {"phrase", "network request", s}, {"phrase-1k", "network request", big}} {
		b.Run(c.name, func(b *testing.B) {
			for range b.N {
				if _, err := c.st.SearchWithFallback(c.q, SearchOpts{Project: "p", Worktree: "p", Scope: "worktree", Limit: 6}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// An empty scope scores by BM25, as v2 does for everything but "project": the
// strong chunk 1 comes before chunk 0, which inner RRF (a tie, then rowid) would not do.
func TestRankEmptyScopeUsesBM25(t *testing.T) {
	s := openTest(t)
	rkIndex(t, s, tk("p"), "x", "widget "+strings.Repeat("filler ", 40), "widget widget widget")
	res, err := s.SearchWithFallback("widget", SearchOpts{Project: "p", Worktree: "p", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	rkWant(t, res, "x#1", "x#0")
	res, _ = s.SearchWithFallback("widget", SearchOpts{Project: "p", Worktree: "p", Scope: "project", Limit: 5})
	rkWant(t, res, "x#0", "x#1")
}

// RankChunks reads prefix terms: the intent "config" scores a chunk that only has "configuration".
func TestRankChunksPrefix(t *testing.T) {
	s := openTest(t)
	r, err := s.Index(tk("p"), "x", []Chunk{{Content: "the configuration file"}, {Content: "nothing here"}})
	if err != nil {
		t.Fatal(err)
	}
	scores, err := s.RankChunks(r.SourceID, "config")
	if err != nil || len(scores) != 1 {
		t.Fatalf("scores %v, %v; want one chunk", scores, err)
	}
	for _, v := range scores {
		if v <= 0 {
			t.Errorf("score %v, want > 0", v)
		}
	}
}
