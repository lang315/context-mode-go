package store

import (
	"path/filepath"
	"testing"
)

// seedKey writes one row keyed project into every keyed table.
func seedKey(t *testing.T, s *Store, project, session string) {
	t.Helper()
	for _, q := range []string{
		`INSERT INTO session_meta(session_id, project, started_at, last_event_at) VALUES (?1, ?2, '2026-01-01 00:00:00', '2026-01-01 00:00:00')`,
		`INSERT INTO session_events(session_id, project, type, category, priority, data, data_hash, source_hook, created_at) VALUES (?1, ?2, 't', 'c', 1, 'd', 'H', 'h', '2026-01-01 00:00:00')`,
		`INSERT INTO tool_stats(server_id, cc_pid, project, tool, calls, bytes_returned, bytes_kept, started_at, window, updated_at) VALUES (?1, 0, ?2, 'ctx_search', 1, 10, 100, '2026-01-01 00:00:00', '', '2026-01-01 00:00:00')`,
	} {
		if _, err := s.db.Exec(q, session, project); err != nil {
			t.Fatal(err)
		}
	}
}

func count(t *testing.T, s *Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRemapProjects(t *testing.T) {
	s := openTest(t)
	seedKey(t, s, "/r/a", "sa")
	seedKey(t, s, "/r", "sr")
	if _, err := s.db.Exec(`INSERT INTO stats_totals(project, calls, bytes_returned, bytes_kept, first_at) VALUES
('/r/a', 2, 20, 200, '2026-01-01 00:00:00'), ('/r', 3, 30, 300, '2026-02-01 00:00:00')`); err != nil {
		t.Fatal(err)
	}
	old := put(t, s, Key{"/r/a", "/r/a", ""}, "x", "old one")
	put(t, s, Key{"/r/a", "/r/a", ""}, "y", "moved")
	newer := put(t, s, Key{"/r", "/r", ""}, "x", "new one", "new two")
	s.db.Exec("UPDATE sources SET indexed_at = '2026-01-01 00:00:00' WHERE id = ?", old)
	s.db.Exec("UPDATE sources SET indexed_at = '2026-03-01 00:00:00' WHERE id = ?", newer)

	rep, err := s.RemapProjects([]Remap{{Old: "/r/a", New: "/r", Worktree: "/r"}})
	if err != nil || rep != (RemapReport{Keys: 1, Sources: 1, Dropped: 1}) {
		t.Fatalf("report %+v, %v", rep, err)
	}
	for _, table := range []string{"sources", "session_meta", "session_events", "tool_stats", "stats_totals"} {
		if n := count(t, s, "SELECT count(*) FROM "+table+" WHERE project = '/r/a'"); n != 0 {
			t.Errorf("%s: %d rows keyed /r/a", table, n)
		}
	}
	if n := count(t, s, "SELECT count(*) FROM sources WHERE project = '/r' AND label = 'x' AND id = ?", newer); n != 1 {
		t.Error("newer x not kept")
	}
	if n := count(t, s, "SELECT count(*) FROM chunks WHERE source_id = ?", newer); n != 2 {
		t.Errorf("newer x has %d chunks", n)
	}
	if n := count(t, s, "SELECT count(*) FROM chunks WHERE source_id = ?", old); n != 0 {
		t.Errorf("older x left %d chunks", n)
	}
	if n := count(t, s, "SELECT count(*) FROM chunks_trigram WHERE source_id = ?", old); n != 0 {
		t.Errorf("older x left %d trigram rows", n)
	}
	if n := count(t, s, "SELECT count(*) FROM sources WHERE project = '/r' AND worktree = '/r' AND label = 'y'"); n != 1 {
		t.Error("y not moved to worktree /r")
	}
	var calls, ret, kept int
	var first string
	if err := s.db.QueryRow("SELECT calls, bytes_returned, bytes_kept, first_at FROM stats_totals WHERE project = '/r'").Scan(&calls, &ret, &kept, &first); err != nil ||
		calls != 5 || ret != 50 || kept != 500 || first != "2026-01-01 00:00:00" {
		t.Fatalf("stats_totals %d %d %d %s, %v", calls, ret, kept, first, err)
	}
	if keys, err := s.ProjectKeys(); err != nil || len(keys) != 1 || keys[0] != "/r" {
		t.Fatalf("keys %v, %v", keys, err)
	}
}

func TestRemapKeepsOtherWorktree(t *testing.T) {
	s := openTest(t)
	put(t, s, Key{"/r/w1", "/r/w1", ""}, "x", "one")
	put(t, s, Key{"/r/w2", "/r/w2", ""}, "x", "two")
	rep, err := s.RemapProjects([]Remap{{"/r/w1", "/r", "/r/w1"}, {"/r/w2", "/r", "/r/w2"}})
	if err != nil || rep.Keys != 2 || rep.Dropped != 0 {
		t.Fatalf("%+v, %v", rep, err)
	}
	if n := count(t, s, "SELECT count(*) FROM sources WHERE project = '/r' AND label = 'x'"); n != 2 {
		t.Fatalf("%d x rows, want 2", n)
	}
}

func TestBackup(t *testing.T) {
	s := openTest(t)
	put(t, s, tk("/p"), "a", "x")
	put(t, s, tk("/p"), "b", "x")
	p := filepath.Join(t.TempDir(), "copy.db")
	if err := s.Backup(p); err != nil {
		t.Fatal(err)
	}
	c, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if n := count(t, c, "SELECT count(*) FROM sources"); n != 2 {
		t.Fatalf("backup has %d sources", n)
	}
	if err := s.Backup(p); err == nil {
		t.Fatal("second backup to the same path did not fail")
	}
}

// batch stores one ctx_batch output under k, as ctx_batch does.
func batch(t *testing.T, s *Store, k Key, content string) int64 {
	t.Helper()
	r, err := s.IndexSerial(k, "ctx_batch:", []Chunk{{Title: "out", Content: content}})
	if err != nil {
		t.Fatal(err)
	}
	return r.SourceID
}

// wantBatch checks source id still exists with label and its own text.
func wantBatch(t *testing.T, s *Store, id int64, project, label, content string) {
	t.Helper()
	var p, l string
	if err := s.db.QueryRow("SELECT project, label FROM sources WHERE id = ?", id).Scan(&p, &l); err != nil || p != project || l != label {
		t.Errorf("source %d: %q %q, %v; want %q %q", id, p, l, err, project, label)
		return
	}
	if n := count(t, s, "SELECT count(*) FROM chunks WHERE source_id = ? AND content = ?", id, content); n != 1 {
		t.Errorf("source %d: %d chunks with its content", id, n)
	}
	if body, err := s.SourceText(id); err != nil || body != content {
		t.Errorf("source %d: text %q, %v", id, body, err)
	}
}

// A ctx_batch:<n> label is a per-project serial: the same label under two
// old keys is two outputs, so a clash renumbers the moved one.
func TestRemapRenumbersBatchSerial(t *testing.T) {
	s := openTest(t)
	keep := batch(t, s, Key{"/r", "/r", ""}, "root output")
	moved := batch(t, s, Key{"/r/sub", "/r/sub", ""}, "sub output")
	rep, err := s.RemapProjects([]Remap{{Old: "/r/sub", New: "/r", Worktree: "/r"}})
	if err != nil || rep != (RemapReport{Keys: 1, Sources: 1}) {
		t.Fatalf("report %+v, %v", rep, err)
	}
	wantBatch(t, s, keep, "/r", "ctx_batch:1", "root output")
	wantBatch(t, s, moved, "/r", "ctx_batch:2", "sub output")
}

// An old serve still writing the old key after a remap restarts its serial
// at ctx_batch:1; the next remap keeps both outputs.
func TestRemapBatchSerialAgain(t *testing.T) {
	s := openTest(t)
	first := batch(t, s, Key{"/r/a", "/r/a", ""}, "first")
	m := []Remap{{Old: "/r/a", New: "/r", Worktree: "/r"}}
	if _, err := s.RemapProjects(m); err != nil {
		t.Fatal(err)
	}
	second := batch(t, s, Key{"/r/a", "/r/a", ""}, "second")
	rep, err := s.RemapProjects(m)
	if err != nil || rep != (RemapReport{Keys: 1, Sources: 1}) {
		t.Fatalf("report %+v, %v", rep, err)
	}
	wantBatch(t, s, first, "/r", "ctx_batch:1", "first")
	wantBatch(t, s, second, "/r", "ctx_batch:2", "second")
}
