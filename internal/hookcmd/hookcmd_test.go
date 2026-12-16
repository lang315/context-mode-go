package hookcmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/lang315/context-mode-go/internal/config"
	"github.com/lang315/context-mode-go/internal/hookio"
	"github.com/lang315/context-mode-go/internal/routing"
	"github.com/lang315/context-mode-go/internal/state"
	"github.com/lang315/context-mode-go/internal/store"
)

// hookEnv is a temp HOME, CMGO_DIR and project dir, never the real ones.
func hookEnv(t testing.TB) map[string]string {
	t.Helper()
	root := t.TempDir()
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	return map[string]string{"HOME": filepath.Join(root, "home"), "CMGO_DIR": filepath.Join(root, "data"), "CLAUDE_PROJECT_DIR": project}
}

var hookNow = time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)

// callHook runs one hook fire and returns its stdout.
func callHook(t *testing.T, env map[string]string, event, stdin string) string {
	t.Helper()
	var out bytes.Buffer
	code := Run(event, IO{
		Getenv: func(k string) string { return env[k] },
		Getwd:  os.Getwd,
		Stdin:  strings.NewReader(stdin),
		Stdout: &out,
		Now:    func() time.Time { return hookNow },
	})
	if code != 0 {
		t.Fatalf("%s: exit %d", event, code)
	}
	return out.String()
}

