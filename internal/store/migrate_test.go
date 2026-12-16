package store

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

// openAtVersion builds a DB file at schema version v with the raw driver and
// runs seed against it, then closes it.
func openAtVersion(t *testing.T, path string, v int, seed ...string) {
	t.Helper()
	db, err := driver.Open("file:"+path, fts5.Register)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	stmts := append([]string{}, migrations[:v]...)
	stmts = append(stmts, "PRAGMA user_version = "+strconv.Itoa(v))
	stmts = append(stmts, seed...)
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func TestMigrationRebuildsSources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cmgo.db")
	openAtVersion(t, path, 6,
		`INSERT INTO sources (id, project, label, chunk_count, code_chunk_count, indexed_at) VALUES (3, '/p', 'a', 1, 0, '2026-12-01 10:00:00'), (7, '/p', 'b', 1, 0, '2026-12-01 11:00:00')`,
		`INSERT INTO chunks (title, content, source_id, content_type) VALUES ('A', 'alpha', 3, 'prose'), ('B', 'beta', 7, 'prose')`,
	)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.db.Query("SELECT s.id, s.worktree, s.session_id, c.content FROM sources s JOIN chunks c ON c.source_id = s.id ORDER BY s.id")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var id int64
		var wt, sid, content string
		if err := rows.Scan(&id, &wt, &sid, &content); err != nil {
			t.Fatal(err)
		}
		got = append(got, strconv.FormatInt(id, 10)+"|"+wt+"|"+sid+"|"+content)
	}
	rows.Close()
	if strings.Join(got, ",") != "3|/p||alpha,7|/p||beta" {
		t.Fatalf("rows %v", got)
	}
	k := Key{Project: "/p", Worktree: "/p"}
	r, err := s.Index(k, "c", []Chunk{{Content: "x"}})
	if err != nil || r.SourceID != 8 {
		t.Fatalf("new id %d, %v", r.SourceID, err)
	}
	if _, err := s.db.Exec("DELETE FROM sources WHERE id = 8"); err != nil {
		t.Fatal(err)
	}
	if r, err := s.Index(k, "d", []Chunk{{Content: "x"}}); err != nil || r.SourceID != 9 {
		t.Fatalf("id after delete %d, %v (AUTOINCREMENT must not reuse 8)", r.SourceID, err)
	}
}

// An old serve still running after the upgrade inserts without the new
// columns; the row gets worktree ” (mixed versions, spec §3.3).
func TestOldWriterInsert(t *testing.T) {
	s := openTest(t)
	if _, err := s.db.Exec("INSERT INTO sources (project, label, chunk_count, code_chunk_count, indexed_at) VALUES ('/p','x',0,0,datetime('now'))"); err != nil {
		t.Fatal(err)
	}
	var wt, sid string
	if err := s.db.QueryRow("SELECT worktree, session_id FROM sources WHERE label = 'x'").Scan(&wt, &sid); err != nil || wt != "" || sid != "" {
		t.Fatalf("worktree %q session %q, %v", wt, sid, err)
	}
}
