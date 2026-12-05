package store

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestVocabWords(t *testing.T) {
	got := vocabWords("The update_fn and my-var: Ünïcode ab, abc ABC fix 日本語")
	want := []string{"update_fn", "my-var", "ünïcode", "abc", "日本語"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("vocabWords = %q, want %q", got, want)
	}
}

func TestIndexReplaceAndScope(t *testing.T) {
	s := openTest(t)
	chunks := []Chunk{
		{Title: "Intro", Content: "connection pooling basics"},
		{Title: "Code", Content: "```go\nfunc Dial() {}\n```", HasCode: true},
	}
	res, err := s.Index(tk("p1"), "docs", chunks)
	if err != nil {
		t.Fatal(err)
	}
	want := IndexResult{SourceID: res.SourceID, Label: "docs", TotalChunks: 2, CodeChunks: 1,
		Sections: []Section{{"Intro", 25}, {"Code", 24}}}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("Index = %+v, want %+v", res, want)
	}
	if _, err := s.Index(tk("p2"), "docs", chunks[:1]); err != nil {
		t.Fatal(err)
	}

	// Re-index same (project, label): old chunks are gone, new id.
	res2, err := s.Index(tk("p1"), "docs", []Chunk{{Title: "New", Content: "replacement text"}})
	if err != nil {
		t.Fatal(err)
	}
	if res2.SourceID == res.SourceID {
		t.Fatal("re-index kept old source id")
	}
	var n, tri int
	s.db.QueryRow("SELECT count(*) FROM chunks WHERE source_id = ?", res.SourceID).Scan(&n)
	s.db.QueryRow("SELECT count(*) FROM chunks_trigram WHERE source_id = ?", res.SourceID).Scan(&tri)
	if n != 0 || tri != 0 {
		t.Fatalf("stale chunks left: %d %d", n, tri)
	}

	src, err := s.SourceByLabel("p1", "docs")
	if err != nil || src == nil {
		t.Fatalf("SourceByLabel: %v %v", src, err)
	}
	if src.ID != res2.SourceID || src.ChunkCount != 1 || src.CodeChunkCount != 0 || time.Since(src.IndexedAt) > time.Minute {
		t.Fatalf("source = %+v", src)
	}
	if src, err := s.SourceByLabel("p1", "missing"); src != nil || err != nil {
		t.Fatalf("missing source = %v %v", src, err)
	}
	if c, _ := s.ChunkCount("p1"); c != 1 {
		t.Fatalf("ChunkCount(p1) = %d", c)
	}
	if c, _ := s.ChunkCount("p2"); c != 1 {
		t.Fatalf("ChunkCount(p2) = %d", c)
	}

	// Empty chunk list still records the source (0/0).
	if r, err := s.Index(tk("p1"), "empty", nil); err != nil || r.TotalChunks != 0 {
		t.Fatalf("empty index: %+v %v", r, err)
	}
	if src, _ := s.SourceByLabel("p1", "empty"); src == nil || src.ChunkCount != 0 {
		t.Fatalf("empty source = %+v", src)
	}
}

func TestIndexVocabularyAndFuzzyCacheReset(t *testing.T) {
	s := openTest(t)
	s.fuzzyKeys, s.fuzzyVals = []string{"x"}, map[string]string{"x": ""}
	if _, err := s.Index(tk("p"), "a", []Chunk{{Title: "t", Content: "Kubernetes the deployment"}}); err != nil {
		t.Fatal(err)
	}
	var words []string
	rows, _ := s.db.Query("SELECT word FROM vocabulary ORDER BY word")
	for rows.Next() {
		var w string
		rows.Scan(&w)
		words = append(words, w)
	}
	rows.Close()
	if !reflect.DeepEqual(words, []string{"deployment", "kubernetes"}) {
		t.Fatalf("vocabulary = %q", words)
	}
	if len(s.fuzzyVals) != 0 {
		t.Fatal("fuzzy cache not cleared after new words")
	}
	// No new words: cache kept.
	s.fuzzyKeys, s.fuzzyVals = []string{"x"}, map[string]string{"x": ""}
	s.Index(tk("p"), "b", []Chunk{{Title: "t", Content: "deployment"}})
	if len(s.fuzzyVals) != 1 {
		t.Fatal("fuzzy cache cleared without new words")
	}
}

