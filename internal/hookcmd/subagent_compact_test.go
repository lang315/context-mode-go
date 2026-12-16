package hookcmd

import (
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lang315/context-mode-go/internal/compact"
	"github.com/lang315/context-mode-go/internal/hookio"
	"github.com/lang315/context-mode-go/internal/store"
)

const subLabel = "bash:go test ./...#tu1"

// subEnv is persistedEnv with <c>/projects/-p made; it returns the env and
// the transcript_path payload key for session s1.
func subEnv(t *testing.T) (map[string]string, string) {
	t.Helper()
	env := persistedEnv(t)
	if err := os.MkdirAll(filepath.Join(env["CLAUDE_CONFIG_DIR"], "projects", "-p"), 0o755); err != nil {
		t.Fatal(err)
	}
	return env, `,"transcript_path":` + string(hookio.QuoteString(transcriptOf(env)))
}

func transcriptOf(env map[string]string) string {
	return filepath.Join(env["CLAUDE_CONFIG_DIR"], "projects", "-p", "s1.jsonl")
}

// fullFileOf is where the hook writes tool call tu1's output for session s1.
func fullFileOf(env map[string]string) string {
	return filepath.Join(env["CLAUDE_CONFIG_DIR"], "projects", "-p", "s1", "tool-results", "cmgo-tu1.txt")
}

// compactedStdout is the replacement stdout the hook printed, or "".
func compactedStdout(t *testing.T, out string) string {
	t.Helper()
	if out == "" {
		return ""
	}
	var got compactOut
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	return got.HookSpecificOutput.UpdatedToolOutput.Stdout
}

// subSource is the id and agent_type of the bash source of tu1.
func subSource(t *testing.T, env map[string]string) (int64, string) {
	t.Helper()
	var id int64
	var at string
	if err := metaDB(t, env).QueryRow("SELECT id, agent_type FROM sources WHERE label = ?", subLabel).Scan(&id, &at); err != nil {
		t.Fatal(err)
	}
	return id, at
}

