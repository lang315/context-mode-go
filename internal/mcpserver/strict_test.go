package mcpserver

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lang315/context-mode-go/internal/executor"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// testExecSpec has the field list of Task 4's executeSpec.
var testExecSpec = toolSpec{
	Name: "ctx_execute",
	Desc: "Example: `ctx_execute({language:\"shell\",code:\"git log --oneline -5\"})`. Required: language, code.\nRuns code.",
	Fields: []field{
		{Name: "language", Kind: kindString, Required: true, Enum: languageNames()},
		{Name: "code", Kind: kindString, Required: true, MinLen: 1},
		{Name: "file", Kind: kindString},
		{Name: "intent", Kind: kindString},
		{Name: "timeoutMs", Kind: kindInt, Gt0: true, Max: 600000},
		{Name: "background", Kind: kindBool},
		{Name: "summary", Kind: kindBool},
	},
}

func languageNames() []string {
	out := make([]string, len(executor.Languages))
	for i, l := range executor.Languages {
		out[i] = string(l)
	}
	return out
}

const execExample = `ctx_execute({language:"shell",code:"git log --oneline -5"})`

func TestCheckLines(t *testing.T) {
	E := execExample
	for _, c := range []struct{ raw, want string }{
		{`{"language":"shell","code":"x","foo":1}`, `ctx_execute: Unknown field "foo". Fix: use "queries". Correct call: ` + E},
		{`{"code":"echo hi"}`, `ctx_execute: language: missing. Correct call: ctx_execute({language:"shell",code:"echo hi"})`},
		{`{}`, `ctx_execute: language: missing; code: missing. Correct call: ` + E},
		{`{"language":"shell","code":"x","timeoutMs":0}`, `ctx_execute: timeoutMs: Too small: expected number to be >0. Correct call: ` + E},
		{`{"language":"shell","code":"x","timeoutMs":700000}`, `ctx_execute: timeoutMs: Too big: expected number to be <=600000. Correct call: ` + E},
		{`{"language":"shell","code":"x","timeoutMs":"5"}`, `ctx_execute: timeoutMs: Invalid input: expected number, received string. Correct call: ` + E},
		{`{"language":"shell","code":"x","timeoutMs":1.5}`, `ctx_execute: timeoutMs: Invalid input: expected int, received number. Correct call: ` + E},
		{`{"language":"shell","code":""}`, `ctx_execute: code: Too small: expected string to have >=1 characters. Correct call: ` + E},
		{`[]`, `ctx_execute: Invalid input: expected object, received array. Correct call: ` + E},
		{`{"language":"shell","code":"x","background":"yes"}`, `ctx_execute: background: Invalid input: expected boolean, received string. Correct call: ` + E},
		{`{"language":"bash","code":"x"}`, `ctx_execute: language: Invalid option: expected one of "javascript"|"typescript"|"python"|"shell"|"ruby"|"go"|"rust"|"php"|"perl"|"r"|"elixir"|"csharp". Correct call: ` + E},
	} {
		if _, got := testExecSpec.check(json.RawMessage(c.raw)); got != c.want {
			t.Errorf("check(%s)\n got %q\nwant %q", c.raw, got, c.want)
		}
	}
}

func TestCheckNull(t *testing.T) {
	_, got := testExecSpec.check(json.RawMessage(`{"language":"shell","code":"x","intent":null}`))
	want := `ctx_execute: intent: Invalid input: expected string, received null. Correct call: ` + execExample
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestCheckEnumAndList(t *testing.T) {
	spec := toolSpec{
		Name: "t",
		Desc: "Example: `t({queries:[\"a\"]})`. Required: queries.",
		Fields: []field{
			{Name: "queries", Kind: kindStrings, Required: true, MinLen: 1, ItemMin: 1},
			{Name: "sort", Kind: kindString, Enum: []string{"relevance", "timeline"}},
		},
	}
	ex := `t({queries:["a"]})`
	for _, c := range []struct{ raw, want string }{
		{`{"queries":[],"sort":"x"}`, `t: queries: Too small: expected array to have >=1 items; sort: Invalid option: expected one of "relevance"|"timeline". Correct call: ` + ex},
		{`{"queries":[""]}`, `t: queries.0: Too small: expected string to have >=1 characters. Correct call: ` + ex},
		{`{"queries":["a",3]}`, `t: queries.1: Invalid input: expected string, received number. Correct call: ` + ex},
	} {
		if _, got := spec.check(json.RawMessage(c.raw)); got != c.want {
			t.Errorf("check(%s)\n got %q\nwant %q", c.raw, got, c.want)
		}
	}
}

func TestCheckValid(t *testing.T) {
	a, line := testExecSpec.check(json.RawMessage(`{"language":"shell","code":"echo","intent":"i","timeoutMs":5,"background":true}`))
	if line != "" {
		t.Fatalf("line = %q", line)
	}
	want := Args{"language": "shell", "code": "echo", "intent": "i", "timeoutMs": int64(5), "background": true}
	if !reflect.DeepEqual(a, want) {
		t.Errorf("args = %#v, want %#v", a, want)
	}
	if _, line := testExecSpec.check(nil); line != `ctx_execute: language: missing; code: missing. Correct call: `+execExample {
		t.Errorf("empty raw: %q", line)
	}
}

func TestCorrectedCallCap(t *testing.T) {
	raw, _ := json.Marshal(map[string]string{"code": strings.Repeat("x", 400)})
	_, got := testExecSpec.check(raw)
	if want := `ctx_execute: language: missing. Correct call: ` + execExample; got != want {
		t.Errorf("got %q", got)
	}
}

func TestReplyCap(t *testing.T) {
	text := func(r *mcp.CallToolResult) string { return r.Content[0].(*mcp.TextContent).Text }
	if got := capBytes(strings.Repeat("a", 16383)+"é", outputCap); len(got) != 16383 {
		t.Errorf("multibyte cut: len %d, want 16383", len(got))
	}
	got := text(reply(strings.Repeat("\xff", 20000), false))
	if !utf8.ValidString(got) || len(got) > outputCap {
		t.Errorf("invalid bytes: valid %v, len %d", utf8.ValidString(got), len(got))
	}
	if got := text(reply("short é", true)); got != "short é" {
		t.Errorf("under cap changed: %q", got)
	}
	if r := reply("x", true); !r.IsError {
		t.Error("isError lost")
	}
}

func TestInputSchema(t *testing.T) {
	var s map[string]any
	if err := json.Unmarshal(testExecSpec.inputSchema(), &s); err != nil {
		t.Fatal(err)
	}
	if s["type"] != "object" || s["additionalProperties"] != false {
		t.Errorf("schema = %v", s)
	}
	if !reflect.DeepEqual(s["required"], []any{"language", "code"}) {
		t.Errorf("required = %v", s["required"])
	}
	tm := s["properties"].(map[string]any)["timeoutMs"].(map[string]any)
	if tm["type"] != "integer" || tm["exclusiveMinimum"] != float64(0) || tm["maximum"] != float64(600000) {
		t.Errorf("timeoutMs = %v", tm)
	}
	lang := s["properties"].(map[string]any)["language"].(map[string]any)
	if len(lang["enum"].([]any)) != len(executor.Languages) {
		t.Errorf("language = %v", lang)
	}
}
