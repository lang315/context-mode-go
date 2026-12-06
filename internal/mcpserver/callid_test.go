package mcpserver

import (
	"context"
	"database/sql"
	"net/url"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The call id travels as JSON-RPC _meta, in the shape Claude Code sends
// (PR 5 spike): a string id gives one tool_calls row; no _meta or a
// non-string id gives none.
func TestRecordCallID(t *testing.T) {
	h := newHarness(t, nil)
	row := h.recordStats()
	for _, meta := range []mcp.Meta{
		{"claudecode/toolUseId": "toolu_9", "progressToken": 2},
		nil,
		{"claudecode/toolUseId": 7},
		{"claudecode/toolUseId": ""},
	} {
		params := &mcp.CallToolParams{Name: "ctx_search", Arguments: map[string]any{"queries": []string{"x"}}, Meta: meta}
		if _, err := h.Session.CallTool(context.Background(), params); err != nil {
			t.Fatal(err)
		}
	}
	if !h.Deps.Stats.Flush(5 * time.Second) {
		t.Fatal("stats queue did not drain")
	}
	db, err := sql.Open("sqlite3", (&url.URL{Scheme: "file", Path: h.Deps.Cfg.DBPath}).String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT call_id, tool FROM tool_calls")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var id, tool string
		if err := rows.Scan(&id, &tool); err != nil {
			t.Fatal(err)
		}
		got = append(got, id+" "+tool)
	}
	if len(got) != 1 || got[0] != "toolu_9 ctx_search" {
		t.Fatalf("tool_calls %q, want [toolu_9 ctx_search]", got)
	}
	if n := row("ctx_search").Calls; n != 4 {
		t.Fatalf("tool_stats calls %d, want 4", n)
	}
}