// wantFilePointer checks the stdout ends with the file line and the handle
// line, the file holds the whole output, and the source has agentType.
func wantFilePointer(t *testing.T, env map[string]string, out, agentType string) {
	t.Helper()
	stdout := compactedStdout(t, out)
	id, at := subSource(t, env)
	path := fullFileOf(env)
	want := compact.FileLine(path, false, bigStdout()) + "\n" + compact.HandleLine("go test ./...", store.SourceHandle(id), len(bigStdout()))
	if !strings.HasSuffix(stdout, "\n\n"+want) || strings.Contains(stdout, " Verbatim:") {
		t.Fatalf("stdout ends %q", stdout[max(0, len(stdout)-400):])
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != bigStdout() {
		t.Fatalf("file %d B, %v", len(b), err)
	}
	if at != agentType {
		t.Fatalf("agent_type %q, want %q", at, agentType)
	}
	if s := hookErrors(env); s != "" {
		t.Fatalf("errors logged: %s", s)
	}
}

// wantOldPointer checks the stdout ends with compact.Pointer.
func wantOldPointer(t *testing.T, env map[string]string, out string) {
	t.Helper()
	stdout := compactedStdout(t, out)
	id, _ := subSource(t, env)
	want := compact.Pointer("go test ./...", store.SourceHandle(id), len(bigStdout()))
	if !strings.HasSuffix(stdout, "\n\n"+want) || strings.Contains(stdout, "Full output:") {
		t.Fatalf("stdout ends %q", stdout[max(0, len(stdout)-400):])
	}
}

func TestCompactSubagent(t *testing.T) {
	env, tp := subEnv(t)
	out := callHook(t, env, "posttooluse", compactInput("go test ./...", bigStdout(), false, `,"agent_id":"a1","agent_type":"Explore"`+tp))
	wantFilePointer(t, env, out, "Explore")
}

func TestCompactSubagentNoType(t *testing.T) {
	env, tp := subEnv(t)
	out := callHook(t, env, "posttooluse", compactInput("go test ./...", bigStdout(), false, `,"agent_id":"a1"`+tp))
	wantFilePointer(t, env, out, "subagent")
}

// A main session started with --agent has agent_type only: it is the main
// session, so the switch does not apply and the source has no agent type.
func TestCompactAgentTypeOnly(t *testing.T) {
	env, tp := subEnv(t)
	env["CMGO_SUBAGENT_COMPACT"] = "0"
	out := callHook(t, env, "posttooluse", compactInput("go test ./...", bigStdout(), false, `,"agent_type":"Explore"`+tp))
	wantFilePointer(t, env, out, "")
}

func TestCompactMainFile(t *testing.T) {
	env, tp := subEnv(t)
	out := callHook(t, env, "posttooluse", compactInput("go test ./...", bigStdout(), false, tp))
	wantFilePointer(t, env, out, "")
}

func TestCompactSubagentOff(t *testing.T) {
	env, tp := subEnv(t)
	env["CMGO_SUBAGENT_COMPACT"] = "0"
	if out := callHook(t, env, "posttooluse", compactInput("go test ./...", bigStdout(), false, `,"agent_id":"a1","agent_type":"Explore"`+tp)); out != "" {
		t.Fatalf("subagent compacted: %q", out)
	}
	if _, err := os.Lstat(fullFileOf(env)); err == nil {
		t.Fatal("file written")
	}
	out := callHook(t, env, "posttooluse", compactInput("go test ./...", bigStdout(), false, tp))
	wantFilePointer(t, env, out, "")
}

// Review Focus 1: no transcript_path, no file, the old pointer.
func TestCompactNoTranscriptOldPointer(t *testing.T) {
	env, _ := subEnv(t)
	out := callHook(t, env, "posttooluse", compactInput("go test ./...", bigStdout(), false, ""))
	wantOldPointer(t, env, out)
	if _, err := os.Lstat(filepath.Join(env["CLAUDE_CONFIG_DIR"], "projects", "-p", "s1")); err == nil {
		t.Fatal("session dir made")
	}
	if s := hookErrors(env); s != "" {
		t.Fatalf("errors logged: %s", s)
	}
}

func TestCompactRefusedPathLogged(t *testing.T) {
	env, _ := subEnv(t)
	tp := `,"transcript_path":` + string(hookio.QuoteString(filepath.Join(env["HOME"], "x", "s1.jsonl")))
	out := callHook(t, env, "posttooluse", compactInput("go test ./...", bigStdout(), false, `,"agent_id":"a1"`+tp))
	wantOldPointer(t, env, out)
	log := hookErrors(env)
	if strings.Count(log, "\n") != 1 || strings.Contains(log, env["CLAUDE_CONFIG_DIR"]) || strings.Contains(log, env["HOME"]) || strings.Contains(log, "cmgo-tu1") {
		t.Fatalf("log %q", log)
	}
}

// A refused path is logged only when the output is compacted: a result the
// size check keeps logs nothing (checkpoint C review).
func TestCompactRefusedPathNotCompactedNoLog(t *testing.T) {
	env, _ := subEnv(t)
	env["CMGO_BASH_COMPACT_MIN_BYTES"] = "1"
	tp := `,"transcript_path":` + string(hookio.QuoteString(filepath.Join(env["HOME"], "x", "s1.jsonl")))
	if out := callHook(t, env, "posttooluse", compactInput("go test ./...", strings.Repeat("z", 100), false, tp)); out != "" {
		t.Fatalf("compacted: %q", out)
	}
	if log := hookErrors(env); log != "" {
		t.Fatalf("log %q", log)
	}
}

// Review Focus 3: a retry of one tool call keeps the first file.
func TestCompactFileExistsFallsBack(t *testing.T) {
	env, tp := subEnv(t)
	path := fullFileOf(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := callHook(t, env, "posttooluse", compactInput("go test ./...", bigStdout(), false, tp))
	wantOldPointer(t, env, out)
	if b, _ := os.ReadFile(path); string(b) != "old" {
		t.Fatalf("file %q", b)
	}
	log := hookErrors(env)
	if log == "" || strings.Contains(log, env["CLAUDE_CONFIG_DIR"]) || strings.Contains(log, "cmgo-tu1") {
		t.Fatalf("log %q", log)
	}
}

// Review Focus 2: the index write fails after the file is written; the file
// goes and nothing is printed.
func TestCompactFileRemovedOnIndexError(t *testing.T) {
	env, tp := subEnv(t)
	dbPath := filepath.Join(env["CMGO_DIR"], "cmgo.db")
	if err := os.MkdirAll(env["CMGO_DIR"], 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	db, err := sql.Open("sqlite3", (&url.URL{Scheme: "file", Path: dbPath}).String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TRIGGER t BEFORE INSERT ON source_text BEGIN SELECT RAISE(ABORT, 'trigger-boom-1'); END"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if out := callHook(t, env, "posttooluse", compactInput("go test ./...", bigStdout(), false, tp)); out != "" {
		t.Fatalf("printed %q", out)
	}
	if _, err := os.Lstat(fullFileOf(env)); err == nil {
		t.Fatal("file left")
	}
	log := hookErrors(env)
	if !strings.Contains(log, "trigger-boom-1") || strings.Contains(log, "full-output file") {
		t.Fatalf("log %q", log)
	}
}

// Review Focus 2: the store does not open, so no file is written and
// nothing is printed. cmgo.db is a dir; the MCP sentinel stays live, so the
// hook gets as far as openStore.
func TestCompactStoreOpenFailsNoFile(t *testing.T) {
	env, tp := subEnv(t)
	if err := os.MkdirAll(filepath.Join(env["CMGO_DIR"], "cmgo.db"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out := callHook(t, env, "posttooluse", compactInput("go test ./...", bigStdout(), false, tp)); out != "" {
		t.Fatalf("printed %q", out)
	}
	if _, err := os.Lstat(filepath.Dir(fullFileOf(env))); err == nil {
		t.Fatal("tool-results made")
	}
	if log := hookErrors(env); log == "" || strings.Contains(log, "full-output file") {
		t.Fatalf("log %q", log)
	}
}
