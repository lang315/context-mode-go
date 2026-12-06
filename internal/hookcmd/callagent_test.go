package hookcmd

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// callAgents returns the call_agents rows as "call_id agent_type".
func callAgents(t *testing.T, env map[string]string) []string {
	t.Helper()
	db, err := sql.Open("sqlite3", (&url.URL{Scheme: "file", Path: filepath.Join(env["CMGO_DIR"], "cmgo.db")}).String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT call_id || ' ' || agent_type FROM call_agents ORDER BY call_id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// noHookErrors fails the test when the hook logged an error.
func noHookErrors(t *testing.T, env map[string]string) {
	t.Helper()
	if b, err := os.ReadFile(filepath.Join(env["CMGO_DIR"], "hook-errors.log")); err == nil {
		t.Fatalf("errors logged: %s", b)
	}
}

// ctxCall is a hook input for a ctx_search call with extra top-level fields.
func ctxCall(extra string) string {
	return `{"session_id":"s1","tool_name":"mcp__cmgo__ctx_search","tool_input":{"queries":["x"]},"tool_response":[{"type":"text","text":"hit"}]` + extra + `}`
}

// A ctx_* call inside a subagent writes its agent row through both events,
// and no session event.
func TestCallAgentRow(t *testing.T) {
	env := hookEnv(t)
	if out := callHook(t, env, "posttooluse", ctxCall(`,"tool_use_id":"toolu_1","agent_id":"a1","agent_type":"Explore"`)); out != "" {
		t.Fatalf("posttooluse printed %q", out)
	}
	if out := callHook(t, env, "posttoolusefailure", ctxCall(`,"tool_use_id":"toolu_2","agent_id":"a1","agent_type":"Explore","error":"boom"`)); out != "" {
		t.Fatalf("posttoolusefailure printed %q", out)
	}
	if got := strings.Join(callAgents(t, env), ","); got != "toolu_1 Explore,toolu_2 Explore" {
		t.Fatalf("call_agents %q", got)
	}
	if rows := eventRows(t, env, "s1"); len(rows) != 0 {
		t.Fatalf("session events %q", rows)
	}
	noHookErrors(t, env)
}

func TestCallAgentNoType(t *testing.T) {
	for _, typ := range []string{``, `,"agent_type":""`, `,"agent_type":null`, `,"agent_type":3`} {
		env := hookEnv(t)
		callHook(t, env, "posttooluse", ctxCall(`,"tool_use_id":"toolu_1","agent_id":"a1"`+typ))
		if got := strings.Join(callAgents(t, env), ","); got != "toolu_1 subagent" {
			t.Fatalf("%s: call_agents %q", typ, got)
		}
	}
}

// assertNoDB runs the hook on a fresh data dir and checks that it printed
// nothing, logged nothing and created no cmgo.db.
func assertNoDB(t *testing.T, event, stdin string) {
	t.Helper()
	env := hookEnv(t)
	if out := callHook(t, env, event, stdin); out != "" {
		t.Fatalf("printed %q", out)
	}
	if _, err := os.Stat(filepath.Join(env["CMGO_DIR"], "cmgo.db")); !os.IsNotExist(err) {
		t.Fatalf("%s %s: cmgo.db exists (%v)", event, stdin, err)
	}
	noHookErrors(t, env)
}

// A main-session ctx_* call opens no DB.
func TestCallAgentMainSession(t *testing.T) {
	for _, ev := range []string{"posttooluse", "posttoolusefailure"} {
		assertNoDB(t, ev, ctxCall(`,"tool_use_id":"toolu_1"`))
		assertNoDB(t, ev, ctxCall(`,"tool_use_id":"toolu_1","agent_type":"main-agent"`)) // an --agent session
	}
}

// Review Focus 3: an agent_id that is not a non-empty string is the main session.
func TestCallAgentNotString(t *testing.T) {
	for _, id := range []string{`7`, `null`, `""`, `{}`} {
		assertNoDB(t, "posttooluse", ctxCall(`,"tool_use_id":"toolu_1","agent_id":`+id+`,"agent_type":"Explore"`))
	}
}

func TestCallAgentNoToolUseID(t *testing.T) {
	for _, id := range []string{``, `,"tool_use_id":""`, `,"tool_use_id":5`} {
		assertNoDB(t, "posttooluse", ctxCall(id+`,"agent_id":"a1","agent_type":"Explore"`))
	}
}

// The doctor round trip's stdin (PR 5 spec §3.5) on a fresh data dir with no
// MCP-ready sentinel opens no store: doctor's runs must not pay migrations.
func TestPreToolUseNoStore(t *testing.T) {
	assertNoDB(t, "pretooluse", `{"session_id":"cmgo-doctor","hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"ls"},"tool_use_id":"cmgo-doctor"}`)
}