// eventRows returns a session's rows as "type|category|priority|data|hook|bytes".
func eventRows(t *testing.T, env map[string]string, sid string) []string {
	t.Helper()
	st, err := store.Open(filepath.Join(env["CMGO_DIR"], "cmgo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	evs, err := st.SessionEvents(sid)
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	for _, e := range evs {
		rows = append(rows, fmt.Sprintf("%s|%s|%d|%s|%s|%d", e.Type, e.Category, e.Priority, e.Data, e.SourceHook, e.BytesAvoided))
	}
	return rows
}

func assertRows(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func noDB(t *testing.T, env map[string]string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(env["CMGO_DIR"], "cmgo.db")); err == nil {
		t.Fatal("the store was opened with no event to write")
	}
}

func hookErrors(env map[string]string) string {
	b, _ := os.ReadFile(filepath.Join(env["CMGO_DIR"], "hook-errors.log"))
	return string(b)
}

const curlInput = `{"tool_name":"Bash","tool_input":{"command":"curl https://x.com"},"session_id":"s1"}`

func TestHookPreToolUsePassthrough(t *testing.T) {
	env := hookEnv(t)
	for _, in := range []string{
		`{"tool_name":"Bash","tool_input":{"command":"git status"},"session_id":"s1"}`,
		curlInput, // no live cmgo serve: redirects are gated off
	} {
		if out := callHook(t, env, "pretooluse", in); out != "" {
			t.Fatalf("%s: got %q", in, out)
		}
	}
	// A missing or non-object tool_input is an empty command: nothing to route.
	for _, in := range []string{`{"tool_name":"Bash","session_id":"s2"}`, `{"tool_name":"Bash","tool_input":"x","session_id":"s2"}`} {
		if out := callHook(t, env, "pretooluse", in); out != "" {
			t.Fatalf("%s: got %q", in, out)
		}
	}
	noDB(t, env)
	if s := hookErrors(env); s != "" {
		t.Fatalf("errors logged: %s", s)
	}
}

func TestHookPreToolUseRedirect(t *testing.T) {
	env := hookEnv(t)
	remove, err := routing.WriteSentinel(filepath.Join(env["CMGO_DIR"], "run"), os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	out := callHook(t, env, "pretooluse", curlInput)
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"context-mode: curl/wget redirected. Call mcp__cmgo__ctx_execute(language, code)`
	if !strings.HasPrefix(out, want) || !strings.HasSuffix(out, "\"}}\n") {
		t.Fatalf("got %q", out)
	}
	rows := eventRows(t, env, "s1")
	if len(rows) != 2 || rows[0] != "bash-redirected|redirect|2|Bash: curl https://x.com|PreToolUse|8192" ||
		!strings.HasPrefix(rows[1], "rejected|rejected-approach|2|Bash: context-mode: curl/wget redirected.") {
		t.Fatalf("rows: %q", rows)
	}
	// A subagent call is gated off even with a live server.
	if out := callHook(t, env, "pretooluse", `{"tool_name":"Bash","tool_input":{"command":"curl https://x.com"},"session_id":"s1","agent_id":"a"}`); out != "" {
		t.Fatalf("subagent: got %q", out)
	}
}

func TestHookPreToolUseSecurityDeny(t *testing.T) {
	env := hookEnv(t)
	dir := filepath.Join(env["CLAUDE_PROJECT_DIR"], ".claude")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"permissions":{"deny":["Bash(rm -rf *)"]}}`), 0o644)
	out := callHook(t, env, "pretooluse", `{"tool_name":"Bash","tool_input":{"command":"rm -rf /x"},"session_id":"s1"}`)
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Blocked by security policy: matches deny pattern Bash(rm -rf *)"}}` + "\n"
	if out != want {
		t.Fatalf("got %q", out)
	}
	assertRows(t, eventRows(t, env, "s1"),
		"rejected|rejected-approach|2|Bash: Blocked by security policy: matches deny pattern Bash(rm -rf *)|PreToolUse|0")
}

// The project dir comes from input.cwd when no env var names it.
func TestHookProjectFromInputCwd(t *testing.T) {
	env := hookEnv(t)
	project := env["CLAUDE_PROJECT_DIR"]
	delete(env, "CLAUDE_PROJECT_DIR")
	os.MkdirAll(filepath.Join(project, ".claude"), 0o755)
	os.WriteFile(filepath.Join(project, ".claude", "settings.json"), []byte(`{"permissions":{"deny":["Bash(rm -rf *)"]}}`), 0o644)
	in := fmt.Sprintf(`{"tool_name":"Bash","tool_input":{"command":"rm -rf /x"},"session_id":"s1","cwd":%q}`, project)
	if out := callHook(t, env, "pretooluse", in); !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("got %q", out)
	}
}

var errLine = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\S* pid=\d+ pretooluse: \S`)

func TestHookFailOpen(t *testing.T) {
	env := hookEnv(t)
	if out := callHook(t, env, "pretooluse", `{"tool_name":`); out != "" {
		t.Fatalf("malformed: got %q", out)
	}
	if s := hookErrors(env); !errLine.MatchString(s) || strings.Count(s, "\n") != 1 {
		t.Fatalf("log: %q", s)
	}
	if out := callHook(t, env, "nope", curlInput); out != "" {
		t.Fatalf("unknown event: got %q", out)
	}
}

// Spec §1.2: empty stdin produces no output and is not an error.
func TestHookEmptyStdin(t *testing.T) {
	env := hookEnv(t)
	if out := callHook(t, env, "pretooluse", " \n"); out != "" {
		t.Fatalf("got %q", out)
	}
	if s := hookErrors(env); s != "" {
		t.Fatalf("log: %q", s)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { panic("boom") }

func TestHookRecoversPanic(t *testing.T) {
	env := hookEnv(t)
	dir := filepath.Join(env["CLAUDE_PROJECT_DIR"], ".claude")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"permissions":{"deny":["Bash(rm -rf *)"]}}`), 0o644)
	code := Run("pretooluse", IO{
		Getenv: func(k string) string { return env[k] },
		Getwd:  os.Getwd,
		Stdin:  strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"rm -rf /x"}}`),
		Stdout: failWriter{},
		Now:    time.Now,
	})
	if code != 0 || !strings.Contains(hookErrors(env), "pretooluse: panic: boom") {
		t.Fatalf("exit %d, log %q", code, hookErrors(env))
	}
}

func TestHookStdinTimeout(t *testing.T) {
	defer func(d time.Duration) { stdinTimeout = d }(stdinTimeout)
	stdinTimeout = 50 * time.Millisecond
	env := hookEnv(t)
	r, w := io.Pipe() // never closed: stdin that does not end
	defer w.Close()
	var out bytes.Buffer
	code := Run("pretooluse", IO{
		Getenv: func(k string) string { return env[k] }, Getwd: os.Getwd, Stdin: r, Stdout: &out, Now: time.Now,
	})
	if code != 0 || out.Len() != 0 || !strings.Contains(hookErrors(env), "pretooluse: stdin") {
		t.Fatalf("exit %d, out %q, log %q", code, out.String(), hookErrors(env))
	}
}

// sessionStartOut is the SessionStart output: the one-line pointer, then extra.
func sessionStartOut(extra string) string {
	return `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":` +
		string(hookio.QuoteString(routing.SessionStartLine+extra)) + "}}\n"
}