// Two Stores (two processes in production) writing the same file at once.
func TestConcurrentStoresSameFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cmgo.db")
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	var wg sync.WaitGroup
	errs := make(chan error, 202)
	for w, st := range []*Store{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				label := fmt.Sprintf("w%d-%d", w, i)
				if _, err := st.Index(tk("p"), label, ChunkMarkdown("# "+label+"\nbody text "+label, ChunkMaxBytes)); err != nil {
					errs <- err
				}
				if _, err := st.Index(tk("p"), "shared", []Chunk{{Title: "s", Content: fmt.Sprintf("shared %d %d", w, i)}}); err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if c, err := a.ChunkCount("p"); err != nil || c != 101 {
		t.Fatalf("ChunkCount = %d, %v", c, err)
	}
	var n int
	b.db.QueryRow("SELECT count(*) FROM sources WHERE label = 'shared'").Scan(&n)
	if n != 1 {
		t.Fatalf("shared sources = %d", n)
	}
	b.db.QueryRow("SELECT count(*) FROM chunks").Scan(&n)
	if n != 101 {
		t.Fatalf("chunks rows = %d", n)
	}
}

func TestSourceChunks(t *testing.T) {
	s := openTest(t)
	res, err := s.Index(tk("p"), "src", []Chunk{{Title: "a", Content: "one"}, {Title: "b", Content: "two"}, {Title: "c", Content: "three"}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.SourceChunks(res.SourceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Content != "one" || got[1].Title != "b" || got[2].Content != "three" {
		t.Fatalf("SourceChunks = %+v", got)
	}
	if !(got[0].ID < got[1].ID && got[1].ID < got[2].ID) {
		t.Fatalf("ids not in rowid order: %+v", got)
	}
}

func TestRankChunks(t *testing.T) {
	s := openTest(t)
	res, err := s.Index(tk("p"), "src", []Chunk{{Content: "alpha beta"}, {Content: "gamma"}, {Content: "alpha alpha alpha"}})
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := s.SourceChunks(res.SourceID)
	scores, err := s.RankChunks(res.SourceID, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if len(scores) != 2 || scores[cs[0].ID] <= 0 || scores[cs[2].ID] <= 0 {
		t.Fatalf("scores = %v", scores)
	}
	if _, ok := scores[cs[1].ID]; ok {
		t.Fatal("gamma scored")
	}
	if scores, err := s.RankChunks(res.SourceID, ""); err != nil || len(scores) != 0 {
		t.Fatalf("empty query: %v, %v", scores, err)
	}
}

func TestRankChunksAnyWord(t *testing.T) {
	s := openTest(t)
	res, _ := s.Index(tk("p"), "src", []Chunk{{Content: "needle here"}, {Content: "other text"}})
	cs, _ := s.SourceChunks(res.SourceID)
	scores, err := s.RankChunks(res.SourceID, "needle missingword")
	if err != nil || scores[cs[0].ID] <= 0 {
		t.Fatalf("scores = %v, %v", scores, err)
	}
}

func TestIndexSerial(t *testing.T) {
	s := openTest(t)
	if r, err := s.IndexSerial(tk("p"), "ctx_batch:", []Chunk{{Content: "x"}}); err != nil || r.Label != "ctx_batch:1" {
		t.Fatalf("empty: %+v, %v", r, err)
	}
	for _, l := range []struct{ p, label string }{{"p", "ctx_batch:7"}, {"q", "ctx_batch:9"}, {"p", "ctx_batch:x"}} {
		if _, err := s.Index(tk(l.p), l.label, []Chunk{{Content: "x"}}); err != nil {
			t.Fatal(err)
		}
	}
	if r, err := s.IndexSerial(tk("p"), "ctx_batch:", []Chunk{{Content: "x"}}); err != nil || r.Label != "ctx_batch:8" {
		t.Fatalf("got %+v, %v", r, err)
	}
}

// Concurrent batches, from two handles on one file as two serve processes
// would be, each get their own serial and keep their own chunks.
func TestIndexSerialConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cmgo.db")
	var stores [2]*Store
	for i := range stores {
		st, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		stores[i] = st
	}
	results := make([]IndexResult, 8)
	errs := make([]error, 8)
	var wg sync.WaitGroup
	for g := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[g], errs[g] = stores[g%2].IndexSerial(tk("p"), "ctx_batch:", []Chunk{{Content: fmt.Sprintf("goroutine %d", g)}})
		}()
	}
	wg.Wait()
	seen := map[string]bool{}
	for g, r := range results {
		if errs[g] != nil {
			t.Fatalf("goroutine %d: %v", g, errs[g])
		}
		if seen[r.Label] {
			t.Errorf("label %s given twice", r.Label)
		}
		seen[r.Label] = true
		cs, err := stores[0].SourceChunks(r.SourceID)
		if err != nil || len(cs) != 1 || cs[0].Content != fmt.Sprintf("goroutine %d", g) {
			t.Errorf("goroutine %d (%s): chunks %+v, %v", g, r.Label, cs, err)
		}
	}
}

func TestIndexPerWorktree(t *testing.T) {
	s := openTest(t)
	a, b := Key{Project: "/p", Worktree: "/p/a"}, Key{Project: "/p", Worktree: "/p/b"}
	ra, err := s.Index(a, "ctx_execute:ls", []Chunk{{Content: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	rb, err := s.Index(b, "ctx_execute:ls", []Chunk{{Content: "two"}})
	if err != nil || rb.SourceID == ra.SourceID {
		t.Fatalf("second worktree: %+v, %v", rb, err)
	}
	if _, err := s.Index(a, "ctx_execute:ls", []Chunk{{Content: "three"}}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM sources WHERE label = 'ctx_execute:ls'").Scan(&n); err != nil || n != 2 {
		t.Fatalf("rows %d, %v", n, err)
	}
	var wt string
	if err := s.db.QueryRow("SELECT worktree FROM sources WHERE id = ?", rb.SourceID).Scan(&wt); err != nil || wt != "/p/b" {
		t.Fatalf("/p/b row: %q, %v", wt, err)
	}
	if cs, _ := s.SourceChunks(rb.SourceID); len(cs) != 1 || cs[0].Content != "two" {
		t.Fatalf("/p/b chunks %+v", cs)
	}
}

func TestIndexWritesKey(t *testing.T) {
	s := openTest(t)
	r, err := s.Index(Key{Project: "/p", Worktree: "/p/w", Session: "s1"}, "x", []Chunk{{Content: "x"}})
	if err != nil {
		t.Fatal(err)
	}
	var wt, sid string
	if err := s.db.QueryRow("SELECT worktree, session_id FROM sources WHERE id = ?", r.SourceID).Scan(&wt, &sid); err != nil || wt != "/p/w" || sid != "s1" {
		t.Fatalf("%q %q %v", wt, sid, err)
	}
}

func TestIndexTextStoresText(t *testing.T) {
	s := openTest(t)
	k := tk("/p")
	r, err := s.IndexText(k, "a.md", []Chunk{{Title: "t", Content: "# t\nbody"}}, "# t\nbody\n")
	if err != nil {
		t.Fatal(err)
	}
	if body, err := s.SourceText(r.SourceID); err != nil || body != "# t\nbody\n" {
		t.Fatalf("text %q, %v", body, err)
	}
	r2, err := s.IndexText(k, "a.md", []Chunk{{Title: "n", Content: "new"}}, "new\n")
	if err != nil {
		t.Fatal(err)
	}
	if body, err := s.SourceText(r2.SourceID); err != nil || body != "new\n" {
		t.Fatalf("replaced text %q, %v", body, err)
	}
	if n := count(t, s, "SELECT count(*) FROM sources WHERE label = 'a.md'"); n != 1 {
		t.Fatalf("%d a.md sources", n)
	}
	if n := count(t, s, "SELECT count(*) FROM source_text WHERE source_id = ?", r.SourceID); n != 0 {
		t.Fatal("old text kept")
	}
	if n := count(t, s, "SELECT count(*) FROM chunks WHERE source_id = ?", r.SourceID); n != 0 {
		t.Fatal("old chunks kept")
	}
	// An empty text with no chunks still stores the source row (v2 golden c-empty).
	r3, err := s.IndexText(k, "e", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "SELECT count(*) FROM sources WHERE id = ? AND chunk_count = 0", r3.SourceID); n != 1 {
		t.Fatal("no source row for empty text")
	}
	if n := count(t, s, "SELECT count(*) FROM source_text WHERE source_id = ?", r3.SourceID); n != 0 {
		t.Fatal("empty text wrote a source_text row")
	}
}
