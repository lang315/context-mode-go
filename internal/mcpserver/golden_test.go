package mcpserver

// Golden parity test for ctx_search output (spec §5.2). tools.json is
// written by tools/golden-gen/gen.mjs from the TS server; this test replays
// the same calls, in order, against one harness per session and compares the
// masked text. Differences are listed by step ID in
// testdata/golden/KNOWN-DIFFS.md and in goldenToolKnown below. The TS
// ctx_batch_execute steps are gone from the tool surface (upstream surface
// spec §2.1): they only seed the index, as the old handler did, so the search
// steps after them still see the same sources.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/lang315/context-mode-go/internal/executor"
	"github.com/lang315/context-mode-go/internal/store"
)

type goldenToolStep struct {
	ID      string
	Session int
	Tool    string
	Args    json.RawMessage
	IsError bool
	Text    string
}

// goldenPin pins the current Go output of a step listed in KNOWN-DIFFS.md:
// goText maps the masked TS text to the masked Go text.
type goldenPin struct {
	reason  string
	isError bool
	goText  func(ts string) string
}

// goldenToolKnown: step ID → pinned Go output for KNOWN-DIFFS.md bug entries.
// t11 is the spec §3.2 timeline difference; t18 is the strict ctx_search schema.
var goldenToolKnown = map[string]goldenPin{
	"t18": {
		reason:  "upstream surface spec §2.1 (S3): the strict schema refuses the legacy query field",
		isError: true,
		goText:  func(string) string { return searchLegacy },
	},
	"t11": {
		reason: "spec §3.2: timeline keeps the newest match, TS the best ranked; all chunks share one indexed_at, so the later chunk wins",
		goText: func(string) string {
			return "## deploy\n\n--- [current-session | <DATE> | batch:changelog,oversized] ---\n### Incident Report > Raw notes\n\n…api subnet and database subnet, no packet loss seen. Checking database logs: too many connections errors, thousands per second. Checking max_connections: two thousand, unchanged since last quarter. Counting connections per api node: around one hundred twenty, expected ten. Looking at this morning's deploy: pool construction moved into the handler constructor, so every handler builds its own pool. Twelve handlers per node times sixty nodes times ten connections is seven thousand two hundred, well above two thousand. Decision: roll back half the fleet to confirm. Rolled back nodes recover in two…\n\n⚠ search call #4/8 in this window. Results limited to 1/query. 4 call(s) remaining before block. Batch queries: ctx_search(queries: [\"q1\",\"q2\",\"q3\"]) or use ctx_batch_execute."
		},
	},
}

func TestGoldenTools(t *testing.T) {
	b, err := os.ReadFile("../../testdata/golden/tools.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		TSCommit string
		Masks    []struct{ Re, To string }
		Steps    []goldenToolStep
	}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if g.TSCommit != "a5e6dd31" || len(g.Steps) == 0 {
		t.Fatalf("tools.json: commit %q, %d steps", g.TSCommit, len(g.Steps))
	}
	mask := func(s string) string {
		for _, m := range g.Masks {
			s = regexp.MustCompile(m.Re).ReplaceAllString(s, m.To)
		}
		return s
	}

	var h *harness
	session := 0
	for _, st := range g.Steps {
		if st.Session != session { // fresh server, store and flood guard
			session = st.Session
			h = newHarness(t, nil)
			if err := os.CopyFS(filepath.Join(h.Project, "corpus"), os.DirFS("../../testdata/corpus")); err != nil {
				t.Fatal(err)
			}
		}
		if st.Tool == "ctx_batch_execute" {
			seedOldBatch(t, h, st.Args)
			continue
		}
		text, isErr := h.call(st.Tool, string(st.Args))
		text = mask(text)
		wantText, wantErr := st.Text, st.IsError
		if pin, ok := goldenToolKnown[st.ID]; ok {
			t.Logf("%s: known diff, Go output pinned (%s)", st.ID, pin.reason)
			if text == st.Text && isErr == st.IsError {
				t.Errorf("%s: now matches TS; drop it from KNOWN-DIFFS.md and goldenToolKnown", st.ID)
			}
			wantText, wantErr = pin.goText(st.Text), pin.isError
		}
		if text != wantText || isErr != wantErr {
			t.Errorf("%s %s %s: isError=%v want %v\n%s", st.ID, st.Tool, st.Args, isErr, wantErr, lineDiff(text, wantText))
		}
	}
}

// lineDiff shows the first differing line with a little context.
func lineDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < max(len(g), len(w)); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl || i >= len(g) || i >= len(w) {
			return "first diff at line " + itoa(i+1) + ":\n got: " + quoteClip(gl) + "\nwant: " + quoteClip(wl)
		}
	}
	return "(texts equal)"
}

func quoteClip(s string) string {
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	b, _ := json.Marshal(s)
	return string(b)
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// seedOldBatch indexes a TS ctx_batch_execute step as the old handler did
// (S:3778-3892): each command's section, joined, chunked as Markdown, under
// the label "batch:<labels>".
func seedOldBatch(t *testing.T, h *harness, raw json.RawMessage) {
	t.Helper()
	var a struct{ Commands json.RawMessage }
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(a.Commands, &list); err != nil { // TS also took the array as a JSON string
		var js string
		if json.Unmarshal(a.Commands, &js) != nil || json.Unmarshal([]byte(js), &list) != nil {
			t.Fatal(err)
		}
	}
	type command struct{ Label, Command string }
	cmds := make([]command, len(list))
	for i, m := range list {
		if err := json.Unmarshal(m, &cmds[i].Command); err == nil { // a bare string, as TS coerceCommandsArray took it
			cmds[i].Label = "cmd_" + strconv.Itoa(i+1)
		} else if err := json.Unmarshal(m, &cmds[i]); err != nil {
			t.Fatal(err)
		}
	}
	outputs := make([]string, len(cmds))
	labels := make([]string, len(cmds))
	for i, c := range cmds {
		r, err := h.Deps.Exec.Run(context.Background(), executor.Request{Language: executor.Shell, Code: c.Command})
		if err != nil {
			t.Fatal(err)
		}
		out := r.Stdout
		if r.Stderr != "" {
			sep := "\n"
			if out == "" || strings.HasSuffix(out, "\n") {
				sep = ""
			}
			out += sep + r.Stderr
		}
		if out == "" {
			out = "(no output)"
		}
		echo := strings.Join(strings.Fields(c.Command), " ")
		if jsLen(echo) > 500 {
			echo = oldJSPrefix(echo, 500) + "…"
		}
		outputs[i] = "# " + c.Label + "\n\n$ " + echo + "\n\n" + out + "\n"
		labels[i] = c.Label
	}
	source := "batch:" + oldJSPrefix(strings.Join(labels, ","), 80)
	if _, err := h.Deps.Store.Index(h.Deps.Cfg.ProjectKey, source, store.ChunkMarkdown(strings.Join(outputs, "\n"), store.ChunkMaxBytes)); err != nil {
		t.Fatal(err)
	}
}

// oldJSPrefix is JS s.slice(0, n) in UTF-16 code units.
func oldJSPrefix(s string, n int) string {
	units := 0
	for i, r := range s {
		if units += jsLen(string(r)); units > n {
			return s[:i]
		}
	}
	return s
}
