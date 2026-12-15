package routing

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lang315/context-mode-go/internal/hookio"
	"github.com/lang315/context-mode-go/internal/security"
)

// goldenCase is one case of ../../testdata/golden/hooks-pretooluse.json,
// written by tools/golden-gen/gen-hooks.mjs from TS routePreToolUse +
// formatDecision, each case in a fresh node process. output is the exact
// stdout of the TS hook, or null when it writes nothing. Tool names are
// already cmgo's; <BASE> stands for the generator's temp dir.
type goldenCase struct {
	I          int             `json:"i"`
	Tool       string          `json:"tool"`
	Input      json.RawMessage `json:"input"`
	ProjectDir string          `json:"projectDir"` // "<proj>" or ""
	SessionID  string          `json:"sessionId"`
	Subagent   bool            `json:"subagent"`
	Output     *string         `json:"output"`
}

// renames maps the TS tool names in golden output to the v2 names cmgo uses
// (upstream surface spec §2.6). Each pair must occur in at least one golden
// output, or it is stale.
var renames = [][2]string{
	{"ctx_fetch_and_index(url: ", "ctx_index(url: "},
	{"ctx_fetch_and_index(url, source)", "ctx_index(url, source)"},
	{"ctx_batch_execute(commands, queries)", "ctx_batch(commands, queries)"},
}

// renamed applies renames to s and marks the pairs it used.
func renamed(s string, used map[int]bool) string {
	for i, r := range renames {
		if strings.Contains(s, r[0]) {
			used[i] = true
			s = strings.ReplaceAll(s, r[0], r[1])
		}
	}
	return s
}

// checkRenamesUsed fails for a rename pair no golden output contained.
func checkRenamesUsed(t *testing.T, used map[int]bool) {
	t.Helper()
	for i, r := range renames {
		if !used[i] {
			t.Errorf("rename %q -> %q matches no golden output; drop it", r[0], r[1])
		}
	}
}

// knownDiff is a case where cmgo differs from TS on purpose, one row of
// testdata/golden/HOOKS-KNOWN-DIFFS.md. want is the cmgo output ("" for none).
type knownDiff struct{ reason, want string }

