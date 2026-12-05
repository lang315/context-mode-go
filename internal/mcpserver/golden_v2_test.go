package mcpserver

// Golden parity test for the v2 tool surface (upstream surface spec §4).
// v2-tools.json is written by tools/golden-gen/gen-v2.mjs from the v2.2.7
// handlers, one fresh DB per case. This test replays each case on a fresh
// harness with the same normalization and compares the text. Allowed
// differences are the rows of testdata/golden/V2-KNOWN-DIFFS.md, held in
// v2Known below; a row that no longer applies fails the test.

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// v2Diff is one V2-KNOWN-DIFFS.md row. With from set, from is replaced by to
// in v2's text before comparing. With unitTest set, the case is not compared:
// it differs through chunking, and the named unit test pins cmgo's reply.
type v2Diff struct {
	from, to string
	unitTest string
}

var v2Known = map[string]v2Diff{
	"b-footer": {from: `source:"ctx_batch:1:1"`, to: `source:"ctx_batch:1"`}, // batch-label
	"b-exit":   {unitTest: "TestBatchReplies"},                               // batch-exit-chunks
}

var v2Pid = regexp.MustCompile(`pid \d+`)

func TestGoldenV2(t *testing.T) {
	b, err := os.ReadFile("../../testdata/golden/v2-tools.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Upstream string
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
	if g.Upstream != "v2.2.7" || len(g.Cases) != 24 {
		t.Fatalf("v2-tools.json: upstream %q, %d cases", g.Upstream, len(g.Cases))
	}
	doc, err := os.ReadFile("../../testdata/golden/V2-KNOWN-DIFFS.md")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range g.Cases {
		h := newHarness(t, nil)
		text, isErr := h.call(c.Tool, string(c.Input))
		if m := v2Pid.FindString(text); m != "" && c.ID == "x-bg" {
			if pid, err := strconv.Atoi(strings.TrimPrefix(m, "pid ")); err == nil {
				_ = syscall.Kill(-pid, syscall.SIGKILL)
			}
		}
		text = v2Pid.ReplaceAllString(strings.ReplaceAll(text, h.Project, "<PROJ>"), "pid <PID>")
		want := c.Text
		if d, ok := v2Known[c.ID]; ok {
			seen[c.ID] = true
			if !strings.Contains(string(doc), "`"+c.ID+"`") {
				t.Errorf("%s: no row in V2-KNOWN-DIFFS.md", c.ID)
			}
			if text == want && isErr == c.IsError {
				t.Errorf("%s: now matches v2; drop it from V2-KNOWN-DIFFS.md and v2Known", c.ID)
				continue
			}
			if d.unitTest != "" {
				t.Logf("%s: differs through chunking, covered by %s", c.ID, d.unitTest)
				continue
			}
			if !strings.Contains(want, d.from) {
				t.Errorf("%s: %q not in v2's text; the row is stale", c.ID, d.from)
			}
			want = strings.ReplaceAll(want, d.from, d.to)
		}
		if text != want || isErr != c.IsError {
			t.Errorf("%s %s %s: isError=%v want %v\n got %q\nwant %q", c.ID, c.Tool, c.Input, isErr, c.IsError, text, want)
		}
	}
	if len(seen) != len(v2Known) {
		t.Errorf("%d of %d known diffs seen", len(seen), len(v2Known))
	}
}