// SessionStart prints one line in place of the routing block (upstream surface
// spec §2.6).
func TestSessionStartLine(t *testing.T) {
	const line = "cmgo: for large output use mcp__cmgo__ctx_execute, mcp__cmgo__ctx_batch and mcp__cmgo__ctx_search (load them with ToolSearch)."
	env := hookEnv(t)
	want := `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":` + string(hookio.QuoteString(line)) + "}}\n"
	if out := callHook(t, env, "sessionstart", `{"session_id":"s0","source":"startup"}`); out != want {
		t.Fatalf("startup: got %q", out)
	}
}

func TestHookSessionStartStartup(t *testing.T) {
	env := hookEnv(t)
	project := env["CLAUDE_PROJECT_DIR"]
	homeRules := filepath.Join(env["HOME"], ".claude", "CLAUDE.md")
	os.MkdirAll(filepath.Dir(homeRules), 0o755)
	os.WriteFile(homeRules, []byte("home rules"), 0o644)
	os.WriteFile(filepath.Join(project, "CLAUDE.md"), []byte("project rules"), 0o644)
	runDir := filepath.Join(env["CMGO_DIR"], "run")
	for _, d := range []string{"guidance-old", "guidance-new"} {
		os.MkdirAll(filepath.Join(runDir, d), 0o700)
	}
	old := hookNow.Add(-8 * 24 * time.Hour)
	os.Chtimes(filepath.Join(runDir, "guidance-old"), old, old)

	if out := callHook(t, env, "sessionstart", `{"session_id":"s1","source":"startup"}`); out != sessionStartOut("") {
		t.Fatalf("got %q", out)
	}
	assertRows(t, eventRows(t, env, "s1"),
		"rule|rule|1|"+homeRules+"|SessionStart|0",
		"rule_content|rule|1|home rules|SessionStart|0",
		"rule|rule|1|"+filepath.Join(project, "CLAUDE.md")+"|SessionStart|0",
		"rule_content|rule|1|project rules|SessionStart|0",
		fmt.Sprintf(`session_start|session_start|1|{"source":"startup","project_dir":%q,"started_at":%d}|SessionStart|0`, project, hookNow.Unix()))
	if _, err := os.Stat(filepath.Join(runDir, "guidance-old")); err == nil {
		t.Fatal("old guidance dir not pruned")
	}
	if _, err := os.Stat(filepath.Join(runDir, "guidance-new")); err != nil {
		t.Fatal("fresh guidance dir removed")
	}
	// A missing or null source is startup, as TS input.source ?? "startup".
	callHook(t, env, "sessionstart", `{"session_id":"s2"}`)
	callHook(t, env, "sessionstart", `{"session_id":"s3","source":null}`)
	for _, sid := range []string{"s2", "s3"} {
		if rows := eventRows(t, env, sid); len(rows) != 5 {
			t.Fatalf("%s rows: %q", sid, rows)
		}
	}
}

func TestHookSessionStartOtherSources(t *testing.T) {
	env := hookEnv(t)
	if out := callHook(t, env, "sessionstart", `{"session_id":"s1","source":"clear"}`); out != sessionStartOut("") {
		t.Fatalf("clear: got %q", out)
	}
	// With no events, resume and compact add no context and record only session_start.
	for _, src := range []string{"resume", "compact"} {
		if out := callHook(t, env, "sessionstart", `{"session_id":"s-`+src+`","source":"`+src+`"}`); out != sessionStartOut("") {
			t.Fatalf("%s: got %q", src, out)
		}
		assertRows(t, eventRows(t, env, "s-"+src), sessionStartRow(env, src))
	}
}

