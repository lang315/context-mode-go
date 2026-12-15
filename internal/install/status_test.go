package install

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestInspectAfterInstall(t *testing.T) {
	o, _ := newOpts(t)
	if err := Install(o); err != nil {
		t.Fatal(err)
	}
	st, err := Inspect(o.SettingsPath)
	if err != nil {
		t.Fatal(err)
	}
	all := []string{"PreToolUse", "PostToolUse", "PostToolUseFailure", "UserPromptSubmit", "SessionStart", "Stop", "PreCompact"}
	want := Status{Events: all, CallAgentEvents: []string{"PostToolUse", "PostToolUseFailure"}, HookBinary: "/opt/cmgo/bin/cmgo-hook", StatusLine: "/opt/cmgo/bin/cmgo-hook statusline", OwnStatusLine: true}
	if !reflect.DeepEqual(st, want) {
		t.Fatalf("Inspect = %+v\nwant %+v", st, want)
	}
}

func TestInspectPartial(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	// PreToolUse uses the pre-cmgo-hook form; Stop holds a cmgo command for
	// another event, which does not count; SessionStart's is a user command.
	writeSettings(t, path, `{
  "hooks": {
    "PreToolUse": [{"matcher": "", "hooks": [{"type": "command", "command": "'/old dir/cmgo' hook pretooluse"}]}],
    "Stop": [{"matcher": "", "hooks": [{"type": "command", "command": "/x/cmgo-hook pretooluse"}]}],
    "SessionStart": [{"matcher": "", "hooks": [{"type": "command", "command": "echo hi"}, {"type": "command", "command": "/x/cmgo-hook sessionstart"}]}]
  },
  "statusLine": {"type": "command", "command": "ccline"},
  "enabledPlugins": {"context-mode@context-mode": true, "context-mode@other": false, "x@y": true}
}`, 0o644)
	st, err := Inspect(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Status{Events: []string{"PreToolUse", "SessionStart"}, StaleMatchers: []string{"PreToolUse"}, HookBinary: "/old dir/cmgo", StatusLine: "ccline", TSPlugins: []string{"context-mode@context-mode"}}
	if !reflect.DeepEqual(st, want) {
		t.Fatalf("Inspect = %+v\nwant %+v", st, want)
	}
}

func TestInspectMissingAndBad(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "none.json")
	if st, err := Inspect(missing); err != nil || !reflect.DeepEqual(st, Status{}) {
		t.Fatalf("missing file: %+v, %v", st, err)
	}
	bad := filepath.Join(dir, "bad.json")
	writeSettings(t, bad, `{"hooks":`, 0o644)
	if _, err := Inspect(bad); err == nil {
		t.Fatal("unparseable file: no error")
	}
}

func TestMCPServer(t *testing.T) {
	o, _ := newOpts(t)
	if _, _, ok := MCPServer(o.ClaudeJSONPath); ok {
		t.Fatal("no file: registered")
	}
	writeClaudeJSON(t, o, `{"mcpServers":{"cmgo":{"type":"stdio","command":"/a/cmgo","args":["serve"]}}}`)
	cmd, args, ok := MCPServer(o.ClaudeJSONPath)
	if !ok || cmd != "/a/cmgo" || !reflect.DeepEqual(args, []string{"serve"}) {
		t.Fatalf("got %q %v %v", cmd, args, ok)
	}
}

// A cmgo command under the mcp__cmgo__.* matcher counts as the call agent
// entry only, and one under another matcher as the event's own entry only.
func TestInspectTellsMatchersApart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeSettings(t, path, `{
  "hooks": {
    "PostToolUse": [{"matcher": "mcp__cmgo__.*", "hooks": [{"type": "command", "command": "/x/cmgo-hook posttooluse"}]}],
    "PostToolUseFailure": [{"matcher": "Bash|Read", "hooks": [{"type": "command", "command": "/x/cmgo-hook posttoolusefailure"}]}]
  }
}`, 0o644)
	st, err := Inspect(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Status{Events: []string{"PostToolUseFailure"}, StaleMatchers: []string{"PostToolUseFailure"}, CallAgentEvents: []string{"PostToolUse"}, HookBinary: "/x/cmgo-hook"}
	if !reflect.DeepEqual(st, want) {
		t.Fatalf("Inspect = %+v\nwant %+v", st, want)
	}
}

func TestInspectStaleMatcher(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeSettings(t, path, `{
  "hooks": {
    "PreToolUse": [{"matcher": "Bash|WebFetch|Agent", "hooks": [{"type": "command", "command": "/x/cmgo-hook pretooluse"}]}]
  }
}`, 0o644)
	st, err := Inspect(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.Events, []string{"PreToolUse"}) || !reflect.DeepEqual(st.StaleMatchers, []string{"PreToolUse"}) {
		t.Fatalf("Events %v, StaleMatchers %v", st.Events, st.StaleMatchers)
	}
	o, _ := newOpts(t)
	if err := Install(o); err != nil {
		t.Fatal(err)
	}
	if st, err := Inspect(o.SettingsPath); err != nil || len(st.StaleMatchers) != 0 {
		t.Fatalf("fresh install: %v, %v", st.StaleMatchers, err)
	}
	// Install over the stale file clears it.
	writeSettings(t, o.SettingsPath, `{"hooks":{"PreToolUse":[{"matcher":"Bash|WebFetch|Agent","hooks":[{"type":"command","command":"`+hookBin+` pretooluse"}]}]}}`, 0o644)
	if st, _ := Inspect(o.SettingsPath); len(st.StaleMatchers) != 1 {
		t.Fatalf("stale file: %v", st.StaleMatchers)
	}
	if err := Install(o); err != nil {
		t.Fatal(err)
	}
	if st, err := Inspect(o.SettingsPath); err != nil || len(st.StaleMatchers) != 0 {
		t.Fatalf("after Install over a stale file: %v, %v", st.StaleMatchers, err)
	}
}
