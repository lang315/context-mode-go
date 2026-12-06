package store

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

var (
	sparseOnce sync.Once
	sparseDir  string // holds the template, removed by TestMain
	sparseErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if sparseDir != "" {
		os.RemoveAll(sparseDir)
	}
	os.Exit(code)
}

// buildSparse writes a DB file where most of the file is free pages: 30
// sources of about 4 KB, 24 purged, both FTS indexes optimized (FTS5 deletes
// alone free almost no pages) and the WAL checkpointed away by Close.
func buildSparse(path string) error {
	s, err := Open(path)
	if err != nil {
		return err
	}
	defer s.Close()
	rnd := rand.New(rand.NewSource(1))
	for i := 0; i < 30; i++ {
		words := make([]string, 600)
		for j := range words {
			b := make([]byte, 6)
			for k := range b {
				b[k] = byte('a' + rnd.Intn(26))
			}
			words[j] = string(b)
		}
		if _, err := s.Index(tk("/p"), fmt.Sprintf("src%03d", i), []Chunk{{Title: "t", Content: strings.Join(words, " ")}}); err != nil {
			return err
		}
	}
	for i := 0; i < 24; i++ {
		if _, err := s.PurgeSource("/p", fmt.Sprintf("src%03d", i)); err != nil {
			return err
		}
	}
	for _, q := range []string{
		"INSERT INTO chunks (chunks) VALUES ('optimize')",
		"INSERT INTO chunks_trigram (chunks_trigram) VALUES ('optimize')",
		"PRAGMA wal_checkpoint(TRUNCATE)",
	} {
		if _, err := s.db.Exec(q); err != nil {
			return err
		}
	}
	var free, pages int
	s.db.QueryRow("PRAGMA freelist_count").Scan(&free)
	s.db.QueryRow("PRAGMA page_count").Scan(&pages)
	if free*4 < pages {
		return fmt.Errorf("not sparse: %d free of %d pages", free, pages)
	}
	return nil
}

// sparseDB opens a copy of the sparse template, built once per test run.
func sparseDB(t *testing.T, opts Options) (*Store, string) {
	t.Helper()
	sparseOnce.Do(func() {
		if sparseDir, sparseErr = os.MkdirTemp("", "cmgo-sparse-"); sparseErr == nil {
			sparseErr = buildSparse(filepath.Join(sparseDir, "cmgo.db"))
		}
	})
	if sparseErr != nil {
		t.Fatal(sparseErr)
	}
	b, err := os.ReadFile(filepath.Join(sparseDir, "cmgo.db"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cmgo.db")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := OpenWith(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func size(t *testing.T, path string) int64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0
		}
		t.Fatal(err)
	}
	return fi.Size()
}

func TestCompactSparse(t *testing.T) {
	s, path := sparseDB(t, Options{})
	before := size(t, path)
	ok, truncated, err := s.Compact(0.25)
	if err != nil || !ok || !truncated {
		t.Fatalf("Compact = vacuumed %v, truncated %v, %v; want true, true", ok, truncated, err)
	}
	if after := size(t, path); after >= before {
		t.Errorf("cmgo.db %d -> %d bytes, want smaller", before, after)
	}
	if w := size(t, path+"-wal"); w != 0 {
		t.Errorf("cmgo.db-wal is %d bytes, want 0", w)
	}
}

func TestCompactDense(t *testing.T) {
	s := openTest(t)
	put(t, s, tk("/p"), "x", contents("x", 3)...)
	var path string
	s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&path)
	db0, wal0 := size(t, path), size(t, path+"-wal")
	ok, _, err := s.Compact(0.25)
	if err != nil || ok {
		t.Fatalf("Compact = %v, %v; want false, nil", ok, err)
	}
	if db1, wal1 := size(t, path), size(t, path+"-wal"); db0 != db1 || wal0 != wal1 {
		t.Errorf("files changed: db %d -> %d, wal %d -> %d", db0, db1, wal0, wal1)
	}
}

// Review Focus 5. VACUUM fails with "database is locked" while another
// connection holds the write lock. A plain read transaction does not block it
// (measured here, WAL mode, with and without WAL frames); it only stops the
// WAL from being truncated afterwards.
func TestCompactBusy(t *testing.T) {
	s, path := sparseDB(t, Options{BusyTimeout: 500 * time.Millisecond})
	other, err := driver.Open("file:"+path, fts5.Register)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	tx, err := other.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO meta (key, value) VALUES ('held', '1')"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	ok, _, err := s.Compact(0.25)
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("Compact took %v", d)
	}
	if ok || err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("Compact = %v, %v; want an error containing %q", ok, err, "locked")
	}
	tx.Rollback()
	if _, err := s.SearchWithFallback("xxxxxx", SearchOpts{Project: "/p", Limit: 3}); err != nil {
		t.Fatalf("search after: %v", err)
	}
	if ok, _, err := s.Compact(0.25); err != nil || !ok {
		t.Fatalf("Compact after the lock is gone = %v, %v", ok, err)
	}
}

func TestCompactWithReader(t *testing.T) {
	s, path := sparseDB(t, Options{BusyTimeout: 500 * time.Millisecond})
	other, err := driver.Open("file:"+path, fts5.Register)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	tx, err := other.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow("SELECT count(*) FROM sources").Scan(&n); err != nil || n != 6 {
		t.Fatalf("reader sees %d sources, %v", n, err)
	}
	ok, truncated, err := s.Compact(0.25)
	if err != nil || !ok || truncated {
		t.Fatalf("Compact with a reader = vacuumed %v, truncated %v, %v; want true, false, nil", ok, truncated, err)
	}
	if w := size(t, path+"-wal"); w == 0 {
		t.Error("the WAL is empty: the reader should have kept it")
	}
	if err := tx.QueryRow("SELECT count(*) FROM sources").Scan(&n); err != nil || n != 6 {
		t.Fatalf("reader after = %d, %v", n, err)
	}
	tx.Rollback()
	var busy, log, done int
	if err := s.db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &done); err != nil || busy != 0 {
		t.Fatalf("checkpoint after the reader ended: busy %d, %v", busy, err)
	}
	if w := size(t, path+"-wal"); w != 0 {
		t.Errorf("the WAL is %d bytes after the checkpoint, want 0", w)
	}
}

func TestCompactKeepsRowids(t *testing.T) {
	s, _ := sparseDB(t, Options{})
	list := func() []string {
		rows, err := s.db.Query("SELECT source_id || ':' || rowid FROM chunks ORDER BY rowid")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var x string
			rows.Scan(&x)
			out = append(out, x)
		}
		return out
	}
	before, joins := list(), joinCount(t, s)
	if ok, _, err := s.Compact(0.25); err != nil || !ok {
		t.Fatalf("Compact = %v, %v", ok, err)
	}
	if after := list(); !reflect.DeepEqual(before, after) || len(after) != 6 {
		t.Errorf("chunks (source:rowid) changed: %d -> %d rows", len(before), len(after))
	}
	if n := joinCount(t, s); n != joins || n != 6 {
		t.Errorf("join count %d -> %d, want 6", joins, n)
	}
}
