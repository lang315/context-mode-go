package mcpserver

// Golden parity test for ctx_search and ctx_purge on the v2 surface
// (upstream surface spec §4, 2b plan Task 8). v2-search.json is written by
// tools/golden-gen/gen-v2.mjs (search set) from the v2.2.7 handlers, one
// fresh DB per case with its setup sources stored in session "gen" (default:
// one source "docs"). Allowed differences are V2-KNOWN-DIFFS.md rows, held in
// v2SearchKnown; a row that no longer applies fails the test.

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/lang315/context-mode-go/internal/compact"
	"github.com/lang315/context-mode-go/internal/store"
)

// v2SearchKnown maps a case to the text cut from v2's reply before comparing.
var v2SearchKnown = map[string]string{
	"q-unknown-empty": "\nctx_index stores one: ctx_index({content:\"...\", source:\"nope\"}).", // unknown-no-sources
}

func TestGoldenV2Search(t *testing.T) {
	b, err := os.ReadFile("../../testdata/golden/v2-search.json")
	if err != nil {
		t.Fatal(err)
	}
	type entry struct{ Source, Content, Session string }
	var g struct {
		Upstream string
		Cases    []struct {
			ID, Tool string
			Input    json.RawMessage
			Text     string
			IsError  bool
			Setup    *[]entry
		}
	}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if g.Upstream != "v2.2.7" || len(g.Cases) != 19 {
		t.Fatalf("v2-search.json: upstream %q, %d cases", g.Upstream, len(g.Cases))
	}
	doc, err := os.ReadFile("../../testdata/golden/V2-KNOWN-DIFFS.md")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range g.Cases {
		var text string
		var isErr bool
		if c.Tool == "hook" {
			var a struct {
				intent, handle string
				bytes          int
			}
			var raw []json.RawMessage
			if err := json.Unmarshal(c.Input, &raw); err != nil || len(raw) != 3 {
				t.Fatalf("%s: input %s", c.ID, c.Input)
			}
			json.Unmarshal(raw[0], &a.intent)
			json.Unmarshal(raw[1], &a.handle)
			json.Unmarshal(raw[2], &a.bytes)
			text = compact.HandleLine(a.intent, a.handle, a.bytes)
		} else {
			h := newHarness(t, nil)
			h.Deps.Session = func() string { return "gen" }
			setup := []entry{{Source: "docs", Content: "alpha beta\n"}}
			if c.Setup != nil {
				setup = *c.Setup
			}
			for _, e := range setup {
				if e.Session == "" {
					e.Session = "gen"
				}
				k := store.Key{Project: h.Deps.Cfg.ProjectKey, Worktree: h.Deps.Cfg.Worktree, Session: e.Session}
				// v2 stores a text without its final newline.
				if _, err := h.Deps.Store.Index(k, e.Source, store.ChunkSpans(strings.TrimSuffix(e.Content, "\n"), 4096)); err != nil {
					t.Fatal(err)
				}
			}
			text, isErr = h.call(c.Tool, string(c.Input))
			text = strings.ReplaceAll(text, h.Project, "<PROJ>")
		}
		want := c.Text
		if cut, ok := v2SearchKnown[c.ID]; ok {
			seen[c.ID] = true
			if !strings.Contains(string(doc), "`"+c.ID+"`") {
				t.Errorf("%s: no row in V2-KNOWN-DIFFS.md", c.ID)
			}
			if text == want && isErr == c.IsError {
				t.Errorf("%s: now matches v2; drop it from V2-KNOWN-DIFFS.md and v2SearchKnown", c.ID)
				continue
			}
			if !strings.Contains(want, cut) {
				t.Errorf("%s: %q not in v2's text; the row is stale", c.ID, cut)
			}
			want = strings.Replace(want, cut, "", 1)
		}
		if text != want || isErr != c.IsError {
			t.Errorf("%s %s %s: isError=%v want %v\n got %q\nwant %q", c.ID, c.Tool, c.Input, isErr, c.IsError, text, want)
		}
	}
	if len(seen) != len(v2SearchKnown) {
		t.Errorf("%d of %d known diffs seen", len(seen), len(v2SearchKnown))
	}
}
