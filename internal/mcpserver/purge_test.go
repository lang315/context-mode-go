package mcpserver

import (
	"strconv"
	"strings"
	"testing"

	"github.com/lang315/context-mode-go/internal/store"
)

const purgeCancelled = "Purge cancelled. Pass confirm: true to proceed."

func purgeSummary(rows int64, scope string) string {
	return "ctx_purge: deleted " + strconv.FormatInt(rows, 10) + " rows (scope: " + scope + "). This cannot be undone."
}

func TestPurgeScopes2b(t *testing.T) {
	h := newHarness(t, nil)
	for _, raw := range []string{`{"confirm":true}`, `{"confirm":true,"project":false}`, `{}`} {
		if out, isErr := h.call("ctx_purge", raw); !isErr || out != "ctx_purge: pick one scope — session, source, or project." {
			t.Errorf("%s: isErr=%v %q", raw, isErr, out)
		}
	}
	for _, raw := range []string{`{"confirm":true,"session":"a","source":"b"}`, `{"confirm":true,"session":"s","project":true}`, `{"confirm":true,"source":"b","project":true}`} {
		if out, isErr := h.call("ctx_purge", raw); !isErr || out != "ctx_purge: pick only one scope — session, source, or project." {
			t.Errorf("%s: isErr=%v %q", raw, isErr, out)
		}
	}
}

func TestPurgeSource(t *testing.T) {
	h := newHarness(t, nil)
	h.index("docs", store.Chunk{Title: "A", Content: "alpha"}, store.Chunk{Title: "B", Content: "beta"})
	h.index("other", store.Chunk{Title: "A", Content: "gamma"})
	if out, isErr := h.call("ctx_purge", `{"source":"docs","confirm":true}`); isErr || out != purgeSummary(3, "source") {
		t.Fatalf("isErr=%v %q", isErr, out)
	}
	if n, _ := h.Deps.Store.CountSources(h.Deps.key(), "project", ""); n != 1 {
		t.Fatalf("%d sources left, want 1", n)
	}
}

func TestPurgeSourceLabelWins(t *testing.T) {
	h := newHarness(t, nil)
	h.index("s2", store.Chunk{Title: "A", Content: "one"})
	h.index("docs", store.Chunk{Title: "A", Content: "two"})
	if out, isErr := h.call("ctx_purge", `{"source":"s2","confirm":true}`); isErr || out != purgeSummary(2, "source") {
		t.Fatalf("isErr=%v %q", isErr, out)
	}
	if n, _ := h.Deps.Store.CountSources(h.Deps.key(), "project", "docs"); n != 1 {
		t.Fatal("docs deleted")
	}
	if n, _ := h.Deps.Store.CountSources(h.Deps.key(), "project", "s2"); n != 0 {
		t.Fatal("s2 kept")
	}
}

func TestPurgeSourceCancel(t *testing.T) {
	h := newHarness(t, nil)
	h.index("docs", store.Chunk{Title: "A", Content: "alpha"})
	if out, isErr := h.call("ctx_purge", `{"source":"docs"}`); isErr || out != purgeCancelled {
		t.Fatalf("isErr=%v %q", isErr, out)
	}
	if n, _ := h.Deps.Store.CountSources(h.Deps.key(), "project", "docs"); n != 1 {
		t.Fatal("docs deleted")
	}
}

func TestPurgeCancel(t *testing.T) {
	h := newHarness(t, nil)
	h.events("s", "", store.Event{Type: "decision", Category: "decision", Priority: 2, Data: "kept"})
	for _, raw := range []string{`{"project":true}`, `{"session":"s","confirm":false}`} {
		if out, isErr := h.call("ctx_purge", raw); isErr || out != purgeCancelled {
			t.Errorf("%s: isErr=%v %q", raw, isErr, out)
		}
	}
	if evs, _ := h.Deps.Store.SessionEvents("s"); len(evs) != 1 {
		t.Fatalf("events deleted: %d left", len(evs))
	}
}

func TestPurgeStrict(t *testing.T) {
	h := newHarness(t, nil)
	for raw, want := range map[string]string{
		`{"confirm":"yes","project":true}`:   `ctx_purge: confirm: Invalid input: expected boolean, received string. Correct call: ctx_purge({project:true,confirm:true})`,
		`{"confirm":true,"scope":"project"}`: `ctx_purge: Unknown field "scope". Fix: use "queries". Correct call: ctx_purge({project:true,confirm:true})`,
	} {
		if out, isErr := h.call("ctx_purge", raw); !isErr || out != want {
			t.Errorf("%s: isErr=%v %q", raw, isErr, out)
		}
	}
}