func knownDiffs() map[int]knownDiff {
	const ctxMatcher = "spec §2.3: the TS tool names ctx_execute, ctx_execute_file and ctx_batch_execute never reach cmgo; its own ctx_execute and ctx_batch get an ask from the hook (ask spec §1), deny stays in cmgo serve"
	const tips = "upstream surface spec §2.6 (D2): the Read, Grep and Bash tips are dropped"
	const agentBlock = "upstream surface spec §2.6 (D3): no routing block is appended to Agent prompts"
	return map[int]knownDiff{
		25: {ctxMatcher, ""},
		26: {ctxMatcher, ""},
		28: {ctxMatcher, ""},
		29: {ctxMatcher, ""},
		30: {ctxMatcher, ""},
		31: {"spec §2.3: external-MCP guidance dropped (the TS mcp__ matcher never fires, R1 P11)", ""},
		4:  {tips, ""},
		17: {tips, ""},
		18: {tips, ""}, // the large-file Read guidance too
		19: {tips, ""},
		20: {tips, ""},
		36: {tips, ""},
		22: {agentBlock, ""},
		23: {agentBlock, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"prompt":"do Y","subagent_type":"general-purpose"}}}` + "\n"},
	}
}

func TestGoldenPreToolUse(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "hooks-pretooluse.json"))
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	raw = []byte(strings.ReplaceAll(string(raw), "<BASE>", base))
	var g struct {
		TSCommit string       `json:"tsCommit"`
		Cases    []goldenCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if g.TSCommit != "a5e6dd31" {
		t.Fatalf("hooks-pretooluse.json: commit %q", g.TSCommit)
	}
	cases := g.Cases

	// The state gen-hooks.mjs sets up: two files around the 50,000-byte
	// Read threshold, project rules, an empty home, a live MCP sentinel.
	write := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	proj := filepath.Join(base, "proj")
	write(filepath.Join(proj, ".claude", "settings.json"),
		`{"permissions":{"deny":["Bash(sudo *)","Read(**/.env)"],"ask":["Bash(git push:*)"],"allow":["Bash(curl:*)"]}}`)
	write(filepath.Join(base, "big.txt"), strings.Repeat("x", 50001))
	write(filepath.Join(base, "small.txt"), strings.Repeat("x", 50000))
	home := filepath.Join(base, "home")
	run := filepath.Join(base, "run")
	remove, err := WriteSentinel(run, os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer remove()

	diffs := knownDiffs()
	seen := map[int]bool{}
	used := map[int]bool{}
	for _, c := range cases { // in order: session s1's guidance markers carry over
		in, err := hookio.ParseObject(c.Input)
		if err != nil {
			t.Fatal(err)
		}
		pd := ""
		if c.ProjectDir == "<proj>" {
			pd = proj
		}
		d := Deps{
			ProjectDir: pd,
			SessionID:  c.SessionID,
			RunDir:     run,
			Policy:     security.NewPolicy(pd, home),
			Getenv:     func(string) string { return "" },
			MCPReady:   func() bool { return MCPReady(run) },
		}
		got := string(Format(Route(c.Tool, in, c.Subagent, d)))
		ts := ""
		if c.Output != nil {
			ts = renamed(*c.Output, used)
		}
		if kd, ok := diffs[c.I]; ok {
			seen[c.I] = true
			if got == ts {
				t.Errorf("case %d (%s): listed difference is gone (%s)", c.I, c.Tool, kd.reason)
			} else if got != kd.want {
				t.Errorf("case %d (%s):\n got %q\nwant %q", c.I, c.Tool, got, kd.want)
			}
			continue
		}
		if got != ts {
			t.Errorf("case %d (%s %s):\n got %q\nwant %q", c.I, c.Tool, c.Input, got, ts)
		}
	}
	if len(cases) != 37 || len(seen) != len(diffs) {
		t.Errorf("%d cases, %d of %d known diffs seen", len(cases), len(seen), len(diffs))
	}
	checkRenamesUsed(t, used)
}

// droppedTexts are hooks-strings.json texts cmgo no longer emits: the Read
// and Grep tips (upstream surface spec §2.6, D2), rows strings:<key> of HOOKS-KNOWN-DIFFS.
var droppedTexts = map[string]bool{"guidance-read": true, "guidance-grep": true}

// TestGoldenStrings checks the redirect texts in
// ../../testdata/golden/hooks-strings.json, taken from TS routePreToolUse
// decisions with the mcp__cmgo__ namer, after the rename table. The routing
// blocks there are no longer compared: SessionStart prints one line and Agent
// gets no block (upstream surface spec §2.6).
func TestGoldenStrings(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "hooks-strings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		TSCommit string            `json:"tsCommit"`
		Texts    map[string]string `json:"texts"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if g.TSCommit != "a5e6dd31" {
		t.Fatalf("hooks-strings.json: commit %q", g.TSCommit)
	}
	got := map[string]string{
		"guidance-bash":              bashGuidance,
		"deny-curl-wget":             curlMessage,
		"deny-inline-http":           inlineMessage,
		"deny-build-gradlew-example": buildMessage("./gradlew build"),
		"deny-webfetch-example":      webFetchMessage("https://example.com/a"),
	}
	for k := range droppedTexts {
		if _, ok := g.Texts[k]; !ok {
			t.Errorf("dropped text %s is not in hooks-strings.json; drop it from droppedTexts", k)
		}
	}
	if len(g.Texts) != len(got)+len(droppedTexts) {
		t.Errorf("hooks-strings.json has %d texts, want %d", len(g.Texts), len(got)+len(droppedTexts))
	}
	used := map[int]bool{}
	for name, want := range g.Texts {
		if droppedTexts[name] {
			continue
		}
		if want = renamed(want, used); got[name] != want {
			t.Errorf("%s:\ngot  %q\nwant %q", name, got[name], want)
		}
	}
	checkRenamesUsed(t, used)
}