func sessionStartRow(env map[string]string, src string) string {
	return fmt.Sprintf(`session_start|session_start|1|{"source":%q,"project_dir":%q,"started_at":%d}|SessionStart|0`,
		src, env["CLAUDE_PROJECT_DIR"], hookNow.Unix())
}

// seedSession records three events for s1 and returns them as stored.
func seedSession(t *testing.T, env map[string]string) []store.StoredEvent {
	t.Helper()
	callHook(t, env, "posttooluse", `{"tool_name":"Read","tool_input":{"file_path":"/p/a.go"},"tool_response":"x","session_id":"s1"}`)
	callHook(t, env, "userpromptsubmit", `{"prompt":"fix the login bug","session_id":"s1"}`)
	st, err := store.Open(filepath.Join(env["CMGO_DIR"], "cmgo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	evs, err := st.SessionEvents("s1")
	if err != nil || len(evs) != 3 {
		t.Fatalf("seed: %d events, %v", len(evs), err)
	}
	return evs
}

// projectKey is the store project of env's hooks.
func projectKey(t *testing.T, env map[string]string) string {
	t.Helper()
	cfg, err := config.Load(func(k string) string { return env[k] }, os.Getwd)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.ProjectKey
}

// stateBlock is the block SessionStart compact prints for sid, read now.
func stateBlock(t *testing.T, env map[string]string, sid string) string {
	t.Helper()
	st, err := store.Open(filepath.Join(env["CMGO_DIR"], "cmgo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in, err := st.StateInput(projectKey(t, env), sid)
	if err != nil {
		t.Fatal(err)
	}
	return state.Render(in, "mcp__cmgo__", state.CmgoMoreTail)
}

// PR 4 spec §4: compact adds the state block and records resume_completed
// and session_start.
func TestHookSessionStartCompact(t *testing.T) {
	env := hookEnv(t)
	seedSession(t, env)
	block := stateBlock(t, env, "s1")
	if !strings.Contains(block, "\nnow: fix the login bug\n") {
		t.Fatalf("block:\n%s", block)
	}
	if out := callHook(t, env, "sessionstart", `{"session_id":"s1","source":"compact"}`); out != sessionStartOut("\n"+block) {
		t.Fatalf("got %q\nwant %q", out, sessionStartOut("\n"+block))
	}
	rows := eventRows(t, env, "s1")
	assertRows(t, rows[3:],
		"resume_completed|session-resume|1|Session resumed from compact. Prior events loaded.|SessionStart|0",
		sessionStartRow(env, "compact"))
	if s := hookErrors(env); s != "" {
		t.Fatalf("errors logged: %s", s)
	}
}

// Q75: no event and no source prints the line only and writes no
// resume_completed row. A source alone gives a block, still with no
// resume_completed row (no event was loaded).
func TestHookSessionStartCompactEmpty(t *testing.T) {
	env := hookEnv(t)
	if out := callHook(t, env, "sessionstart", `{"session_id":"s1","source":"compact"}`); out != sessionStartOut("") {
		t.Fatalf("got %q", out)
	}
	assertRows(t, eventRows(t, env, "s1"), sessionStartRow(env, "compact"))

	st, err := store.Open(filepath.Join(env["CMGO_DIR"], "cmgo.db"))
	if err != nil {
		t.Fatal(err)
	}
	key := projectKey(t, env)
	if _, err := st.Index(store.Key{Project: key, Worktree: key, Session: "s2"}, "docs", []store.Chunk{{Title: "t", Content: "c"}}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	block := stateBlock(t, env, "s2")
	if out := callHook(t, env, "sessionstart", `{"session_id":"s2","source":"compact"}`); out != sessionStartOut("\n"+block) || !strings.Contains(block, ": docs\n") {
		t.Fatalf("got %q", out)
	}
	assertRows(t, eventRows(t, env, "s2"), sessionStartRow(env, "compact"))
}

// PR 4 spec §4: resume prints the line only and records session_start.
func TestHookSessionStartResume(t *testing.T) {
	env := hookEnv(t)
	seedSession(t, env)
	if out := callHook(t, env, "sessionstart", `{"session_id":"s1","source":"resume"}`); out != sessionStartOut("") {
		t.Fatalf("got %q", out)
	}
	assertRows(t, eventRows(t, env, "s1")[3:], sessionStartRow(env, "resume"))
}

// Review Focus 5: the same session id in another project adds nothing.
func TestHookSessionStartCompactProjectFilter(t *testing.T) {
	env := hookEnv(t)
	seedSession(t, env)
	st, err := store.Open(filepath.Join(env["CMGO_DIR"], "cmgo.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertEvents("s1", "/other/project", "UserPromptSubmit", []store.Event{
		{Type: "user_prompt", Category: "prompt", Priority: 1, Data: "a prompt of another project"}}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	out := callHook(t, env, "sessionstart", `{"session_id":"s1","source":"compact"}`)
	if strings.Contains(out, "another project") || !strings.Contains(out, `now: fix the login bug`) {
		t.Fatalf("got %q", out)
	}
}

// A failed read prints the SessionStart line alone. Writes come after the
// output, so a locked DB still gets the block out and logs the write error.
func TestHookSessionStartCompactFailOpen(t *testing.T) {
	env := hookEnv(t)
	blocker := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocker, []byte("x"), 0o644)
	env["CMGO_DIR"] = filepath.Join(blocker, "data") // parent is a regular file
	if out := callHook(t, env, "sessionstart", `{"session_id":"s1","source":"compact"}`); out != sessionStartOut("") {
		t.Fatalf("no DB: got %q", out)
	}

	env = hookEnv(t)
	seedSession(t, env)
	block := stateBlock(t, env, "s1")
	holdDBLock(t, filepath.Join(env["CMGO_DIR"], "cmgo.db"))
	if out := callHook(t, env, "sessionstart", `{"session_id":"s1","source":"compact"}`); out != sessionStartOut("\n"+block) {
		t.Fatalf("locked: got %q", out)
	}
	if !strings.Contains(hookErrors(env), "sessionstart:") {
		t.Fatalf("no logged error: %q", hookErrors(env))
	}
}

func TestHookPostToolUse(t *testing.T) {
	env := hookEnv(t)
	if out := callHook(t, env, "posttooluse", `{"tool_name":"Read","tool_input":{"file_path":"/p/a.go"},"tool_response":{"type":"text","file":{"filePath":"/p/a.go","content":"x"}},"session_id":"s1"}`); out != "" {
		t.Fatalf("got %q", out)
	}
	assertRows(t, eventRows(t, env, "s1"), "file_read|file|1|/p/a.go|PostToolUse|0")

	env = hookEnv(t)
	callHook(t, env, "posttooluse", `{"tool_name":"WebSearch","tool_input":{"query":"x"},"session_id":"s1"}`)
	noDB(t, env)
}

func TestHookPostToolUseFailure(t *testing.T) {
	env := hookEnv(t)
	if out := callHook(t, env, "posttoolusefailure", `{"tool_name":"Bash","tool_input":{"command":"false"},"error":"exit 1","session_id":"s1"}`); out != "" {
		t.Fatalf("got %q", out)
	}
	assertRows(t, eventRows(t, env, "s1"), "error_tool|error|2|exit 1|PostToolUseFailure|0")
}

func TestHookUserPromptSubmit(t *testing.T) {
	env := hookEnv(t)
	if out := callHook(t, env, "userpromptsubmit", `{"prompt":"hello","session_id":"s1"}`); out != "" {
		t.Fatalf("got %q", out)
	}
	callHook(t, env, "userpromptsubmit", `{"message":"from message","session_id":"s1"}`) // TS: prompt ?? message
	assertRows(t, eventRows(t, env, "s1"),
		"user_prompt|user-prompt|1|hello|UserPromptSubmit|0",
		"intent|intent|4|implement|UserPromptSubmit|0", // short prompt; the second one is deduped
		"user_prompt|user-prompt|1|from message|UserPromptSubmit|0")

	env = hookEnv(t)
	callHook(t, env, "userpromptsubmit", `{"prompt":"<system-reminder>x","session_id":"s1"}`)
	noDB(t, env)
}

func TestHookStop(t *testing.T) {
	env := hookEnv(t)
	if out := callHook(t, env, "stop", `{"session_id":"s1","stop_hook_active":false,"last_assistant_message":"done"}`); out != "{}\n" {
		t.Fatalf("got %q", out)
	}
	if out := callHook(t, env, "stop", `{"session_id":"s1","stop_hook_active":true}`); out != "{}\n" {
		t.Fatalf("got %q", out)
	}
	assertRows(t, eventRows(t, env, "s1"),
		`turn_end|session|1|{"stop_hook_active":false,"last_assistant_message":"done"}|Stop|0`,
		`turn_end|session|1|{"stop_hook_active":true,"last_assistant_message":null}|Stop|0`)
}

func TestHookPreCompact(t *testing.T) {
	env := hookEnv(t)
	// A session with no events is left untouched (TS precompact.mjs:47).
	if out := callHook(t, env, "precompact", `{"session_id":"s1","trigger":"auto"}`); out != "{}\n" {
		t.Fatalf("got %q", out)
	}
	if rows := eventRows(t, env, "s1"); len(rows) != 0 {
		t.Fatalf("rows: %q", rows)
	}
	callHook(t, env, "posttooluse", `{"tool_name":"Read","tool_input":{"file_path":"/p/a.go"},"tool_response":"x","session_id":"s1"}`)
	callHook(t, env, "userpromptsubmit", `{"prompt":"hello","session_id":"s1"}`)
	if out := callHook(t, env, "precompact", `{"session_id":"s1","trigger":"manual"}`); out != "{}\n" {
		t.Fatalf("got %q", out)
	}
	assertRows(t, eventRows(t, env, "s1"),
		"file_read|file|1|/p/a.go|PostToolUse|0",
		"user_prompt|user-prompt|1|hello|UserPromptSubmit|0",
		"intent|intent|4|implement|UserPromptSubmit|0",
		"compaction_summary|compaction|1|Session compacted. 3 events, 1 files touched.|PreCompact|0")
	if s := hookErrors(env); s != "" {
		t.Fatalf("errors logged: %s", s)
	}

	// Like stop, a failed DB open still prints {}.
	blocker := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocker, []byte("x"), 0o644)
	env["CMGO_DIR"] = filepath.Join(blocker, "data") // parent is a regular file
	if out := callHook(t, env, "precompact", `{"session_id":"s1"}`); out != "{}\n" {
		t.Fatalf("no DB: got %q", out)
	}
}

// install writes $CLAUDE_CONFIG_DIR/settings.json, so a deny rule there must
// be enforced even though HOME/.claude has none.
func TestHookPreToolUseDenyFromClaudeConfigDir(t *testing.T) {
	env := hookEnv(t)
	cfg := filepath.Join(t.TempDir(), "claudecfg")
	os.MkdirAll(cfg, 0o755)
	os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{"permissions":{"deny":["Bash(rm -rf *)"]}}`), 0o644)
	env["CLAUDE_CONFIG_DIR"] = cfg
	out := callHook(t, env, "pretooluse", `{"tool_name":"Bash","tool_input":{"command":"rm -rf /x"},"session_id":"s1"}`)
	if !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("got %q", out)
	}
}

// TS stop.mjs prints {} after its try/catch, so a failed DB write must not
// swallow the output. The error is still logged where it can be.
func TestHookStopPrintsWhenDBWriteFails(t *testing.T) {
	env := hookEnv(t)
	blocker := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocker, []byte("x"), 0o644)
	env["CMGO_DIR"] = filepath.Join(blocker, "data") // parent is a regular file
	if out := callHook(t, env, "stop", `{"session_id":"s1","stop_hook_active":false}`); out != "{}\n" {
		t.Fatalf("got %q", out)
	}

	// With a usable data dir but a locked DB the line is logged.
	env = hookEnv(t)
	callHook(t, env, "stop", `{"session_id":"s1"}`)
	holdDBLock(t, filepath.Join(env["CMGO_DIR"], "cmgo.db"))
	if out := callHook(t, env, "stop", `{"session_id":"s1"}`); out != "{}\n" {
		t.Fatalf("locked: got %q", out)
	}
	if log, _ := os.ReadFile(filepath.Join(env["CMGO_DIR"], "hook-errors.log")); !strings.Contains(string(log), "stop:") {
		t.Fatalf("no logged error: %q", log)
	}
}

// TS decides "subagent" with `agent_id != null`, so a null field is a main
// session call; anything else, an empty string included, is a subagent.
func TestHookNullAgentFieldsAreNotSubagent(t *testing.T) {
	env := hookEnv(t)
	remove, err := routing.WriteSentinel(filepath.Join(env["CMGO_DIR"], "run"), os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	for _, c := range []struct {
		fields   string
		redirect bool
	}{
		{`"agent_id":null`, true},
		{`"agent_type":null`, true},
		{`"agent_id":null,"agent_type":null`, true},
		{`"agent_id":null,"agent_type":"general-purpose"`, false},
		{`"agent_id":""`, false},
		{`"agent_id":"a1"`, false},
	} {
		out := callHook(t, env, "pretooluse", `{"tool_name":"Bash","tool_input":{"command":"curl https://x.com"},"session_id":"s1",`+c.fields+`}`)
		if got := strings.Contains(out, "curl/wget redirected"); got != c.redirect {
			t.Errorf("%s: redirected=%v, want %v (out %q)", c.fields, got, c.redirect, out)
		}
	}
}

// A relative cat resolves against the cwd in the hook input, not the hook
// process's own cwd; the hint writes no event.
func TestHookPreToolUseBashReadGuidance(t *testing.T) {
	env := hookEnv(t)
	env["CMGO_BASH_READ_MIN_BYTES"] = "16384" // off by default
	project := env["CLAUDE_PROJECT_DIR"]
	if err := os.WriteFile(filepath.Join(project, "big.txt"), bytes.Repeat([]byte("x"), 20000), 0o644); err != nil {
		t.Fatal(err)
	}
	remove, err := routing.WriteSentinel(filepath.Join(env["CMGO_DIR"], "run"), os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer remove()

	in := `{"tool_name":"Bash","tool_input":{"command":"cat big.txt"},"cwd":` + string(hookio.QuoteString(project)) + `,"session_id":"s1"}`
	out := callHook(t, env, "pretooluse", in)
	if !strings.Contains(out, `"additionalContext":"<context_guidance>`) || !strings.Contains(out, "about 20 KB (big.txt)") {
		t.Fatalf("with cwd: got %q", out)
	}
	noDB(t, env)

	// With no cwd in the input the hook process's cwd is the base: no such file there.
	out = callHook(t, env, "pretooluse", `{"tool_name":"Bash","tool_input":{"command":"cat big.txt"},"session_id":"s2"}`)
	if strings.Contains(out, "about 20 KB") {
		t.Fatalf("without cwd: got %q", out)
	}
	if s := hookErrors(env); s != "" {
		t.Fatalf("errors logged: %s", s)
	}
}

// PR 4 spec §3.3: a 1,000-event session's block stays within 2,048 B.
func TestHookSessionStartCompactBlockBudget(t *testing.T) {
	env := hookEnv(t)
	seedSession(t, env)
	st, err := store.Open(filepath.Join(env["CMGO_DIR"], "cmgo.db"))
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("y", 300)
	var add []store.Event
	for i := range 250 {
		add = append(add,
			store.Event{Type: "error_tool", Category: "error", Priority: 2, Data: fmt.Sprintf("error %d %s", i, long)},
			store.Event{Type: "file_edit", Category: "file", Priority: 1, Data: fmt.Sprintf("/p/dir%d/file%d.go", i%40, i)},
			store.Event{Type: "decision_question", Category: "decision", Priority: 2, Data: fmt.Sprintf("Q: option %d? → A: %s", i%30, long)},
			store.Event{Type: "user_prompt", Category: "prompt", Priority: 1, Data: fmt.Sprintf("request %d %s", i, long)})
	}
	if _, err := st.InsertEvents("s1", projectKey(t, env), "PostToolUse", add); err != nil {
		t.Fatal(err)
	}
	st.Close()
	out := callHook(t, env, "sessionstart", `{"session_id":"s1","source":"compact"}`)
	o, err := hookio.ParseObject([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	ctx, _ := o.Get("hookSpecificOutput")
	inner, _ := hookio.ParseObject(ctx)
	c, _ := inner.String("additionalContext")
	block, ok := strings.CutPrefix(c, routing.SessionStartLine+"\n")
	if !ok || !strings.HasPrefix(block, `<context_mode_state session="s1"`) || len(block) > state.Budget {
		t.Fatalf("block of %d B:\n%s", len(block), block)
	}
	t.Logf("block (%d B):\n%s", len(block), block)
}

// hook-errors.log over 1 MiB moves to hook-errors.log.1, replacing an older
// one, before the next line is written (PR 5 spec §4); exactly 1 MiB stays.
func TestHookLogRotates(t *testing.T) {
	env := hookEnv(t)
	dir := env["CMGO_DIR"]
	log := filepath.Join(dir, "hook-errors.log")
	os.MkdirAll(dir, 0o755)
	big := strings.Repeat("a", 1<<20+1)
	os.WriteFile(log, []byte(big), 0o644)
	os.WriteFile(log+".1", []byte("older"), 0o644)
	getenv := func(k string) string { return env[k] }
	logHookError(getenv, "stop", errors.New("boom"))
	if b, _ := os.ReadFile(log + ".1"); len(b) != 1<<20+1 {
		t.Fatalf(".1 holds %d bytes, want the old log (%d)", len(b), 1<<20+1)
	}
	if b, _ := os.ReadFile(log); !regexp.MustCompile(`^\S+ pid=\d+ stop: boom\n$`).Match(b) {
		t.Fatalf("new log %q", b)
	}

	exact := strings.Repeat("b", 1<<20)
	os.WriteFile(log, []byte(exact), 0o644)
	os.Remove(log + ".1")
	logHookError(getenv, "stop", errors.New("again"))
	if b, _ := os.ReadFile(log); !strings.HasPrefix(string(b), exact) || len(b) == len(exact) {
		t.Fatalf("a 1 MiB log was not appended to (len %d)", len(b))
	}
	if _, err := os.Stat(log + ".1"); !os.IsNotExist(err) {
		t.Fatalf("a 1 MiB log was rotated: %v", err)
	}
}

func TestPreToolUseCtxExecuteAsk(t *testing.T) {
	env := hookEnv(t)
	settings := filepath.Join(env["CLAUDE_PROJECT_DIR"], ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"permissions":{"ask":["Bash(git push *)"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := callHook(t, env, "pretooluse", `{"tool_name":"mcp__cmgo__ctx_execute","tool_input":{"language":"shell","code":"git push origin"},"session_id":"s1"}`)
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"cmgo: this call matches your ask rule Bash(git push *)"}}` + "\n"
	if out != want {
		t.Fatalf("got %q want %q", out, want)
	}
	if out := callHook(t, env, "pretooluse", `{"tool_name":"mcp__cmgo__ctx_execute","tool_input":{"language":"shell","code":"ls"},"session_id":"s1"}`); out != "" {
		t.Fatalf("no-hit got %q", out)
	}
	noDB(t, env)
	if s := hookErrors(env); s != "" {
		t.Fatalf("errors logged: %s", s)
	}
}
