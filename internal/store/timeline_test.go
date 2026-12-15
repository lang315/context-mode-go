package store

import (
	"strings"
	"testing"
	"time"
)

// event inserts a session event at ts (UTC 'YYYY-MM-DD HH:MM:SS').
func event(t *testing.T, s *Store, session, project, category, data, ts string) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO session_events(session_id, project, type, category, priority, data, data_hash, source_hook, created_at)
VALUES (?, ?, 'x', ?, 1, ?, 'H', 'test', ?)`, session, project, category, data, ts); err != nil {
		t.Fatal(err)
	}
}

func timelineText(rows []TimelineRow) string {
	var out []string
	for _, r := range rows {
		out = append(out, r.TS.UTC().Format("15:04:05")+" "+r.Label+" "+r.Text)
	}
	return strings.Join(out, "|")
}

func TestTimeline(t *testing.T) {
	s := openTest(t)
	k := Key{"/p", "/p", "s1"}
	event(t, s, "s1", "/p", "decision", "e1", "2026-12-04 10:00:00")
	event(t, s, "s2", "/p", "error", "e2", "2026-12-04 10:00:00")
	id := put(t, s, k, "docs", "first chunk", "second chunk")
	if _, err := s.db.Exec("UPDATE sources SET indexed_at = '2026-12-04 10:00:00' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	event(t, s, "s1", "/p", "task", "e3", "2026-12-04 10:00:05")
	event(t, s, "s1", "/q", "task", "other project", "2026-12-04 10:00:06")

	rows, more, err := s.Timeline(k, "worktree", "", 0, 0, 10, nil)
	if want := "10:00:00 decision e1|10:00:00 error e2|10:00:00 docs first chunk|10:00:05 task e3"; err != nil || more || timelineText(rows) != want {
		t.Fatalf("all: %q %v %v", timelineText(rows), more, err)
	}
	if rows[0].Seq == 0 || rows[2].SourceID != id || rows[2].Seq != 0 || rows[2].Kind != 1 {
		t.Fatalf("fields: %+v", rows)
	}
	// limit 2 runs to the end of the 10:00:00 group.
	rows, more, err = s.Timeline(k, "worktree", "", 0, 0, 2, nil)
	if err != nil || len(rows) != 3 || !more {
		t.Fatalf("limit 2: %q %v %v", timelineText(rows), more, err)
	}
	t1 := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC).UnixMilli()
	rows, _, _ = s.Timeline(k, "worktree", "", 0, t1, 10, nil)
	if timelineText(rows) != "10:00:05 task e3" {
		t.Fatalf("after t1: %q", timelineText(rows))
	}
	rows, _, _ = s.Timeline(k, "session", "", 0, 0, 10, nil)
	if timelineText(rows) != "10:00:00 decision e1|10:00:00 docs first chunk|10:00:05 task e3" {
		t.Fatalf("session: %q", timelineText(rows))
	}
	rows, _, _ = s.Timeline(k, "worktree", "session-events", 0, 0, 10, nil)
	if timelineText(rows) != "10:00:00 decision e1|10:00:00 error e2|10:00:05 task e3" {
		t.Fatalf("events only: %q", timelineText(rows))
	}
	rows, _, _ = s.Timeline(k, "worktree", "docs", 0, 0, 10, nil)
	if timelineText(rows) != "10:00:00 docs first chunk" {
		t.Fatalf("one source: %q", timelineText(rows))
	}
	mem := []TimelineRow{{TS: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC), Label: "memory project/CLAUDE.md", Text: "m", Kind: 2}}
	rows, _, _ = s.Timeline(k, "worktree", "", 0, 0, 10, mem)
	if want := "10:00:00 decision e1|10:00:00 error e2|10:00:00 docs first chunk|10:00:00 memory project/CLAUDE.md m|10:00:05 task e3"; timelineText(rows) != want {
		t.Fatalf("with memory: %q", timelineText(rows))
	}
}

func TestTimelineSourceID(t *testing.T) {
	s := openTest(t)
	a, _ := snapPair(t, s)
	rows, _, err := s.Timeline(tk("/p"), "project", "snap", a, 0, 10, nil)
	if err != nil || len(rows) != 1 || rows[0].SourceID != a || rows[0].Text != "SNAPSHOT phase=OLD" {
		t.Fatalf("by id A: %+v, %v", rows, err)
	}
	rows, _, err = s.Timeline(tk("/p"), "project", "snap", 0, 0, 10, nil)
	if err != nil || len(rows) != 2 {
		t.Fatalf("by label: %+v, %v", rows, err)
	}
}
