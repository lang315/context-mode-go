package store

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Migration 8 only adds tables: a v7 file keeps its rows.
func TestMigration8KeepsRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cmgo.db")
	openAtVersion(t, path, 7,
		`INSERT INTO tool_stats (server_id, cc_pid, project, tool, calls, bytes_returned, bytes_kept, started_at, window, updated_at) VALUES ('srv', 1, '/p', 'ctx_search', 3, 30, 0, '2026-12-01 10:00:00', 's1', '2026-12-01 10:00:00')`,
		`INSERT INTO sources (project, worktree, label, chunk_count, code_chunk_count) VALUES ('/p', '/p', 'a', 1, 0)`,
	)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var v int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != 10 || LatestSchema() != 10 {
		t.Fatalf("user_version %d (LatestSchema %d), %v; want 10", v, LatestSchema(), err)
	}
	for q, want := range map[string]int{
		"SELECT count(*) FROM tool_stats WHERE calls = 3": 1,
		"SELECT count(*) FROM sources":                    1,
		"SELECT count(*) FROM tool_calls":                 0,
		"SELECT count(*) FROM call_agents":                0,
	} {
		if n := tableCount(t, s, q); n != want {
			t.Errorf("%s = %d, want %d", q, n, want)
		}
	}
}

// A call with an id writes one tool_calls row with the tool_stats row's
// numbers and window; a repeated id writes no second row; no id writes none.
func TestToolCallsWrite(t *testing.T) {
	s := openTest(t)
	if err := s.SetSessionCC("s1", "/p", 4242); err != nil {
		t.Fatal(err)
	}
	if err := s.AddToolStatExec("srv", 4242, "/p", "2026-12-01 10:00:00", "ctx_execute", 100, 900, 0, "toolu_1"); err != nil {
		t.Fatal(err)
	}
	var server, window, project, tool, started string
	var cc int
	var returned, kept int64
	if err := s.db.QueryRow("SELECT server_id, cc_pid, started_at, window, project, tool, returned, kept FROM tool_calls WHERE call_id = 'toolu_1'").
		Scan(&server, &cc, &started, &window, &project, &tool, &returned, &kept); err != nil {
		t.Fatal(err)
	}
	if server != "srv" || cc != 4242 || started != "2026-12-01 10:00:00" || window != "s1" || project != "/p" || tool != "ctx_execute" || returned != 100 || kept != 900 {
		t.Fatalf("row %s %d %s %s %s %s %d %d", server, cc, started, window, project, tool, returned, kept)
	}
	if err := s.AddToolStatExec("srv", 4242, "/p", "2026-12-01 10:00:00", "ctx_execute", 5, 5, 0, "toolu_1"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddToolStatExec("srv", 4242, "/p", "2026-12-01 10:00:00", "ctx_execute", 5, 5, 0, ""); err != nil {
		t.Fatal(err)
	}
	if n := tableCount(t, s, "SELECT count(*) FROM tool_calls"); n != 1 {
		t.Fatalf("tool_calls rows %d, want 1", n)
	}
	if n := tableCount(t, s, "SELECT calls FROM tool_stats WHERE window = 's1'"); n != 3 {
		t.Fatalf("tool_stats calls %d, want 3", n)
	}
}

// Review Focus 1: a call recorded before its session links has window ”
// and moves to the session with the tool_stats rows.
func TestToolCallsFollowLinkLate(t *testing.T) {
	s := openTest(t)
	if err := s.AddToolStatExec("srv", 4242, "/p", "2026-10-21 08:00:00", "ctx_search", 10, 0, 0, "toolu_1"); err != nil {
		t.Fatal(err)
	}
	if n := tableCount(t, s, "SELECT count(*) FROM tool_calls WHERE window = ''"); n != 1 {
		t.Fatalf("unlinked rows %d, want 1", n)
	}
	claudeStart := time.Date(2026, 10, 21, 7, 59, 59, 0, time.UTC)
	if _, err := s.InsertEventsAndLink("s1", "/p", "UserPromptSubmit", promptEvent("hi"), func() (int, time.Time) { return 4242, claudeStart }); err != nil {
		t.Fatal(err)
	}
	if err := s.AddCallAgent("toolu_1", "Explore"); err != nil {
		t.Fatal(err)
	}
	got, err := s.SessionAgents("s1")
	if err != nil {
		t.Fatal(err)
	}
	if want := []AgentStat{{Type: "Explore", Calls: 1, Kept: 0, Returned: 10}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("SessionAgents = %+v, want %+v", got, want)
	}
}

func TestSessionAgents(t *testing.T) {
	s := openTest(t)
	if err := s.SetSessionCC("s1", "/p", 4242); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSessionCC("s2", "/q", 5); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		cc             int
		project, id    string
		returned, kept int64
	}{
		{4242, "/p", "t1", 10, 100},
		{4242, "/p", "t2", 20, 200},
		{4242, "/p", "t3", 30, 300},
		{4242, "/p", "t4", 40, 400}, // main session: no agent row
		{5, "/q", "t5", 50, 500},    // another window
	} {
		if err := s.AddToolStatExec("srv", c.cc, c.project, "2026-12-01 10:00:00", "ctx_search", c.returned, c.kept, 0, c.id); err != nil {
			t.Fatal(err)
		}
	}
	for id, typ := range map[string]string{"t1": "general-purpose", "t2": "Explore", "t3": "general-purpose", "t5": "general-purpose"} {
		if err := s.AddCallAgent(id, typ); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddCallAgent("t1", "other"); err != nil { // OR IGNORE: the first row stays
		t.Fatal(err)
	}
	got, err := s.SessionAgents("s1")
	if err != nil {
		t.Fatal(err)
	}
	want := []AgentStat{{Type: "general-purpose", Calls: 2, Kept: 400, Returned: 40}, {Type: "Explore", Calls: 1, Kept: 200, Returned: 20}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SessionAgents = %+v, want %+v", got, want)
	}
}

// Rows older than SessionRetention go from both tables; newer rows stay.
func TestCleanupDropsOldCallRows(t *testing.T) {
	s := openTest(t)
	for _, id := range []string{"old", "new"} {
		if err := s.AddToolStatExec("srv", 0, "/p", "2026-12-01 10:00:00", "ctx_search", 1, 0, 0, id); err != nil {
			t.Fatal(err)
		}
		if err := s.AddCallAgent(id, "Explore"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddCallAgent("orphan-old", "Explore"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddCallAgent("orphan-new", "Explore"); err != nil {
		t.Fatal(err)
	}
	// With the clock 8 days ahead, rows written now are 8 days old and rows
	// stamped 2 days ahead are 6 days old. A call's agent row goes with it.
	for _, q := range []string{
		"UPDATE tool_calls SET at = datetime('now', '+2 days') WHERE call_id = 'new'",
		"UPDATE call_agents SET at = datetime('now', '+2 days') WHERE call_id IN ('new', 'orphan-new')",
		"UPDATE call_agents SET at = datetime('now', '+2 days') WHERE call_id = 'old'",
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CleanupIfDue(time.Now().Add(8*24*time.Hour), 14*24*time.Hour, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]int{
		"SELECT count(*) FROM tool_calls WHERE call_id = 'new'":                   1,
		"SELECT count(*) FROM tool_calls":                                         1,
		"SELECT count(*) FROM call_agents WHERE call_id IN ('new', 'orphan-new')": 2,
		"SELECT count(*) FROM call_agents":                                        2,
	} {
		if n := tableCount(t, s, q); n != want {
			t.Errorf("%s = %d, want %d", q, n, want)
		}
	}
}

func TestPurgeProjectDropsCallRows(t *testing.T) {
	s := openTest(t)
	for _, c := range []struct{ project, id string }{{"/p", "p1"}, {"/p", "p2"}, {"/q", "q1"}} {
		if err := s.AddToolStatExec("srv", 0, c.project, "2026-12-01 10:00:00", "ctx_search", 1, 0, 0, c.id); err != nil {
			t.Fatal(err)
		}
		if err := s.AddCallAgent(c.id, "Explore"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, err := s.PurgeProject("/p"); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]int{
		"SELECT count(*) FROM tool_calls":                       1,
		"SELECT count(*) FROM tool_calls WHERE call_id = 'q1'":  1,
		"SELECT count(*) FROM call_agents":                      1,
		"SELECT count(*) FROM call_agents WHERE call_id = 'q1'": 1,
	} {
		if n := tableCount(t, s, q); n != want {
			t.Errorf("%s = %d, want %d", q, n, want)
		}
	}
}

// Stats fills Agents for a linked session only.
func TestStatsAgents(t *testing.T) {
	s := openTest(t)
	if err := s.SetSessionCC("s1", "/p", 4242); err != nil {
		t.Fatal(err)
	}
	if err := s.AddToolStatExec("srv", 4242, "/p", "2026-12-01 10:00:00", "ctx_search", 10, 0, 0, "t1"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddCallAgent("t1", "Explore"); err != nil {
		t.Fatal(err)
	}
	st, err := s.Stats(StatsQuery{ServerID: "srv", CCPID: 4242, Project: "/p"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []AgentStat{{Type: "Explore", Calls: 1, Returned: 10}}; !reflect.DeepEqual(st.Agents, want) {
		t.Fatalf("linked Agents = %+v, want %+v", st.Agents, want)
	}
	if st, err = s.Stats(StatsQuery{ServerID: "srv", Project: "/p"}); err != nil || st.Agents != nil {
		t.Fatalf("unlinked Agents = %+v, %v; want nil", st.Agents, err)
	}
}
