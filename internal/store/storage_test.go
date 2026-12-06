package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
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

// perSource is the number of rows of an FTS table per source_id.
func perSource(t *testing.T, s *Store, table string) map[int64]int {
	t.Helper()
	rows, err := s.db.Query("SELECT source_id, count(*) FROM " + table + " GROUP BY source_id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			t.Fatal(err)
		}
		out[id] = n
	}
	return out
}

// wantChunks checks both FTS tables hold exactly want chunks per source.
func wantChunks(t *testing.T, s *Store, want map[int64]int) {
	t.Helper()
	for _, table := range []string{"chunks", "chunks_trigram"} {
		if got := perSource(t, s, table); !reflect.DeepEqual(got, want) {
			t.Errorf("%s per source = %v, want %v", table, got, want)
		}
	}
}

func contents(prefix string, n int) []string {
	var out []string
	for i := 0; i < n; i++ {
		out = append(out, prefix+"word"+string(rune('a'+i))+" filler text")
	}
	return out
}

func TestRangeDeleteOneSource(t *testing.T) {
	three := func(t *testing.T) (*Store, [3]int64) {
		s := openTest(t)
		var ids [3]int64
		for i, l := range []string{"x", "y", "z"} {
			ids[i] = put(t, s, tk("/p"), l, contents(l, 3)...)
		}
		return s, ids
	}
	t.Run("replace", func(t *testing.T) {
		s, ids := three(t)
		y2 := put(t, s, tk("/p"), "y", contents("y2", 2)...)
		wantChunks(t, s, map[int64]int{ids[0]: 3, y2: 2, ids[2]: 3})
	})
	t.Run("purge source", func(t *testing.T) {
		s, ids := three(t)
		if n, err := s.PurgeSource("/p", "y"); err != nil || n != 4 {
			t.Fatalf("PurgeSource = %d, %v; want 4", n, err)
		}
		wantChunks(t, s, map[int64]int{ids[0]: 3, ids[2]: 3})
	})
	t.Run("purge project", func(t *testing.T) {
		s, _ := three(t)
		q := put(t, s, tk("/q"), "other", contents("o", 2)...)
		if _, _, _, err := s.PurgeProject("/p"); err != nil {
			t.Fatal(err)
		}
		wantChunks(t, s, map[int64]int{q: 2})
	})
	t.Run("cleanup", func(t *testing.T) {
		s, ids := three(t)
		if _, err := s.db.Exec("UPDATE sources SET indexed_at = '2020-01-01 00:00:00' WHERE id = ?", ids[1]); err != nil {
			t.Fatal(err)
		}
		if n, err := s.CleanupIfDue(time.Now(), 14*24*time.Hour, 24*time.Hour); err != nil || n != 1 {
			t.Fatalf("cleanup %d, %v", n, err)
		}
		wantChunks(t, s, map[int64]int{ids[0]: 3, ids[2]: 3})
	})
	t.Run("remap", func(t *testing.T) {
		s := openTest(t)
		old := put(t, s, Key{"/r/a", "/r/a", ""}, "x", contents("old", 2)...)
		newer := put(t, s, Key{"/r", "/r", ""}, "x", contents("new", 3)...)
		z := put(t, s, Key{"/r", "/r", ""}, "z", contents("z", 2)...)
		s.db.Exec("UPDATE sources SET indexed_at = '2026-01-01 00:00:00' WHERE id = ?", old)
		s.db.Exec("UPDATE sources SET indexed_at = '2026-03-01 00:00:00' WHERE id = ?", newer)
		if rep, err := s.RemapProjects([]Remap{{Old: "/r/a", New: "/r", Worktree: "/r"}}); err != nil || rep.Dropped != 1 {
			t.Fatalf("remap %+v, %v", rep, err)
		}
		wantChunks(t, s, map[int64]int{newer: 3, z: 2})
	})
}

