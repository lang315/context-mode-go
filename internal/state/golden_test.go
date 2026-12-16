package state

// Golden parity test for the state block (PR 4 spec §9). v2-state.json is
// written by tools/golden-gen/gen-v2.mjs (set "state") from v2.2.7's
// renderState. Each case's v2 journal rows are mapped to cmgo events and
// sources and rendered with v2's more: tail, so line lengths and the budget
// match v2 byte for byte. Allowed differences are the state: rows of
// testdata/golden/V2-KNOWN-DIFFS.md, held in v2StateKnown; a row that no
// longer applies fails the test.

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// v2MoreTail is v2's more: tail; cmgo's adds source:"session-events".
const v2MoreTail = `, scope:"session"`

// v2StateKnown maps a case to literal rewrites of v2's text (from, to pairs).
var v2StateKnown = map[string][][2]string{
	"formats": {
		{"error #6 Bash: Bash:npm test", "error #6: Bash:npm test"}, // state:error-line
		{"indexed docs-a", "source s2: docs-a"},                     // state:source-line
	},
}

type v2Row struct {
	Seq                   int64
	Kind, Key, Path, Body string
	Tool                  string
	Ok                    *int
}

// v2BulkRow is the generator's bulk formula (gen-v2.mjs, set "state").
func v2BulkRow(i int64) v2Row {
	switch i % 4 {
	case 0:
		return v2Row{Seq: i, Kind: "prompt", Body: fmt.Sprintf("request number %d about module %d", i, i%37)}
	case 1:
		return v2Row{Seq: i, Kind: "edit", Path: fmt.Sprintf("internal/pkg%d/file%d.go", i%23, i%41)}
	case 2:
		key := fmt.Sprintf("Which option for item %d?", i%19)
		return v2Row{Seq: i, Kind: "decision", Key: key, Body: fmt.Sprintf("Q: %s → A: choice %d", key, i%5)}
	default:
		return v2Row{Seq: i, Kind: "edit", Path: fmt.Sprintf("cmd/tool%d/main.go", i%7)}
	}
}

func v2Input(t *testing.T, id string, rows []v2Row) Input {
	in := Input{Session: "s1"}
	for _, r := range rows {
		switch {
		case r.Kind == "prompt":
			in.Events = append(in.Events, Event{ID: r.Seq, Type: "user_prompt", Data: r.Body})
		case r.Kind == "edit":
			in.Events = append(in.Events, Event{ID: r.Seq, Type: "file_edit", Data: r.Path})
		case r.Kind == "decision":
			in.Events = append(in.Events, Event{ID: r.Seq, Type: "decision_question", Data: r.Body})
		case r.Kind == "cmd" && r.Ok != nil && *r.Ok == 0, r.Kind == "toolerr":
			in.Events = append(in.Events, Event{ID: r.Seq, Type: "error_tool", Data: r.Key})
		case r.Kind == "index":
			in.Sources = append(in.Sources, Source{ID: r.Seq, Label: r.Key})
			continue
		default:
			t.Fatalf("%s: row kind %q has no mapping", id, r.Kind)
		}
		in.Upto = max(in.Upto, r.Seq)
	}
	return in
}

func TestGoldenV2State(t *testing.T) {
	b, err := os.ReadFile("../../testdata/golden/v2-state.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Upstream string
		Cases    []struct {
			ID              string
			Rows            []v2Row
			Bulk            int64
			Plain, Prefixed string
		}
	}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if g.Upstream != "v2.2.7" || len(g.Cases) != 10 {
		t.Fatalf("v2-state.json: upstream %q, %d cases", g.Upstream, len(g.Cases))
	}
	doc, err := os.ReadFile("../../testdata/golden/V2-KNOWN-DIFFS.md")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, c := range g.Cases {
		rows := c.Rows
		for i := int64(1); i <= c.Bulk; i++ {
			rows = append(rows, v2BulkRow(i))
		}
		in := v2Input(t, c.ID, rows)
		for _, v := range []struct{ prefix, want string }{{"", c.Plain}, {"mcp__cmgo__", c.Prefixed}} {
			want := v.want
			if rw, ok := v2StateKnown[c.ID]; ok {
				if !strings.Contains(string(doc), "`"+c.ID+"`") {
					t.Errorf("%s: no row in V2-KNOWN-DIFFS.md", c.ID)
				}
				for _, p := range rw {
					if !strings.Contains(want, p[0]) {
						t.Errorf("%s: known row %q no longer applies; drop it from V2-KNOWN-DIFFS.md and v2StateKnown", c.ID, p[0])
					}
					want = strings.Replace(want, p[0], p[1], 1)
				}
				seen++
			}
			if got := Render(in, v.prefix, v2MoreTail); got != want {
				t.Errorf("%s prefix %q:\ngot\n%s\nwant\n%s", c.ID, v.prefix, got, want)
			}
		}
	}
	if seen != 2*len(v2StateKnown) {
		t.Errorf("%d of %d known cases seen", seen/2, len(v2StateKnown))
	}
}