func TestPurgeSession(t *testing.T) {
	h := newHarness(t, nil)
	h.events("s", "", store.Event{Type: "decision", Category: "decision", Priority: 2, Data: "gizmo one"},
		store.Event{Type: "decision", Category: "decision", Priority: 2, Data: "gizmo uno"})
	h.events("s2", "", store.Event{Type: "decision", Category: "decision", Priority: 2, Data: "gizmo two"})
	h.index("notes", store.Chunk{Title: "Alpha", Content: "gizmo text"})

	// The reply's count is PurgeSession's: measure it on a copy of the same data.
	ref := newHarness(t, nil)
	ref.events("s", "", store.Event{Type: "decision", Category: "decision", Priority: 2, Data: "gizmo one"},
		store.Event{Type: "decision", Category: "decision", Priority: 2, Data: "gizmo uno"})
	rows, err := ref.Deps.Store.PurgeSession("s", ref.Deps.Cfg.ProjectKey)
	if err != nil || rows == 0 {
		t.Fatal(rows, err)
	}
	if out, isErr := h.call("ctx_purge", `{"confirm":true,"session":"s"}`); isErr || out != purgeSummary(rows, "session") {
		t.Fatalf("isErr=%v %q, want %q", isErr, out, purgeSummary(rows, "session"))
	}
	if out, _ := h.call("ctx_purge", `{"confirm":true,"session":"s"}`); out != purgeSummary(0, "session") {
		t.Fatalf("second purge: %q", out)
	}
	out, _ := h.call("ctx_search", `{"queries": ["gizmo"], "sort": "timeline"}`)
	if strings.Contains(out, "gizmo one") || !strings.Contains(out, "gizmo two") || !strings.Contains(out, "gizmo text") {
		t.Fatalf("after session purge:\n%s", out)
	}
}

func TestPurgeProject(t *testing.T) {
	seed := func(h *harness) {
		h.index("notes", store.Chunk{Title: "Alpha", Content: "gizmo text"})
		h.events("s1", "", store.Event{Type: "decision", Category: "decision", Priority: 2, Data: "gizmo one"})
		if err := h.Deps.Store.AddToolStat("srv", 1, h.Deps.Cfg.ProjectKey, "2026-10-21 08:00:00", "ctx_execute", 5, 50); err != nil {
			t.Fatal(err)
		}
	}
	ref := newHarness(t, nil)
	seed(ref)
	a, b, c, err := ref.Deps.Store.PurgeProject(ref.Deps.Cfg.ProjectKey)
	if err != nil || a == 0 || b == 0 || c == 0 {
		t.Fatal(a, b, c, err)
	}

	h := newHarness(t, nil)
	seed(h)
	other := "/other/project"
	if _, err := h.Deps.Store.Index(store.Key{Project: other, Worktree: other}, "notes", []store.Chunk{{Title: "B", Content: "gizmo elsewhere"}}); err != nil {
		t.Fatal(err)
	}
	h.events("s9", other, store.Event{Type: "decision", Category: "decision", Priority: 2, Data: "gizmo foreign"})
	if out, isErr := h.call("ctx_purge", `{"project":true,"confirm":true}`); isErr || out != purgeSummary(a+b+c, "project") {
		t.Fatalf("isErr=%v %q, want %q", isErr, out, purgeSummary(a+b+c, "project"))
	}
	if out, isErr := h.call("ctx_search", `{"queries": ["gizmo"]}`); isErr || out != `No hits in scope "worktree" across 0 source(s).` {
		t.Fatalf("KB not empty: %q", out)
	}
	if n, _ := h.Deps.Store.ChunkCount(other); n != 1 {
		t.Fatalf("other project chunks = %d", n)
	}
	if evs, _ := h.Deps.Store.SessionEvents("s9"); len(evs) != 1 {
		t.Fatalf("other project events = %d", len(evs))
	}
	if out, _ := h.call("ctx_purge", `{"project":true,"confirm":true}`); out != purgeSummary(0, "project") {
		t.Fatalf("second purge: %q", out)
	}
}

// A handle purges that one source; the same label in another worktree stays
// (spec 7a §2).
func TestPurgeHandleKeepsOther(t *testing.T) {
	h := searchHarness(t)
	a, _ := snapPair(h)
	if out, isErr := h.call("ctx_purge", `{"source":"`+a+`","confirm":true}`); isErr || out != purgeSummary(2, "source") {
		t.Fatalf("isErr=%v %q", isErr, out)
	}
	if out, _ := h.call("ctx_search", `{"queries":["SNAPSHOT"],"scope":"project"}`); !strings.Contains(out, "phase=NEW") || strings.Contains(out, "phase=OLD") {
		t.Fatalf("after purge:\n%s", out)
	}
}