// The helper behind every delete: a source with first_chunk goes by rowid
// range and the range delete is a rowid scan (PR 6a spec §2.3).
func TestDeleteSourceChunks(t *testing.T) {
	s := openTest(t)
	x := put(t, s, tk("/p"), "x", contents("x", 3)...)
	y := put(t, s, tk("/p"), "y", contents("y", 3)...)
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	n, err := deleteSourceChunks(tx, "id = ?", x)
	if err != nil || n != 3 {
		t.Fatalf("deleteSourceChunks = %d, %v; want 3", n, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	wantChunks(t, s, map[int64]int{y: 3})

	where, args := chunkFilter(sql.NullInt64{Int64: 5, Valid: true}, 3, 9)
	if where != "rowid BETWEEN ? AND ? AND source_id = ?" || !reflect.DeepEqual(args, []any{int64(5), int64(7), int64(9)}) {
		t.Errorf("range filter %q %v", where, args)
	}
	where, args = chunkFilter(sql.NullInt64{}, 3, 9)
	if where != "source_id = ?" || !reflect.DeepEqual(args, []any{int64(9)}) {
		t.Errorf("slow filter %q %v", where, args)
	}
	for _, q := range []string{
		"EXPLAIN QUERY PLAN DELETE FROM chunks_trigram WHERE rowid BETWEEN 1 AND 3 AND source_id = 1",
		"EXPLAIN QUERY PLAN DELETE FROM chunks WHERE rowid BETWEEN 1 AND 3 AND source_id = 1",
	} {
		var id, parent, unused int
		var detail string
		if err := s.db.QueryRow(q).Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %s", q, detail)
		if !strings.Contains(detail, "INDEX 0:><") {
			t.Errorf("not a rowid range: %s", detail)
		}
	}
}

// Review Focus 2: a source with no chunks removes no other source's chunks.
func TestDeleteEmptySource(t *testing.T) {
	s := openTest(t)
	x := put(t, s, tk("/p"), "x", contents("x", 3)...)
	put(t, s, tk("/p"), "e")
	y := put(t, s, tk("/p"), "y", contents("y", 3)...)
	if n, err := s.PurgeSource("/p", "e"); err != nil || n != 1 {
		t.Fatalf("PurgeSource(e) = %d, %v; want 1", n, err)
	}
	wantChunks(t, s, map[int64]int{x: 3, y: 3})
}

// Review Focus 3: a source the migration left NULL reads and deletes as before.
func TestNonContiguousSourceSlowPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cmgo.db")
	seedV8(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if f := firstChunk(t, s, "C"); f.Valid {
		t.Fatalf("C first_chunk %v, want NULL", f)
	}
	c2 := put(t, s, tk("/p"), "C2", "gammaone words", "zebracrossing words")
	const c = 3
	chunks := func(id int64) string {
		cs, err := s.SourceChunks(id)
		if err != nil {
			t.Fatal(err)
		}
		var b []string
		for _, x := range cs {
			b = append(b, x.Content)
		}
		return strings.Join(b, "|")
	}
	if a, b := chunks(c), chunks(c2); a != b || a != "gammaone words|zebracrossing words" {
		t.Errorf("SourceChunks C %q, C2 %q", a, b)
	}
	ta, _ := s.SourceText(c)
	tb, _ := s.SourceText(c2)
	if ta != tb || ta != "gammaone wordszebracrossing words" {
		t.Errorf("SourceText C %q, C2 %q", ta, tb)
	}
	ca, _ := s.SourceCard(c)
	cb, _ := s.SourceCard(c2)
	if ca.Chunks != cb.Chunks || ca.Bytes != cb.Bytes || ca.Bytes == 0 {
		t.Errorf("SourceCard C %+v, C2 %+v", ca, cb)
	}
	for _, label := range []string{"C", "C2"} {
		res, err := s.SearchWithFallback("zebracrossing", SearchOpts{Project: "/p", Worktree: "/p", Scope: "project", Source: label, SourceExact: true, Limit: 3})
		if err != nil || len(res) != 1 || res[0].Ord != 1 {
			t.Errorf("%s: hits %+v, %v; want one with Ord 1", label, res, err)
		}
	}
	if n, err := s.PurgeSource("/p", "C"); err != nil || n != 3 {
		t.Fatalf("PurgeSource(C) = %d, %v; want 3", n, err)
	}
	wantChunks(t, s, map[int64]int{1: 3, 2: 2, c2: 2})
}

// oldWrite adds a source the way a PR 5 binary did: no first_chunk, chunks
// then trigram rows with automatic rowids.
func oldWrite(t *testing.T, s *Store, label string, texts ...string) int64 {
	t.Helper()
	r, err := s.db.Exec("INSERT INTO sources (project, worktree, label, chunk_count, code_chunk_count) VALUES ('/p', '/p', ?, ?, 0)", label, len(texts))
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	for _, table := range []string{"chunks", "chunks_trigram"} {
		for _, c := range texts {
			if _, err := s.db.Exec("INSERT INTO "+table+" (title, content, source_id, content_type) VALUES (?, ?, ?, 'prose')", label, c, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	return id
}

// Review Focus 1: rows an older serve writes after migration 9.
func TestOldWriterRowsAfterMigration9(t *testing.T) {
	s := openTest(t)
	check := func(total int) {
		t.Helper()
		if n := joinCount(t, s); n != total {
			t.Fatalf("rowid and source_id join = %d, want %d", n, total)
		}
	}
	o1 := oldWrite(t, s, "old1", "oneword1 text", "oneword2 text", "oneword3 text")
	check(3)
	n1 := put(t, s, tk("/p"), "new", contents("nw", 2)...)
	check(5)
	o2 := oldWrite(t, s, "old2", "twoword1 text", "twoword2 text")
	check(7)
	for _, c := range []struct {
		label, q string
		ord      int
	}{{"old1", "oneword3", 2}, {"old2", "twoword2", 1}, {"new", "nwwordb", 1}} {
		res, err := s.SearchWithFallback(c.q, SearchOpts{Project: "/p", Worktree: "/p", Scope: "project", Source: c.label, SourceExact: true, Limit: 3})
		if err != nil || len(res) != 1 || res[0].Ord != c.ord {
			t.Errorf("%s: hits %+v, %v; want one with Ord %d", c.label, res, err, c.ord)
		}
	}
	if cs, err := s.SourceChunks(o2); err != nil || len(cs) != 2 || cs[0].Content != "twoword1 text" {
		t.Errorf("SourceChunks(old2) = %+v, %v", cs, err)
	}
	if _, err := s.PurgeSource("/p", "old1"); err != nil {
		t.Fatal(err)
	}
	wantChunks(t, s, map[int64]int{n1: 2, o2: 2})
	if _, err := s.PurgeSource("/p", "old2"); err != nil {
		t.Fatal(err)
	}
	wantChunks(t, s, map[int64]int{n1: 2})
	_ = o1
}

// Review Focus 4: a trigram row whose rowid is another source's chunk is
// dropped, never shown as that chunk (Q123).
func TestTrigramMismatchDropped(t *testing.T) {
	s := openTest(t)
	a := put(t, s, tk("/p"), "A", contents("a", 2)...)
	b := put(t, s, tk("/p"), "B", contents("b", 2)...)
	var max int64
	if err := s.db.QueryRow("SELECT max(rowid) FROM chunks").Scan(&max); err != nil {
		t.Fatal(err)
	}
	r := max + 100
	if _, err := s.db.Exec("INSERT INTO chunks (rowid, title, content, source_id, content_type) VALUES (?, 't', 'qqzzmark', ?, 'prose')", r, a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO chunks_trigram (rowid, title, content, source_id, content_type) VALUES (?, 't', 'qqzzmark', ?, 'prose')", r, b); err != nil {
		t.Fatal(err)
	}
	o := SearchOpts{Project: "/p", Scope: "project"}
	tri, err := s.ftsSearch("chunks_trigram", SanitizeTrigramQuery("qqzzmark"), 10, o)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range tri {
		if h.ChunkID == r {
			t.Errorf("trigram hit %+v was kept", h)
		}
	}
	por, err := s.ftsSearch("chunks", SanitizeQuery("qqzzmark"), 10, o)
	if err != nil || len(por) != 1 || por[0].ChunkID != r || por[0].SourceID != a {
		t.Errorf("porter hits %+v, %v; want R for A", por, err)
	}
}

func TestOrdFromRange(t *testing.T) {
	s := openTest(t)
	for _, l := range []string{"x", "y", "z"} {
		put(t, s, tk("/p"), l, "shared marker "+l+"1", "shared marker "+l+"2", "shared marker "+l+"3")
	}
	res, err := s.SearchWithFallback("shared marker", SearchOpts{Project: "/p", Worktree: "/p", Scope: "project", Limit: 9})
	if err != nil || len(res) == 0 {
		t.Fatalf("hits %d, %v", len(res), err)
	}
	for _, h := range res {
		var want int
		if err := s.db.QueryRow("SELECT count(*) FROM chunks WHERE source_id = ? AND rowid < ?", h.SourceID, h.ChunkID).Scan(&want); err != nil {
			t.Fatal(err)
		}
		if h.Ord != want {
			t.Errorf("%s: Ord %d, want %d", h.Source, h.Ord, want)
		}
	}
}

// The trigram search maps a hit to its chunk by a rowid lookup, not a scan.
func TestTrigramSearchPlan(t *testing.T) {
	s := openTest(t)
	put(t, s, tk("/p"), "x", contents("x", 3)...)
	where, args := scopeSQL(SearchOpts{Project: "/p", Scope: "project"})
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+ftsSQL("chunks_trigram", where), append(append([]any{`"xwordb"`}, args...), 10)...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	t.Log(strings.Join(plan, "\n"))
	// FTS5 shows a rowid lookup as "INDEX 0:=" and a full scan as "INDEX 0:".
	found := false
	for _, d := range plan {
		if strings.HasPrefix(d, "SCAN chunks VIRTUAL TABLE") {
			found = true
			if !strings.HasSuffix(d, "INDEX 0:=") {
				t.Errorf("chunks is not a rowid lookup: %s", d)
			}
		}
	}
	if !found {
		t.Errorf("no chunks step in the plan")
	}
}

// A wrong first_chunk never gives a negative or out-of-range Ord: the hit
// falls back to the count query.
func TestOrdGuardWrongFirstChunk(t *testing.T) {
	s := openTest(t)
	id := put(t, s, tk("/p"), "x", "guard marker one", "guard marker two", "guard marker three")
	for _, shift := range []int{5, -5} {
		if _, err := s.db.Exec("UPDATE sources SET first_chunk = first_chunk + ? WHERE id = ?", shift, id); err != nil {
			t.Fatal(err)
		}
		res, err := s.SearchWithFallback("guard marker", SearchOpts{Project: "/p", Worktree: "/p", Scope: "project", Limit: 5})
		if err != nil || len(res) != 3 {
			t.Fatalf("shift %d: hits %d, %v", shift, len(res), err)
		}
		for _, h := range res {
			var want int
			s.db.QueryRow("SELECT count(*) FROM chunks WHERE source_id = ? AND rowid < ?", id, h.ChunkID).Scan(&want)
			if h.Ord != want || h.Ord < 0 || h.Ord > 2 {
				t.Errorf("shift %d: Ord %d, want %d", shift, h.Ord, want)
			}
		}
		if _, err := s.db.Exec("UPDATE sources SET first_chunk = first_chunk - ? WHERE id = ?", shift, id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBackfillFirstChunk(t *testing.T) {
	s := openTest(t)
	if n, err := s.BackfillFirstChunk(); err != nil || n != 0 {
		t.Fatalf("empty DB: %d, %v; want 0", n, err)
	}
	put(t, s, tk("/p"), "new", contents("nw", 2)...)
	if n, err := s.BackfillFirstChunk(); err != nil || n != 0 {
		t.Fatalf("nothing NULL: %d, %v; want 0", n, err)
	}
	oldWrite(t, s, "old", "oneword1 text", "oneword2 text")
	if f := firstChunk(t, s, "old"); f.Valid {
		t.Fatalf("old-style first_chunk %v, want NULL", f)
	}
	// A non-contiguous source stays NULL: rowids 100 and 102.
	r, _ := s.db.Exec("INSERT INTO sources (project, worktree, label, chunk_count, code_chunk_count) VALUES ('/p', '/p', 'gap', 2, 0)")
	gid, _ := r.LastInsertId()
	for _, rid := range []int{100, 102} {
		for _, table := range []string{"chunks", "chunks_trigram"} {
			if _, err := s.db.Exec("INSERT INTO "+table+" (rowid, title, content, source_id, content_type) VALUES (?, 't', 'gap text', ?, 'prose')", rid, gid); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n, err := s.BackfillFirstChunk(); err != nil || n != 1 {
		t.Fatalf("first call: %d, %v; want 1", n, err)
	}
	var min int64
	s.db.QueryRow("SELECT min(rowid) FROM chunks WHERE source_id = (SELECT id FROM sources WHERE label = 'old')").Scan(&min)
	if f := firstChunk(t, s, "old"); !f.Valid || f.Int64 != min {
		t.Fatalf("old first_chunk %v, want %d", f, min)
	}
	if f := firstChunk(t, s, "gap"); f.Valid {
		t.Fatalf("gap first_chunk %v, want NULL", f)
	}
	if n, err := s.BackfillFirstChunk(); err != nil || n != 0 {
		t.Fatalf("second call: %d, %v; want 0", n, err)
	}
}

// The daily cleanup optimizes both FTS indexes: the delete alone frees almost
// nothing (PR 6a spec §3).
func TestCleanupOptimizes(t *testing.T) {
	build := func() (*Store, []string) {
		s := openTest(t)
		var old []string
		for i := 0; i < 50; i++ {
			l := "src" + string(rune('A'+i/10)) + string(rune('a'+i%10))
			var cs []string
			for j := 0; j < 20; j++ {
				cs = append(cs, strings.Repeat(l+" unique"+string(rune('a'+j))+" payload text for "+l+" chunk ", 8))
			}
			put(t, s, tk("/p"), l, cs...)
			if i >= 10 {
				old = append(old, l)
			}
		}
		for _, l := range old {
			if _, err := s.db.Exec("UPDATE sources SET indexed_at = '2020-01-01 00:00:00' WHERE label = ?", l); err != nil {
				t.Fatal(err)
			}
		}
		return s, old
	}
	rowsOf := func(s *Store, table string) int {
		return tableCount(t, s, "SELECT count(*) FROM "+table)
	}
	s1, old := build()
	for _, l := range old {
		if _, err := s1.PurgeSource("/p", l); err != nil {
			t.Fatal(err)
		}
	}
	s2, _ := build()
	if n, err := s2.CleanupIfDue(time.Now(), 14*24*time.Hour, 24*time.Hour); err != nil || n != 40 {
		t.Fatalf("cleanup %d, %v; want 40", n, err)
	}
	for _, table := range []string{"chunks_trigram_data", "chunks_data"} {
		a, b := rowsOf(s1, table), rowsOf(s2, table)
		t.Logf("%s rows: purge only %d, cleanup %d", table, a, b)
		if b >= a {
			t.Errorf("%s: cleanup left %d rows, purge only %d; want fewer", table, b, a)
		}
	}
	for _, s := range []*Store{s1, s2} {
		if n := tableCount(t, s, "SELECT count(*) FROM sources"); n != 10 {
			t.Errorf("sources %d, want 10", n)
		}
	}
}

// BackfillFirstChunk examines each source once: after a call that leaves an
// unfillable source NULL, a later call does not look at it again, and a source
// an older serve adds afterwards is still filled.
func TestBackfillRemembersExamined(t *testing.T) {
	s := openTest(t)
	r, _ := s.db.Exec("INSERT INTO sources (project, worktree, label, chunk_count, code_chunk_count) VALUES ('/p', '/p', 'gap', 2, 0)")
	gid, _ := r.LastInsertId()
	for _, rid := range []int{100, 102} {
		for _, table := range []string{"chunks", "chunks_trigram"} {
			if _, err := s.db.Exec("INSERT INTO "+table+" (rowid, title, content, source_id, content_type) VALUES (?, 't', 'gap text', ?, 'prose')", rid, gid); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n, err := s.BackfillFirstChunk(); err != nil || n != 0 {
		t.Fatalf("first call: %d, %v; want 0 (gap is not contiguous)", n, err)
	}
	var done string
	if err := s.db.QueryRow("SELECT value FROM meta WHERE key = 'first_chunk_backfill_id'").Scan(&done); err != nil || done != fmt.Sprint(gid) {
		t.Fatalf("first_chunk_backfill_id = %q, %v; want %d", done, err, gid)
	}
	// Make gap fillable behind the backfill's back: it must not look again.
	for _, table := range []string{"chunks", "chunks_trigram"} {
		if _, err := s.db.Exec("UPDATE " + table + " SET rowid = 101 WHERE rowid = 102"); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.BackfillFirstChunk(); err != nil || n != 0 {
		t.Fatalf("second call: %d, %v; want 0 (gap was examined already)", n, err)
	}
	if f := firstChunk(t, s, "gap"); f.Valid {
		t.Fatalf("gap first_chunk %v, want NULL", f)
	}
	oldWrite(t, s, "later", "laterword1 text", "laterword2 text")
	if n, err := s.BackfillFirstChunk(); err != nil || n != 1 {
		t.Fatalf("third call: %d, %v; want 1", n, err)
	}
	if f := firstChunk(t, s, "later"); !f.Valid {
		t.Fatal("later first_chunk is NULL")
	}
}
