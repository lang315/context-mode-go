package doctor

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"

	"github.com/lang315/context-mode-go/internal/store"
)

// rawExec runs statements on path with the raw driver (no migrations).
func rawExec(t *testing.T, path string, stmts ...string) {
	t.Helper()
	db, err := driver.Open("file:"+path, fts5.Register)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

// freshDB creates a migrated DB at a temp path, adds sources as
// project:chunks pairs, closes it and returns its path.
func freshDB(t *testing.T, sources ...[2]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cmgo.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range sources {
		n, _ := strconv.Atoi(s[1])
		chunks := make([]store.Chunk, n)
		for j := range chunks {
			chunks[j] = store.Chunk{Title: "t", Content: "chunk " + strconv.Itoa(j)}
		}
		if _, err := st.Index(store.Key{Project: s[0], Worktree: s[0]}, "label"+strconv.Itoa(i), chunks); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDatabaseNewerSchema(t *testing.T) {
	path := freshDB(t)
	n := store.LatestSchema() + 1
	rawExec(t, path, "PRAGMA user_version = "+strconv.Itoa(n))
	want := "[WARN] Database: " + path + " schema v" + strconv.Itoa(n) + " is newer than this cmgo (v" + strconv.Itoa(store.LatestSchema()) +
		") — fix: install the newer cmgo again, or restore the backup taken before it"
	if got := checkDatabase(path); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestIntegrity(t *testing.T) {
	path := freshDB(t, [2]string{"/p", "40"})
	if got := checkIntegrity(path); got != "[OK] Integrity: ok" {
		t.Fatalf("fresh DB: %q", got)
	}
	// Garble the cell content of the sources_label index's root page: the
	// file still opens, and integrity_check reports the index.
	db, err := driver.Open("file:"+path, fts5.Register)
	if err != nil {
		t.Fatal(err)
	}
	var root, pageSize int
	if err := db.QueryRow("SELECT rootpage FROM sqlite_master WHERE name = 'sources_label'").Scan(&root); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("PRAGMA page_size").Scan(&pageSize); err != nil {
		t.Fatal(err)
	}
	db.Close()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	end := int64(root * pageSize)
	if _, err := f.WriteAt([]byte(strings.Repeat("\xff", 64)), end-64); err != nil {
		t.Fatal(err)
	}
	f.Close()
	got := checkIntegrity(path)
	fix := " — fix: quit every Claude Code session, then move cmgo.db, cmgo.db-wal and cmgo.db-shm in " + filepath.Dir(path) +
		" aside (or restore a copy from " + filepath.Join(filepath.Dir(path), "backups") + "); cmgo creates a new empty database on next start"
	reason := strings.TrimSuffix(strings.TrimPrefix(got, "[FAIL] Integrity: "), fix)
	if !strings.HasPrefix(got, "[FAIL] Integrity: ") || !strings.HasSuffix(got, fix) || reason == "" {
		t.Fatalf("corrupted DB: %q", got)
	}
	if strings.HasPrefix(reason, "*** in database") {
		t.Fatalf("reason is the header row: %q", got)
	}
	t.Logf("corrupted: %s", got)
	if got := checkIntegrity(filepath.Join(t.TempDir(), "missing.db")); got != "" {
		t.Fatalf("missing DB: %q, want skipped", got)
	}
}

func TestIndex(t *testing.T) {
	path := freshDB(t, [2]string{"/p", "2"}, [2]string{"/p", "3"}, [2]string{"/q", "1"})
	if got, want := checkIndex(path, "/p"), "[OK] Index: this project 2 sources, 5 chunks; all projects 3 sources"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got, want := checkIndex(freshDB(t), "/p"), "[OK] Index: this project 0 sources, 0 chunks; all projects 0 sources"; got != want {
		t.Fatalf("empty: got %q, want %q", got, want)
	}
}
