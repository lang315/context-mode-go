package mcpserver

// Golden parity test for ctx_index path and content and for ctx_execute's
// file roots (upstream index spec §7, plan Task 7). v2-index.json is written
// by tools/golden-gen/gen-v2.mjs (index set) from the v2.2.7 handlers, one
// fresh DB per case, over the fixture tree its "fixtures" array lists. The
// harness client declares roots with an empty list, so an outside path asks
// once and then gets OUTSIDE_ROOT. Allowed differences are V2-KNOWN-DIFFS.md
// rows, held in v2IndexKnown; a row that no longer applies fails the test.

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// v2IndexKnown maps a case to the text cut from v2's reply before comparing.
var v2IndexKnown = map[string]string{}

// v2Fixture is one entry of v2-index.json's fixtures array.
type v2Fixture struct {
	Path string
	Text *string
	B64  string
	Dir  bool
	Link string
}

// writeFixtures recreates the fixture tree under root, in order.
func writeFixtures(t *testing.T, root string, fs []v2Fixture) {
	t.Helper()
	for _, f := range fs {
		p := filepath.Join(root, f.Path)
		dir := p
		if !f.Dir {
			dir = filepath.Dir(p)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		switch {
		case f.Dir:
		case f.Link != "":
			err = os.Symlink(f.Link, p)
		case f.B64 != "":
			var b []byte
			if b, err = base64.StdEncoding.DecodeString(f.B64); err == nil {
				err = os.WriteFile(p, b, 0o644)
			}
		case f.Text != nil:
			err = os.WriteFile(p, []byte(*f.Text), 0o644)
		default:
			t.Fatalf("fixture %s has no kind", f.Path)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestGoldenV2Index(t *testing.T) {
	b, err := os.ReadFile("../../testdata/golden/v2-index.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Upstream string
		Fixtures []v2Fixture
		Cases    []struct {
			ID, Tool string
			Input    json.RawMessage
			Text     string
			IsError  bool
		}
	}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if g.Upstream != "v2.2.7" || len(g.Cases) != 19 || len(g.Fixtures) == 0 {
		t.Fatalf("v2-index.json: upstream %q, %d cases, %d fixtures", g.Upstream, len(g.Cases), len(g.Fixtures))
	}
	doc, err := os.ReadFile("../../testdata/golden/V2-KNOWN-DIFFS.md")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range g.Cases {
		h := newHarness(t, nil)
		h.Deps.Session = func() string { return "gen" }
		writeFixtures(t, h.Project, g.Fixtures)
		text, isErr := h.call(c.Tool, string(c.Input))
		if real, err := filepath.EvalSymlinks(h.Project); err == nil && real != h.Project {
			text = strings.ReplaceAll(text, real, "<PROJ>")
		}
		text = strings.ReplaceAll(text, h.Project, "<PROJ>")
		want := c.Text
		if cut, ok := v2IndexKnown[c.ID]; ok {
			seen[c.ID] = true
			if !strings.Contains(string(doc), "`"+c.ID+"`") {
				t.Errorf("%s: no row in V2-KNOWN-DIFFS.md", c.ID)
			}
			if text == want && isErr == c.IsError {
				t.Errorf("%s: now matches v2; drop it from V2-KNOWN-DIFFS.md and v2IndexKnown", c.ID)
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
	if len(seen) != len(v2IndexKnown) {
		t.Errorf("%d of %d known diffs seen", len(seen), len(v2IndexKnown))
	}
}
