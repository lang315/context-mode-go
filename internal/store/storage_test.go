package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// joinCount is the number of chunks with the same rowid and source_id in both
// FTS tables (PR 6a spec §2.1, invariant 2).
func joinCount(t *testing.T, s *Store) int {
	t.Helper()
	return tableCount(t, s, "SELECT count(*) FROM chunks c JOIN chunks_trigram t ON t.rowid = c.rowid AND t.source_id = c.source_id")
}

func firstChunk(t *testing.T, s *Store, label string) sql.NullInt64 {
	t.Helper()
	var f sql.NullInt64
	if err := s.db.QueryRow("SELECT first_chunk FROM sources WHERE label = ?", label).Scan(&f); err != nil {
		t.Fatal(err)
	}
	return f
}

// seedV8 is a v8 file: A (3 contiguous chunks), B (2), C (2 chunks at rowids
// 10 and 12), and a trigram table whose automatic rowids differ from the
// chunk rowids.
func seedV8(t *testing.T, path string) {
	t.Helper()
	openAtVersion(t, path, 8,
		`INSERT INTO sources (id, project, worktree, label, chunk_count, code_chunk_count) VALUES (1, '/p', '/p', 'A', 3, 0), (2, '/p', '/p', 'B', 2, 0), (3, '/p', '/p', 'C', 2, 0)`,
		`INSERT INTO chunks (rowid, title, content, source_id, content_type) VALUES
(1, 'a1', 'alphaone words', 1, 'prose'), (2, 'a2', 'alphatwo words', 1, 'prose'), (3, 'a3', 'alphathree words', 1, 'prose'),
(4, 'b1', 'betaone words', 2, 'prose'), (5, 'b2', 'betatwo words', 2, 'prose'),
(10, 'c1', 'gammaone words', 3, 'prose'), (12, 'c2', 'zebracrossing words', 3, 'prose')`,
		// Reverse order: automatic trigram rowids 1..7 do not match.
		`INSERT INTO chunks_trigram (title, content, source_id, content_type) VALUES
('c2', 'zebracrossing words', 3, 'prose'), ('c1', 'gammaone words', 3, 'prose'),
('b2', 'betatwo words', 2, 'prose'), ('b1', 'betaone words', 2, 'prose'),
('a3', 'alphathree words', 1, 'prose'), ('a2', 'alphatwo words', 1, 'prose'), ('a1', 'alphaone words', 1, 'prose')`,
	)
}

func TestMigration9(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cmgo.db")
	seedV8(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v, err := s.SchemaVersion(); err != nil || v != 9 || LatestSchema() != 9 {
		t.Fatalf("user_version %d (LatestSchema %d), %v; want 9", v, LatestSchema(), err)
	}
	for label, want := range map[string]sql.NullInt64{
		"A": {Int64: 1, Valid: true}, "B": {Int64: 4, Valid: true}, "C": {},
	} {
		if got := firstChunk(t, s, label); got != want {
			t.Errorf("first_chunk of %s = %v, want %v", label, got, want)
		}
	}
	if n := joinCount(t, s); n != 7 {
		t.Fatalf("rowid and source_id join = %d, want 7", n)
	}
	var rowid int64
	if err := s.db.QueryRow("SELECT rowid FROM chunks_trigram WHERE chunks_trigram MATCH 'zebracross'").Scan(&rowid); err != nil || rowid != 12 {
		t.Fatalf("trigram hit rowid %d, %v; want 12", rowid, err)
	}
}

func TestInsertSetsFirstChunk(t *testing.T) {
	s := openTest(t)
	mk := func(n int) []Chunk {
		var cs []Chunk
		for i := 0; i < n; i++ {
			cs = append(cs, Chunk{Title: "t", Content: "content number " + string(rune('a'+i))})
		}
		return cs
	}
	if _, err := s.Index(tk("/p"), "one", mk(3)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Index(tk("/p"), "two", mk(2)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.IndexBashOutput(tk("/p"), "bash:x", "raw", mk(4), 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Index(tk("/p"), "none", nil); err != nil {
		t.Fatal(err)
	}
	total := 0
	for label, n := range map[string]int{"one": 3, "two": 2, "bash:x": 4} {
		var id int64
		var lo, hi int64
		if err := s.db.QueryRow("SELECT id FROM sources WHERE label = ?", label).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if err := s.db.QueryRow("SELECT min(rowid), max(rowid) FROM chunks WHERE source_id = ?", id).Scan(&lo, &hi); err != nil {
			t.Fatal(err)
		}
		if f := firstChunk(t, s, label); !f.Valid || f.Int64 != lo || hi-lo+1 != int64(n) {
			t.Errorf("%s: first_chunk %v, rowids %d..%d, want %d chunks", label, f, lo, hi, n)
		}
		total += n
	}
	if f := firstChunk(t, s, "none"); f.Valid {
		t.Errorf("empty source first_chunk %v, want NULL", f)
	}
	if n := joinCount(t, s); n != total {
		t.Fatalf("rowid and source_id join = %d, want %d", n, total)
	}
}
