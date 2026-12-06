package store

import (
	"testing"
)

// hit is a TS searchWithFallback result: source, title, contentType, rank.
type hit struct {
	source, title string
	ct            ContentType
	rank          float64
}

// seedCorpus indexes the corpus used by the TS probe (store.index for the
// docs, store.indexPlainText for the log).
func seedCorpus(t *testing.T, s *Store, project string) {
	t.Helper()
	docs := [][2]string{
		{"docA", "# Connection Pool\nThe connection pool manages database connections for the app.\n## Timeout\nSet the pool timeout to 30s so idle connection slots close."},
		{"docB", "# HTTP Server\nThe server handles connection upgrades and websocket frames.\n```go\nfunc handleConnection(c net.Conn) { pool.Get() }\n```"},
		{"docC", "# Notes\nRandom notes about caching layers and pool sizing.\n## Caching\nThe caching layer sits in front of the database pool."},
		{"docD", "# Deploy\nKubernetes deployment rollout strategy.\n## Rollback\nRollback the deployment when the connection check fails."},
	}
	for _, d := range docs {
		if _, err := s.Index(tk(project), d[0], ChunkMarkdown(d[1], ChunkMaxBytes)); err != nil {
			t.Fatal(err)
		}
	}
	log := "error: connection refused\nretrying connection pool\n\nwarn: pool exhausted\n\nfatal: giving up"
	if _, err := s.Index(tk(project), "log:run", ChunkPlainText(log, 20)); err != nil {
		t.Fatal(err)
	}
}

func checkHits(t *testing.T, name string, got []SearchResult, want []hit) {
	t.Helper()
	if len(got) != len(want) {
		for _, r := range got {
			t.Logf("%s got %q %q %s %v", name, r.Source, r.Title, r.ContentType, r.Rank)
		}
		t.Fatalf("%s: %d hits, want %d", name, len(got), len(want))
	}
	for i, w := range want {
		g := hit{got[i].Source, got[i].Title, got[i].ContentType, got[i].Rank}
		if g != w {
			t.Errorf("%s[%d] = %+v, want %+v", name, i, g, w)
		}
	}
}

func TestSanitizeGolden(t *testing.T) {
	// Expected values from TS sanitizeQuery(q, "OR") / sanitizeTrigramQuery(q, "OR").
	cases := []struct{ in, porter, trigram string }{
		{"connection pool", "\"connection\" OR \"pool\"", "\"connection\" OR \"pool\""},
		{"the AND or", "\"the\"", "\"the\" OR \"AND\""},
		{"Error error ERROR", "\"Error\"", "\"Error\""},
		{"foo:bar (baz) \"quoted\" *star*", "\"foo\" OR \"bar\" OR \"baz\" OR \"quoted\" OR \"star\"", "\"foobar\" OR \"baz\" OR \"quoted\" OR \"star\""},
		{"a b", "\"a\" OR \"b\"", ""},
		{"x", "\"x\"", ""},
		{"update the tests", "\"update\" OR \"the\" OR \"tests\"", "\"update\" OR \"the\" OR \"tests\""},
		{"  near NEAR not  ", "\"\"", "\"near\""},
		{"ab abc abcd", "\"ab\" OR \"abc\" OR \"abcd\"", "\"abc\" OR \"abcd\""},
		{"café's naïve", "\"café\" OR \"s\" OR \"naïve\"", "\"cafés\" OR \"naïve\""},
	}
	for _, c := range cases {
		if got := SanitizeQuery(c.in); got != c.porter {
			t.Errorf("SanitizeQuery(%q) = %q, want %q", c.in, got, c.porter)
		}
		if got := SanitizeTrigramQuery(c.in); got != c.trigram {
			t.Errorf("SanitizeTrigramQuery(%q) = %q, want %q", c.in, got, c.trigram)
		}
	}
}

func TestRRFRerankGolden(t *testing.T) {
	t.Skip("removed in Task 7: v2 ranking replaces cmgo's rerank")
}

// A NUL byte pasted into a query must not reach SQLite (it ends the MATCH string).
func TestSanitizeStripsNUL(t *testing.T) {
	for in, want := range map[string]string{"\x00gizmo": `"gizmo"`, "giz\x00mo": `"gizmo"`, "\x00": `""`} {
		if got := SanitizeQuery(in); got != want {
			t.Errorf("SanitizeQuery(%q) = %q; want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"\x00gizmo": `"gizmo"`, "gi\x00": "", "\x00": ""} {
		if got := SanitizeTrigramQuery(in); got != want {
			t.Errorf("SanitizeTrigramQuery(%q) = %q; want %q", in, got, want)
		}
	}
}

func TestSearchWithNULInQuery(t *testing.T) {
	s := openTest(t)
	if _, err := s.Index(tk("p"), "notes", []Chunk{{Title: "Alpha", Content: "gizmo text"}}); err != nil {
		t.Fatal(err)
	}
	res, err := s.SearchWithFallback("\x00gizmo", SearchOpts{Project: "p", Limit: 3})
	if err != nil || len(res) != 1 {
		t.Fatalf("res=%v err=%v", res, err)
	}
}

func TestSearchResultChunkID(t *testing.T) {
	s := openTest(t)
	// A second source first, so chunk rowids and per-source positions differ.
	if _, err := s.Index(tk("p"), "other", []Chunk{{Content: "filler one"}, {Content: "filler two"}}); err != nil {
		t.Fatal(err)
	}
	res, err := s.Index(tk("p"), "src", []Chunk{{Title: "t1", Content: "zeta words"}, {Title: "t2", Content: "alpha words"}})
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := s.SourceChunks(res.SourceID)
	for _, q := range []string{"alpha", "lph"} {
		hits, err := s.SearchWithFallback(q, SearchOpts{Project: "p", Source: "src", SourceExact: true, Limit: 5})
		if err != nil || len(hits) != 1 {
			t.Fatalf("%q: hits %+v, %v", q, hits, err)
		}
		if hits[0].ChunkID != cs[1].ID {
			t.Errorf("%q: ChunkID %d, want %d", q, hits[0].ChunkID, cs[1].ID)
		}
	}
}
