package store

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMigration10(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cmgo.db")
	openAtVersion(t, path, 9,
		`INSERT INTO sources (id, project, worktree, label, chunk_count, code_chunk_count, first_chunk) VALUES (1, '/p', '/p', 'A', 2, 0, 1), (2, '/p', '/p', 'B', 1, 0, 3), (3, '/p', '/p', 'C', 1, 0, 7)`,
		`INSERT INTO chunks (rowid, title, content, source_id, content_type) VALUES (1, 'a1', 'alpha words', 1, 'prose'), (2, 'a2', 'tiếng việt nghiệp', 1, 'prose'), (3, 'b1', 'beta words', 2, 'prose'), (7, 'c1', 'gamma words', 3, 'prose')`,
		`INSERT INTO chunks_trigram (rowid, title, content, source_id, content_type) SELECT rowid, title, content, source_id, content_type FROM chunks`,
		`INSERT INTO vocabulary (word) VALUES ('alpha'), ('beta')`,
	)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v, err := s.SchemaVersion(); err != nil || v != 10 || LatestSchema() != 10 {
		t.Fatalf("user_version %d (LatestSchema %d), %v; want 10", v, LatestSchema(), err)
	}
	rows, err := s.db.Query("SELECT rowid, source_id FROM chunks ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	var got [][2]int64
	for rows.Next() {
		var r, sid int64
		rows.Scan(&r, &sid)
		got = append(got, [2]int64{r, sid})
	}
	rows.Close()
	if want := [][2]int64{{1, 1}, {2, 1}, {3, 2}, {7, 3}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("chunk rowids %v, want %v", got, want)
	}
	if n := joinCount(t, s); n != 4 {
		t.Fatalf("shared-rowid join = %d, want 4", n)
	}
	if n := tableCount(t, s, "SELECT count(*) FROM chunks_vocab"); n == 0 {
		t.Fatal("chunks_vocab is empty")
	}
	if n := tableCount(t, s, "SELECT count(*) FROM vocabulary"); n != 0 {
		t.Fatalf("vocabulary has %d rows, want 0", n)
	}
	if n := tableCount(t, s, "SELECT count(*) FROM chunks WHERE chunks MATCH 'tieng'"); n != 1 {
		t.Fatalf("tieng matches %d, want 1", n)
	}
}

// An older binary keeps running on a v10 file: its vocabulary write and read,
// its chunk and trigram inserts and its search all still work.
func TestOldBinaryAfterMigration10(t *testing.T) {
	s := openTest(t)
	for _, q := range []string{
		`INSERT OR IGNORE INTO vocabulary (word) VALUES ('legacyword')`,
		`INSERT INTO sources (project, worktree, session_id, label, chunk_count, code_chunk_count) VALUES ('/p', '/p', '', 'old', 1, 0)`,
		`INSERT INTO chunks (title, content, source_id, content_type) VALUES ('t', 'legacy marker text', last_insert_rowid(), 'prose')`,
		`INSERT INTO chunks_trigram (title, content, source_id, content_type) SELECT title, content, source_id, content_type FROM chunks`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM vocabulary WHERE length(word) BETWEEN ? AND ?", 3, 12).Scan(&n); err != nil || n != 1 {
		t.Fatalf("old fuzzy read: %d, %v", n, err)
	}
	res, err := s.SearchWithFallback("legacy marker", SearchOpts{Project: "/p", Worktree: "/p", Limit: 5})
	if err != nil || len(res) != 1 || res[0].Source != "old" {
		t.Fatalf("search: %v %v", res, err)
	}
}

// remove_diacritics 2: a query without accents matches accented text, any case.
func TestSearchDiacritics(t *testing.T) {
	s := openTest(t)
	rkIndex(t, s, tk("p"), "vi", "Tiếng Việt nghiệp vụ", "tiếng việt")
	for _, q := range []string{"tieng viet", "TIENG Viet", "tiếng việt"} {
		res, err := s.SearchWithFallback(q, SearchOpts{Project: "p", Worktree: "p", Limit: 5})
		if err != nil || len(res) != 2 {
			t.Errorf("%q: %v, %v; want both chunks", q, rkLabels(res), err)
		}
	}
	res, _ := s.SearchWithFallback("nghiep", SearchOpts{Project: "p", Worktree: "p", Limit: 5})
	rkWant(t, res, "vi#0")
}

// TestTypoV2Units: v2's typoTerms on a vocabulary made of documents.
func TestTypoV2Units(t *testing.T) {
	cases := loadV2Units(t, "typo")
	var cur string
	var s *Store
	for _, c := range cases {
		var docs []string
		var raw struct{ Docs []string }
		if err := json.Unmarshal(mustJSON(t, c), &raw); err != nil {
			t.Fatal(err)
		}
		docs = raw.Docs
		if c.ID != cur {
			cur = c.ID
			s = openTest(t)
			for i, d := range docs {
				rkIndex(t, s, tk("p"), "d"+string(rune('0'+i)), d)
			}
		}
		var words []string
		if err := json.Unmarshal(c.Input, &words); err != nil {
			t.Fatal(err)
		}
		var want []string
		json.Unmarshal(c.Output, &want) // null -> nil
		got, changed, err := s.correctTerms(words)
		if err != nil {
			t.Fatal(err)
		}
		if changed != (want != nil) || (changed && !reflect.DeepEqual(got, want)) {
			t.Errorf("%s %v: got %v (%v), want %v", c.ID, words, got, changed, want)
		}
	}
}

func mustJSON(t *testing.T, c v2UnitCase) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]json.RawMessage{"docs": c.Docs})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTypoCorrection(t *testing.T) {
	s := openTest(t)
	rkIndex(t, s, tk("p"), "x", "configuration loader", "network handler")
	o := SearchOpts{Project: "p", Worktree: "p", Limit: 5}
	// loadr is one edit from the stem loader.
	if res, _ := s.SearchWithFallback("loadr", o); len(res) != 1 || res[0].Ord != 0 {
		t.Fatalf("loadr: %v", rkLabels(res))
	}
	// configuraton is 4 edits from the stem configur: v2 does not correct it.
	if res, _ := s.SearchWithFallback("configuraton", o); len(res) != 0 {
		t.Fatalf("configuraton: %v", rkLabels(res))
	}
	if res, _ := s.SearchWithFallback("xyzzyq", o); len(res) != 0 {
		t.Fatalf("xyzzyq: %v", rkLabels(res))
	}
	// A 4-letter typo is not corrected (minimum 5).
	if res, _ := s.SearchWithFallback("lode", o); len(res) != 0 {
		t.Fatalf("lode: %v", rkLabels(res))
	}
	// Ties: the term with more documents, then the smaller term.
	s = openTest(t)
	rkIndex(t, s, tk("p"), "a", "database", "databass")
	rkIndex(t, s, tk("p"), "b", "databass")
	got, changed, err := s.correctTerms([]string{"databse"})
	if err != nil || !changed || !reflect.DeepEqual(got, []string{`"databas"*`}) {
		t.Fatalf("%v %v %v", got, changed, err)
	}
}

func TestNoVocabularyWrites(t *testing.T) {
	s := openTest(t)
	rkIndex(t, s, tk("p"), "x", "several distinct vocabulary words appear here")
	if _, err := s.ImportSource("p", "imp", "", []Chunk{{Content: "another imported words text"}}); err != nil {
		t.Fatal(err)
	}
	if n := tableCount(t, s, "SELECT count(*) FROM vocabulary"); n != 0 {
		t.Fatalf("vocabulary has %d rows, want 0", n)
	}
}
