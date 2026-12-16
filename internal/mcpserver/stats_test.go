package mcpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lang315/context-mode-go/internal/executor"
	"github.com/lang315/context-mode-go/internal/store"
)

// recordStats turns stats on for h, as serve does, and returns a reader of
// one tool's row for this server.
func (h *harness) recordStats() func(tool string) store.ToolStat {
	h.t.Helper()
	h.Deps.Stats = &StatsRecorder{ServerID: "srv-test", CCPID: 0, StartedAt: "2026-10-21 08:00:00"}
	return func(tool string) store.ToolStat {
		h.t.Helper()
		if !h.Deps.Stats.Flush(5 * time.Second) { // records are written by a background worker
			h.t.Fatal("stats queue did not drain")
		}
		snap, err := h.Deps.Store.Stats(store.StatsQuery{ServerID: "srv-test", Project: h.Deps.Cfg.ProjectKey})
		if err != nil {
			h.t.Fatal(err)
		}
		for _, ts := range snap.Tools {
			if ts.Tool == tool {
				return ts
			}
		}
		return store.ToolStat{Tool: tool}
	}
}

// args is a JSON object literal for h.call.
func args(kv ...any) string {
	m := map[string]any{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func TestStatsOffRecordsNothing(t *testing.T) {
	h := newHarness(t, nil)
	h.call("ctx_execute", args("language", "shell", "code", "echo hi"))
	snap, err := h.Deps.Store.Stats(store.StatsQuery{Project: h.Deps.Cfg.ProjectKey})
	if err != nil || len(snap.Tools) != 0 || snap.LifetimeSince != "" {
		t.Fatalf("rows recorded with Stats nil: %+v %v", snap, err)
	}
}

// ctx_execute: raw is the run's stdout + stderr bytes (stats spec §1.3), plus
// a JS/TS run's sandbox reads (next test).
func TestStatsExecuteKept(t *testing.T) {
	h := newHarness(t, nil)
	row := h.recordStats()

	small, _ := h.call("ctx_execute", args("language", "shell", "code", "printf abc; printf de >&2"))
	// 5 raw bytes, the 3 stdout bytes returned: 2 kept.
	if got, want := row("ctx_execute"), (store.ToolStat{Tool: "ctx_execute", Calls: 1, BytesReturned: int64(len(small)), BytesKept: 2, Unmeasured: 1}); got != want {
		t.Fatalf("small run: %+v, want %+v", got, want)
	}

	// Over 5 KB with an intent: indexed, and only matching sections come back.
	big, _ := h.call("ctx_execute", args("language", "shell", "code", `head -c 100000 /dev/zero | tr '\0' a`, "intent", "letters"))
	got := row("ctx_execute")
	want := store.ToolStat{Tool: "ctx_execute", Calls: 2, BytesReturned: int64(len(small) + len(big)), BytesKept: 2 + min(int64(100000-len(big)), MaxKeptPerCall), Unmeasured: 2}
	if got != want || len(big) > 10000 {
		t.Fatalf("indexed run: %+v, want %+v (returned %d bytes)", got, want, len(big))
	}

	// An argument error is a call that processed nothing.
	bad, isErr := h.call("ctx_execute", args("language", "cobol", "code", "x"))
	want.Calls, want.BytesReturned = 3, want.BytesReturned+int64(len(bad))
	if got := row("ctx_execute"); !isErr || got != want {
		t.Fatalf("arg error: %+v, want %+v", got, want)
	}
}

// ctx_execute JS/TS: raw also counts what the code read through fs or the
// network, so a file read in the sandbox and summarized is kept out.
func TestStatsExecuteKeptSandboxReads(t *testing.T) {
	h := newHarness(t, nil)
	if !slices.Contains(h.Deps.Exec.Available(), executor.JavaScript) {
		t.Skip("no JS runtime")
	}
	row := h.recordStats()
	h.writeProjectFile("data.txt", strings.Repeat("x", 10240))
	code := `console.log(require("fs").readFileSync("data.txt", "utf8").length)`
	text, isErr := h.call("ctx_execute", args("language", "javascript", "code", code))
	stdout := text
	if isErr || stdout != "10240\n" {
		t.Fatalf("run: %v %q", isErr, text)
	}
	want := store.ToolStat{Tool: "ctx_execute", Calls: 1, BytesReturned: int64(len(text)), BytesKept: int64(10240 + len(stdout) - len(text))}
	if got := row("ctx_execute"); got != want {
		t.Fatalf("%+v, want %+v", got, want)
	}
}

// ctx_execute with file: raw is the file size + stdout + stderr bytes.
func TestStatsExecuteFileKept(t *testing.T) {
	h := newHarness(t, nil)
	row := h.recordStats()
	h.writeProjectFile("data.txt", strings.Repeat("x", 3000))
	code := `printf %s "$(wc -c < "$CTX_FILE" | tr -d ' ')"`
	text, isErr := h.call("ctx_execute", args("file", "data.txt", "language", "shell", "code", code))
	if isErr || text != "3000" {
		t.Fatalf("run: %v %q", isErr, text)
	}
	want := store.ToolStat{Tool: "ctx_execute", Calls: 1, BytesReturned: 4, BytesKept: 3000, Unmeasured: 1}
	if got := row("ctx_execute"); got != want {
		t.Fatalf("%+v, want %+v", got, want)
	}
}

// ctx_execute with file in Python: the counters already count what the code
// read from $CTX_FILE, so the file size is not added again.
func TestStatsExecuteFileMeasured(t *testing.T) {
	h := newHarness(t, nil)
	if !slices.Contains(h.Deps.Exec.Available(), executor.Python) {
		t.Skip("no Python runtime")
	}
	row := h.recordStats()
	h.writeProjectFile("data.txt", strings.Repeat("x", 3000))
	text, isErr := h.call("ctx_execute", args("file", "data.txt", "language", "python", "code", `import os; print(len(open(os.environ["CTX_FILE"]).read()))`))
	if isErr || text != "3000\n" {
		t.Fatalf("run: %v %q", isErr, text)
	}
	want := store.ToolStat{Tool: "ctx_execute", Calls: 1, BytesReturned: 5, BytesKept: 3000}
	if got := row("ctx_execute"); got != want {
		t.Fatalf("%+v, want %+v", got, want)
	}
}

// A blank file is no file: no CTX_FILE, and no directory size in the stats.
func TestExecuteBlankFile(t *testing.T) {
	h := newHarness(t, nil)
	row := h.recordStats()
	h.writeProjectFile("big.txt", strings.Repeat("x", 3000))
	for _, f := range []string{"", "  "} {
		text, isErr := h.call("ctx_execute", args("file", f, "language", "shell", "code", `printf '%s' "${CTX_FILE-unset}"`))
		if isErr || text != "unset" {
			t.Fatalf("file %q: %v %q", f, isErr, text)
		}
	}
	if got := row("ctx_execute"); got.BytesKept != 0 || got.BytesReturned != 10 {
		t.Fatalf("%+v, want 10 returned and nothing kept", got)
	}
}

// ctx_batch: raw is the sum of every command's stdout, plus its stderr when
// it exited non-zero (U:batch.ts).
func TestStatsBatchKept(t *testing.T) {
	h := newHarness(t, nil)
	row := h.recordStats()
	text, isErr := h.call("ctx_batch", args(
		"commands", []string{`head -c 50000 /dev/zero | tr '\0' b`, "printf zw >&2; exit 1"},
		"queries", []string{"letters"}))
	want := store.ToolStat{Tool: "ctx_batch", Calls: 1, BytesReturned: int64(len(text)), BytesKept: min(int64(50000+2-len(text)), MaxKeptPerCall)}
	if got := row("ctx_batch"); isErr || got != want || len(text) > 20000 {
		t.Fatalf("%+v, want %+v (isErr %v, returned %d)", got, want, isErr, len(text))
	}
}

// ctx_index: raw is the fetched body bytes.
func TestStatsFetchKept(t *testing.T) {
	body := strings.Repeat("zebrafish line of text\n", 2000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	h := newHarness(t, nil)
	row := h.recordStats()

	first, isErr := h.call("ctx_index", args("url", srv.URL+"/a", "source", "big"))
	raw := int64(len(strings.TrimSpace(body)))
	want := store.ToolStat{Tool: "ctx_index", Calls: 1, BytesReturned: int64(len(first)), BytesKept: min(raw-int64(len(first)), MaxKeptPerCall)}
	if got := row("ctx_index"); isErr || got != want {
		t.Fatalf("fetch: %+v, want %+v (isErr %v)", got, want, isErr)
	}
}

// ctx_search has no raw size: it only returns bytes. ctx_purge is not recorded.
func TestStatsSearchAndPurgeReturnOnly(t *testing.T) {
	h := newHarness(t, nil)
	row := h.recordStats()
	h.index("notes", store.Chunk{Title: "Alpha", Content: strings.Repeat("gizmo text ", 500)})
	found, _ := h.call("ctx_search", args("queries", []string{"gizmo"}))
	if got, want := row("ctx_search"), (store.ToolStat{Tool: "ctx_search", Calls: 1, BytesReturned: int64(len(found))}); got != want {
		t.Fatalf("search: %+v, want %+v", got, want)
	}
	// ctx_purge is not recorded: a purge must not leave a fresh row behind.
	h.call("ctx_purge", `{}`)
	if got, want := row("ctx_purge"), (store.ToolStat{Tool: "ctx_purge"}); got != want {
		t.Fatalf("purge: %+v, want no row", got)
	}
}
